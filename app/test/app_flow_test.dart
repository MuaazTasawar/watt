import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:watt/app.dart';
import 'package:watt/core/token_storage.dart';
import 'package:watt/providers/providers.dart';
import 'package:watt/services/telemetry_service.dart';

import 'fake_server.dart';

Finder field(String label) => find.widgetWithText(TextFormField, label);

void main() {
  late FakeServer server;
  late MemoryTokenStorage storage;
  late List<FakeSocket> sockets;

  Future<void> launch(WidgetTester tester, {double textScale = 1}) async {
    // A small phone: layouts must not overflow here.
    tester.view.physicalSize = const Size(360, 640);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // The flow animation never ends, so pumpAndSettle needs it off.
    final platform = tester.platformDispatcher
      ..accessibilityFeaturesTestValue = const FakeAccessibilityFeatures(
        disableAnimations: true,
      )
      ..textScaleFactorTestValue = textScale;
    addTearDown(platform.clearAllTestValues);

    await tester.pumpWidget(
      ProviderScope(
        retry: (_, _) => null,
        overrides: [
          tokenStorageProvider.overrideWithValue(storage),
          apiClientProvider.overrideWith((_) => server.client(storage)),
          telemetryServiceProvider.overrideWith(
            (ref) => TelemetryService(
              ref.watch(apiClientProvider),
              open: (uri) {
                final s = FakeSocket(uri);
                sockets.add(s);
                return s.asLive;
              },
            ),
          ),
        ],
        child: const WattApp(),
      ),
    );
    await tester.pumpAndSettle();
  }

  Future<void> tap(WidgetTester tester, Finder f) async {
    await tester.ensureVisible(f);
    await tester.pumpAndSettle();
    await tester.tap(f);
    await tester.pumpAndSettle();
  }

  Future<void> openTab(WidgetTester tester, String label) => tap(
    tester,
    find.descendant(of: find.byType(NavigationBar), matching: find.text(label)),
  );

  void signedInWithHome({double batteryKwh = 10}) {
    storage.tokens = server.tokens();
    server.homes.add(FakeServer.home(batteryKwh: batteryKwh));
  }

  setUp(() {
    server = FakeServer();
    storage = MemoryTokenStorage();
    sockets = [];
  });

  testWidgets('sign in, add a home, save the key, reach the home, sign out', (
    tester,
  ) async {
    await launch(tester);
    expect(find.text('Sign in to Watt'), findsOneWidget);

    // Wrong password: the error shows and the user stays.
    await tester.enterText(field('Email'), 'ali@example.com');
    await tester.enterText(field('Password'), 'wrong-password');
    await tap(tester, find.text('Sign in'));
    expect(find.text('Invalid email or password'), findsOneWidget);

    await tester.enterText(field('Password'), 'correct-horse-battery');
    await tap(tester, find.text('Sign in'));
    expect(find.text('Step 1 of 3'), findsOneWidget);

    // Step 1 won't continue without a location.
    await tap(tester, find.text('Continue'));
    expect(find.text('Step 1 of 3'), findsOneWidget);
    await tester.enterText(field('Location'), '31.5204, 74.3587');
    await tap(tester, find.text('Continue'));

    await tester.enterText(field('Panel capacity'), '5.5');
    await tester.enterText(field('Inverter size'), '6');
    await tap(tester, find.text('Continue'));

    await tester.enterText(field('Battery capacity'), '10');
    await tester.enterText(field('Maximum charging power'), '5');
    await tester.enterText(field('Maximum discharging power'), '5');
    await tap(tester, find.text('Add home'));

    // The one-time secret is shown, and can't be skipped by accident.
    expect(find.textContaining('ab' * 32), findsOneWidget);
    await tap(tester, find.text('Go to my home'));
    expect(find.text('Connect your inverter'), findsOneWidget);
    await tap(tester, find.text('I have saved the secret'));
    await tap(tester, find.text('Go to my home'));

    expect(find.text('Waiting for your inverter'), findsOneWidget);
    expect(server.homes.single, containsPair('timezone', 'Asia/Karachi'));
    expect(server.homes.single, containsPair('panel_azimuth_deg', 180.0));

    await openTab(tester, 'Settings');
    await tap(tester, find.text('Sign out'));
    expect(find.text('Sign in to Watt'), findsOneWidget);
    expect(storage.tokens, isNull);
    expect(sockets.last.closed, isTrue, reason: 'live data must stop');
    expect(server.log.last, 'POST /auth/logout');
  });

  testWidgets('a home without a battery can be added', (tester) async {
    storage.tokens = server.tokens();
    await launch(tester);
    await tester.enterText(field('Location'), '24.86, 67.00');
    await tap(tester, find.text('Continue'));
    await tester.enterText(field('Panel capacity'), '3');
    await tester.enterText(field('Inverter size'), '3');
    await tap(tester, find.text('Continue'));
    await tap(tester, find.text('This home has a battery'));
    await tap(tester, find.text('Add home'));
    expect(find.text('Connect your inverter'), findsOneWidget);
    expect(server.homes.single['battery_kwh'], 0);
  });

  testWidgets('opening the app offline keeps the session and can retry', (
    tester,
  ) async {
    storage.tokens = server.tokens();
    server.offline = true;
    await launch(tester);
    expect(find.textContaining("Can't reach Watt"), findsOneWidget);
    expect(storage.tokens, isNotNull);

    server.offline = false;
    await tap(tester, find.text('Try again'));
    expect(find.text('Step 1 of 3'), findsOneWidget);
  });

  testWidgets('a session revoked by the server returns to sign in', (
    tester,
  ) async {
    storage.tokens = server.tokens();
    server.revoked = true;
    await launch(tester);
    expect(find.text('Sign in to Watt'), findsOneWidget);
  });

  testWidgets('Now follows live readings and an outage', (tester) async {
    signedInWithHome();
    await launch(tester);
    expect(find.text('Waiting for your inverter'), findsOneWidget);

    sockets.single.send();
    await tester.pumpAndSettle();
    expect(find.text('Running on solar, charging the battery'), findsOneWidget);
    expect(find.text('64%'), findsOneWidget);
    expect(
      find.text('Charging at 1.2 kW, full in about 3 hours'),
      findsOneWidget,
    );
    expect(find.text('12.3 kWh'), findsOneWidget);
    expect(find.text('1 h 35 min'), findsOneWidget);
    expect(find.textContaining('Uses example rates'), findsOneWidget);
    expect(find.textContaining('Power cut likely'), findsOneWidget);

    sockets.single.send(pv: 0, battery: 800, soc: 20, gridUp: false);
    await tester.pumpAndSettle();
    expect(find.text('Power is out. Running on battery'), findsOneWidget);
    expect(find.textContaining('Power cut likely'), findsNothing);
    expect(find.text('Below the 25% reserve'), findsOneWidget);
    expect(find.textContaining('of backup left'), findsOneWidget);
  });

  testWidgets('an old reading is not presented as live', (tester) async {
    signedInWithHome();
    await launch(tester);
    sockets.single.send(age: const Duration(hours: 3));
    await tester.pumpAndSettle();
    expect(find.textContaining('Running on'), findsNothing);
    expect(find.text('Waiting for your inverter'), findsOneWidget);
    expect(find.text('64%'), findsOneWidget);
  });

  testWidgets('autopilot asks first, then turns on', (tester) async {
    signedInWithHome();
    await launch(tester);
    await openTab(tester, 'Plan');
    expect(find.text('Save the battery'), findsOneWidget);
    expect(find.textContaining('Worth about Rs 29'), findsOneWidget);
    expect(find.textContaining('only a suggestion'), findsOneWidget);

    await tap(tester, find.byType(Switch));
    await tap(tester, find.text('Cancel'));
    expect(server.sent, isNot(contains('PUT /settings')));

    await tap(tester, find.byType(Switch));
    await tap(tester, find.text('Turn on'));
    expect(server.sent['PUT /settings'], {'autopilot': true});
    expect(find.textContaining('running your battery'), findsOneWidget);
    expect(find.textContaining('following the plan'), findsOneWidget);
  });

  testWidgets('forecast shows warnings and a table alternative', (
    tester,
  ) async {
    signedInWithHome();
    await launch(tester);
    await openTab(tester, 'Forecast');
    expect(find.text('Check your panels.'), findsOneWidget);
    expect(find.textContaining('Strongest sun'), findsOneWidget);
    expect(find.textContaining('typical pattern'), findsOneWidget);
    await tap(tester, find.text('Show as table'));
    expect(find.text('0.7 kW'), findsNWidgets(24));
    await tap(tester, find.text('48 hours'));
    expect(find.text('Next 48 hours'), findsOneWidget);
  });

  testWidgets('a cut seen by the inverter needs no report', (tester) async {
    signedInWithHome();
    await launch(tester);
    sockets.single.send(gridUp: false);
    await tester.pumpAndSettle();
    await openTab(tester, 'Outages');
    expect(find.text('Power is out at your home'), findsOneWidget);
    expect(find.text('Report a power cut'), findsNothing);
  });

  testWidgets('an outage can be reported and closed', (tester) async {
    signedInWithHome();
    await launch(tester);
    await openTab(tester, 'Outages');
    expect(find.text('No power cuts recorded.'), findsOneWidget);
    await tap(tester, find.text('Report a power cut'));
    expect(server.outages.single['ended_at'], isNull);
    expect(find.text('You reported a power cut'), findsOneWidget);
    expect(find.text('Still out'), findsOneWidget);
    await tap(tester, find.text('Power is back'));
    expect(server.outages.single['ended_at'], isNotNull);
    expect(find.text('Is your power out?'), findsOneWidget);
  });

  testWidgets('saving rates validates, saves and re-plans', (tester) async {
    signedInWithHome();
    await launch(tester);
    await openTab(tester, 'Settings');
    expect(find.textContaining('These are example rates'), findsOneWidget);

    await tester.enterText(field('Peak rate'), 'abc');
    await tap(tester, find.text('Save rates'));
    expect(server.sent, isNot(contains('PUT /settings')));

    await tester.enterText(field('Peak rate'), '62.5');
    await tap(tester, find.text('Save rates'));
    final put = server.sent['PUT /settings'] as Map;
    expect(put['import_peak_rate'], 62.5);
    expect(put, isNot(contains('autopilot')));
    expect(server.sent, contains('POST /plan/run'));
    expect(find.textContaining('These are example rates'), findsNothing);
  });

  testWidgets('editing a home keeps the settings the form does not show', (
    tester,
  ) async {
    signedInWithHome();
    await launch(tester);
    await openTab(tester, 'Settings');
    await tap(tester, find.text('Edit home and system'));
    await tap(tester, find.text('Continue'));
    await tester.enterText(field('Panel capacity'), '8');
    await tap(tester, find.text('Continue'));
    await tap(tester, find.text('Save changes'));

    expect(find.textContaining('8 kW panels'), findsOneWidget);
    expect(server.homes.single, {...FakeServer.home(), 'pv_kwp': 8.0});
    expect(server.sent, contains('POST /forecast/refresh'));
    expect(server.sent, contains('POST /plan/run'));
  });

  testWidgets('a new device key is shown once, then the home is deleted', (
    tester,
  ) async {
    signedInWithHome();
    await launch(tester);
    await openTab(tester, 'Settings');
    await tap(tester, find.text('New device key'));
    await tap(tester, find.text('Get new key'));
    expect(find.textContaining('cd' * 32), findsOneWidget);
    await tap(tester, find.text('I have saved the secret'));
    await tap(tester, find.text('Done'));

    await tap(tester, find.text('Delete home'));
    await tap(tester, find.widgetWithText(FilledButton, 'Delete home'));
    expect(server.homes, isEmpty);
    expect(find.text('Step 1 of 3'), findsOneWidget);
  });

  for (final battery in [10.0, 0.0]) {
    testWidgets('every tab fits with large text (battery $battery kWh)', (
      tester,
    ) async {
      signedInWithHome(batteryKwh: battery);
      await launch(tester, textScale: 1.6);
      sockets.single.send();
      await tester.pumpAndSettle();
      for (final tab in ['Plan', 'Forecast', 'Outages', 'Settings', 'Now']) {
        await openTab(tester, tab);
        expect(tester.takeException(), isNull, reason: tab);
      }
    });
  }
}

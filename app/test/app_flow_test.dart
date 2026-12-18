import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:watt/app.dart';
import 'package:watt/core/token_storage.dart';
import 'package:watt/providers/providers.dart';

import 'fake_server.dart';

Finder field(String label) => find.widgetWithText(TextFormField, label);

void main() {
  late FakeServer server;
  late MemoryTokenStorage storage;

  Future<void> launch(WidgetTester tester) async {
    // A small phone: layouts must not overflow here.
    tester.view.physicalSize = const Size(360, 640);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      ProviderScope(
        retry: (_, _) => null,
        overrides: [
          tokenStorageProvider.overrideWithValue(storage),
          apiClientProvider.overrideWith((_) => server.client(storage)),
        ],
        child: const WattApp(),
      ),
    );
    await tester.pumpAndSettle();
  }

  Future<void> tap(WidgetTester tester, Finder f) async {
    await tester.ensureVisible(f);
    await tester.tap(f);
    await tester.pumpAndSettle();
  }

  setUp(() {
    server = FakeServer();
    storage = MemoryTokenStorage();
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
    expect(find.text('5.5 kW'), findsOneWidget);
    expect(server.homes.single, containsPair('timezone', 'Asia/Karachi'));
    expect(server.homes.single, containsPair('panel_azimuth_deg', 180.0));

    await tap(tester, find.byType(PopupMenuButton<VoidCallback>));
    await tap(tester, find.text('Sign out'));
    expect(find.text('Sign in to Watt'), findsOneWidget);
    expect(storage.tokens, isNull);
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
}

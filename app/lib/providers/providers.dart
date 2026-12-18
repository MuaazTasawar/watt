import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/home_time.dart';
import '../core/token_storage.dart';
import '../models/forecast.dart';
import '../models/home.dart';
import '../models/outage.dart';
import '../models/plan.dart';
import '../models/telemetry.dart';
import '../models/user.dart';
import '../services/auth_service.dart';
import '../services/forecast_service.dart';
import '../services/home_service.dart';
import '../services/location_service.dart';
import '../services/outage_service.dart';
import '../services/plan_service.dart';
import '../services/telemetry_service.dart';

// ---- Infrastructure ----

final tokenStorageProvider = Provider<TokenStorage>(
  (_) => SecureTokenStorage(),
);

final apiClientProvider = Provider<ApiClient>(
  (ref) => ApiClient(storage: ref.watch(tokenStorageProvider)),
);

final authServiceProvider = Provider(
  (ref) => AuthService(ref.watch(apiClientProvider)),
);
final homeServiceProvider = Provider(
  (ref) => HomeService(ref.watch(apiClientProvider)),
);
final locationServiceProvider = Provider((_) => const LocationService());
final telemetryServiceProvider = Provider(
  (ref) => TelemetryService(ref.watch(apiClientProvider)),
);
final forecastServiceProvider = Provider(
  (ref) => ForecastService(ref.watch(apiClientProvider)),
);
final planServiceProvider = Provider(
  (ref) => PlanService(ref.watch(apiClientProvider)),
);
final outageServiceProvider = Provider(
  (ref) => OutageService(ref.watch(apiClientProvider)),
);

// ---- Session ----

/// The signed-in user; null when signed out. Loading/error only while the
/// saved session is being restored at launch.
class AuthController extends AsyncNotifier<User?> {
  @override
  Future<User?> build() {
    ref.watch(apiClientProvider).onSessionExpired = () =>
        state = const AsyncData(null);
    return ref.watch(authServiceProvider).restore();
  }

  // login/register leave `state` alone until they succeed: the screens show
  // their own progress and errors, and the router must not react meanwhile.

  Future<void> login({required String email, required String password}) async {
    final user = await ref
        .read(authServiceProvider)
        .login(email: email, password: password);
    state = AsyncData(user);
  }

  Future<void> register({
    required String name,
    required String email,
    required String password,
  }) async {
    final user = await ref
        .read(authServiceProvider)
        .register(name: name, email: email, password: password);
    state = AsyncData(user);
  }

  Future<void> logout() async {
    final revoke = ref.read(authServiceProvider).logout();
    state = const AsyncData(null);
    await revoke;
  }
}

final authControllerProvider = AsyncNotifierProvider<AuthController, User?>(
  AuthController.new,
);

// ---- Homes ----

/// The signed-in user's homes. Reloads when the account changes.
class HomesController extends AsyncNotifier<List<Home>> {
  @override
  Future<List<Home>> build() async {
    final userId = ref.watch(authControllerProvider.select((a) => a.value?.id));
    if (userId == null) return const [];
    return ref.watch(homeServiceProvider).list();
  }

  Future<CreatedHome> create(HomeSpec spec) async {
    final created = await ref.read(homeServiceProvider).create(spec);
    state = AsyncData([...?state.value, created.home]);
    ref.read(selectedHomeIdProvider.notifier).select(created.home.id);
    return created;
  }

  Future<void> edit(String id, HomeSpec spec) async {
    final updated = await ref.read(homeServiceProvider).update(id, spec);
    state = AsyncData([
      for (final h in state.value ?? const <Home>[]) h.id == id ? updated : h,
    ]);
    unawaited(_rebuild(id));
  }

  /// The forecast and plan are built from the home's specs and cached by the
  /// server, so an edit must rebuild both. Best effort: they also refresh on
  /// their own schedule.
  Future<void> _rebuild(String id) async {
    try {
      await ref.read(forecastServiceProvider).refresh(id);
      await ref.read(planServiceProvider).run(id);
    } on ApiException {
      return;
    }
    if (!ref.mounted) return;
    ref
      ..invalidate(forecastProvider(id))
      ..invalidate(planProvider(id));
  }

  Future<void> delete(String id) async {
    await ref.read(homeServiceProvider).delete(id);
    state = AsyncData([
      for (final h in state.value ?? const <Home>[])
        if (h.id != id) h,
    ]);
  }
}

final homesControllerProvider =
    AsyncNotifierProvider<HomesController, List<Home>>(HomesController.new);

class SelectedHomeId extends Notifier<String?> {
  @override
  String? build() => null;
  void select(String id) => state = id;
}

final selectedHomeIdProvider = NotifierProvider<SelectedHomeId, String?>(
  SelectedHomeId.new,
);

/// The home being viewed: the chosen one, else the first.
final currentHomeProvider = Provider<Home?>((ref) {
  final homes = ref.watch(homesControllerProvider).value ?? const <Home>[];
  if (homes.isEmpty) return null;
  final id = ref.watch(selectedHomeIdProvider);
  return homes.firstWhere((h) => h.id == id, orElse: () => homes.first);
});

/// Times at the current home, in its own time zone.
final homeClockProvider = Provider.autoDispose<HomeClock>(
  (ref) => HomeClock(ref.watch(currentHomeProvider)?.timezone ?? ''),
);

// ---- Per-home data (kept only while a screen shows it) ----

void _refreshEvery(Ref ref, Duration period) {
  final timer = Timer(period, ref.invalidateSelf);
  ref.onDispose(timer.cancel);
}

final deviceStatusProvider = FutureProvider.autoDispose
    .family<DeviceStatus, String>((ref, homeId) {
      _refreshEvery(ref, const Duration(seconds: 30));
      return ref.watch(homeServiceProvider).device(homeId);
    });

final liveSampleProvider = StreamProvider.autoDispose.family<Sample, String>(
  (ref, homeId) => ref.watch(telemetryServiceProvider).live(homeId),
);

/// Ticks so "5 min ago" and "offline" update without new data arriving.
final nowProvider = StreamProvider.autoDispose<DateTime>(
  (_) => Stream.periodic(const Duration(seconds: 15), (_) => DateTime.now()),
);

final energyTodayProvider = FutureProvider.autoDispose
    .family<EnergyTotals, String>((ref, homeId) {
      _refreshEvery(ref, const Duration(minutes: 5));
      return ref.watch(telemetryServiceProvider).today(homeId);
    });

final savingsProvider = FutureProvider.autoDispose.family<Savings, Home>((
  ref,
  home,
) {
  _refreshEvery(ref, const Duration(minutes: 5));
  return ref.watch(planServiceProvider).savings(home);
});

final forecastProvider = FutureProvider.autoDispose.family<Forecast, String>((
  ref,
  homeId,
) {
  _refreshEvery(ref, const Duration(minutes: 15));
  return ref.watch(forecastServiceProvider).get(homeId);
});

final planProvider = FutureProvider.autoDispose.family<Plan, String>((
  ref,
  homeId,
) {
  _refreshEvery(ref, const Duration(minutes: 5));
  return ref.watch(planServiceProvider).plan(homeId);
});

final lastCommandProvider = FutureProvider.autoDispose
    .family<InverterCommand?, String>((ref, homeId) {
      _refreshEvery(ref, const Duration(seconds: 20));
      return ref.watch(planServiceProvider).lastCommand(homeId);
    });

final outageOutlookProvider = FutureProvider.autoDispose
    .family<OutageOutlook, String>((ref, homeId) {
      _refreshEvery(ref, const Duration(minutes: 2));
      return ref.watch(outageServiceProvider).outlook(homeId);
    });

final outageHistoryProvider = FutureProvider.autoDispose
    .family<List<OutageEvent>, String>((ref, homeId) {
      _refreshEvery(ref, const Duration(minutes: 2));
      return ref.watch(outageServiceProvider).history(homeId);
    });

class SettingsController extends AsyncNotifier<HomeSettings> {
  SettingsController(this.homeId);
  final String homeId;

  @override
  Future<HomeSettings> build() =>
      ref.watch(planServiceProvider).settings(homeId);

  /// Saves [changes]; rates and autopilot both change what the plan says.
  Future<void> save(Map<String, dynamic> changes) async {
    final service = ref.read(planServiceProvider);
    final saved = await service.saveSettings(homeId, changes);
    if (!ref.mounted) return;
    state = AsyncData(saved);
    if (!changes.containsKey('autopilot')) {
      // The server re-plans when autopilot turns on, but not for new rates.
      try {
        await service.run(homeId);
      } on ApiException {
        // The rates are saved; the next scheduled plan will use them.
      }
      if (!ref.mounted) return;
    }
    ref
      ..invalidate(planProvider(homeId))
      ..invalidate(lastCommandProvider(homeId))
      ..invalidate(savingsProvider);
  }
}

final settingsProvider = AsyncNotifierProvider.autoDispose
    .family<SettingsController, HomeSettings, String>(SettingsController.new);

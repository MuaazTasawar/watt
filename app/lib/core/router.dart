import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../features/auth/login_screen.dart';
import '../features/auth/register_screen.dart';
import '../features/auth/splash_screen.dart';
import '../features/dashboard/dashboard_screen.dart';
import '../features/forecast/forecast_screen.dart';
import '../features/onboarding/home_setup_screen.dart';
import '../features/outage/outage_screen.dart';
import '../features/plan/plan_screen.dart';
import '../features/settings/settings_screen.dart';
import '../models/home.dart';
import '../models/user.dart';
import '../providers/providers.dart';
import '../widgets/shell_scaffold.dart';

class Routes {
  const Routes._();
  static const splash = '/splash';
  static const login = '/login';
  static const register = '/register';
  static const setup = '/setup';
  static const dashboard = '/';
  static const plan = '/plan';
  static const forecast = '/forecast';
  static const outages = '/outages';
  static const settings = '/settings';
  static const editHome = '/edit-home';
}

/// Decides where the user belongs. Returns null to stay put.
///
/// Pure, so every combination of session and home state can be tested.
String? redirectFor({
  required AsyncValue<User?> auth,
  required AsyncValue<List<Home>> homes,
  required String location,
}) {
  String? go(String target) => location == target ? null : target;

  // Restoring the session (or that failed: the splash offers a retry).
  if (!auth.hasValue) return go(Routes.splash);

  final onAuthPage = location == Routes.login || location == Routes.register;
  if (auth.value == null) return onAuthPage ? null : Routes.login;

  // AsyncLoading also covers a reload after switching accounts, when the
  // previous account's homes are still attached and must not be trusted. A
  // pull-to-refresh keeps AsyncData, so it doesn't bounce to the splash.
  if (homes is AsyncLoading || !homes.hasValue) return go(Routes.splash);
  if (homes.value!.isEmpty) return go(Routes.setup);

  // /setup stays reachable with homes: right after creation it shows the
  // one-time device key, and it is also how another home is added.
  return onAuthPage || location == Routes.splash ? Routes.dashboard : null;
}

final routerProvider = Provider<GoRouter>((ref) {
  final refresh = _RouterRefresh();
  ref.listen(authControllerProvider, (_, _) => refresh.ping());
  ref.listen(homesControllerProvider, (_, _) => refresh.ping());

  final router = GoRouter(
    initialLocation: Routes.splash,
    refreshListenable: refresh,
    redirect: (_, state) => redirectFor(
      auth: ref.read(authControllerProvider),
      homes: ref.read(homesControllerProvider),
      location: state.matchedLocation,
    ),
    routes: [
      GoRoute(path: Routes.splash, builder: (_, _) => const SplashScreen()),
      GoRoute(path: Routes.login, builder: (_, _) => const LoginScreen()),
      GoRoute(path: Routes.register, builder: (_, _) => const RegisterScreen()),
      GoRoute(path: Routes.setup, builder: (_, _) => const HomeSetupScreen()),
      GoRoute(
        path: Routes.editHome,
        builder: (_, _) =>
            HomeSetupScreen(editing: ref.read(currentHomeProvider)),
      ),
      StatefulShellRoute.indexedStack(
        builder: (_, _, shell) => ShellScaffold(shell: shell),
        branches: [
          for (final (path, screen) in const [
            (Routes.dashboard, DashboardScreen()),
            (Routes.plan, PlanScreen()),
            (Routes.forecast, ForecastScreen()),
            (Routes.outages, OutageScreen()),
            (Routes.settings, SettingsScreen()),
          ])
            StatefulShellBranch(
              routes: [GoRoute(path: path, builder: (_, _) => screen)],
            ),
        ],
      ),
    ],
  );
  ref.onDispose(() {
    router.dispose();
    refresh.dispose();
  });
  return router;
});

class _RouterRefresh extends ChangeNotifier {
  void ping() => notifyListeners();
}

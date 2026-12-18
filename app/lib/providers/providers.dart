import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api_client.dart';
import '../core/token_storage.dart';
import '../models/home.dart';
import '../models/user.dart';
import '../services/auth_service.dart';
import '../services/home_service.dart';
import '../services/location_service.dart';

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

final deviceStatusProvider = FutureProvider.autoDispose
    .family<DeviceStatus, String>(
      (ref, homeId) => ref.watch(homeServiceProvider).device(homeId),
    );

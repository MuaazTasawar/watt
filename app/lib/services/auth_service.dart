import '../core/api_client.dart';
import '../models/user.dart';

class AuthService {
  const AuthService(this._api);
  final ApiClient _api;

  Future<User> register({
    required String name,
    required String email,
    required String password,
  }) => _start('/auth/register', {
    'name': name.trim(),
    'email': email.trim(),
    'password': password,
  });

  Future<User> login({required String email, required String password}) =>
      _start('/auth/login', {'email': email.trim(), 'password': password});

  Future<User> _start(String path, Map<String, dynamic> body) async {
    final res = await _api.postPublic(path, body) as Map<String, dynamic>;
    await _api.startSession(res);
    return User.fromJson(res['user'] as Map<String, dynamic>);
  }

  /// The signed-in user from a saved session, or null if signed out.
  /// Throws when the server can't be reached, so being offline is not
  /// mistaken for being signed out.
  Future<User?> restore() async {
    if (!await _api.loadSession()) return null;
    try {
      return User.fromJson(await _api.get('/me') as Map<String, dynamic>);
    } on ApiException catch (e) {
      if (!e.isUnauthorized) rethrow;
      await _api.endSession();
      return null;
    }
  }

  /// Signs out here immediately, then revokes the session on the server if it
  /// can be reached.
  Future<void> logout() async {
    final refresh = await _api.endSession();
    if (refresh == null) return;
    try {
      await _api.postPublic('/auth/logout', {'refresh_token': refresh});
    } on ApiException {
      // Offline: the token is already gone from this device and will expire.
    }
  }
}

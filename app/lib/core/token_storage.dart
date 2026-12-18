import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';

/// An access/refresh token pair.
class AuthTokens {
  const AuthTokens({
    required this.access,
    required this.refresh,
    required this.expiresAt,
  });

  final String access;
  final String refresh;

  /// When the access token expires, on *this device's* clock.
  final DateTime expiresAt;

  /// Builds tokens from a login/refresh response. The lifetime comes from the
  /// JWT's own `exp - iat` and is counted from now, so a phone with a wrong
  /// clock still refreshes at the right moment.
  factory AuthTokens.fromResponse(Map<String, dynamic> json, {DateTime? now}) {
    final access = json['access_token'] as String;
    return AuthTokens(
      access: access,
      refresh: json['refresh_token'] as String,
      expiresAt: (now ?? DateTime.now()).add(_lifetime(access)),
    );
  }

  factory AuthTokens.fromJson(Map<String, dynamic> json) => AuthTokens(
    access: json['access'] as String,
    refresh: json['refresh'] as String,
    expiresAt: DateTime.parse(json['expires_at'] as String),
  );

  Map<String, dynamic> toJson() => {
    'access': access,
    'refresh': refresh,
    'expires_at': expiresAt.toIso8601String(),
  };

  bool expiresWithin(Duration d) => DateTime.now().add(d).isAfter(expiresAt);

  static Duration _lifetime(String jwt) {
    const fallback = Duration(minutes: 10);
    try {
      final payload = base64Url.normalize(jwt.split('.')[1]);
      final claims = jsonDecode(
        utf8.decode(base64Url.decode(payload)),
      ) as Map<String, dynamic>;
      final seconds = (claims['exp'] as num) - (claims['iat'] as num);
      return seconds > 0 ? Duration(seconds: seconds.toInt()) : fallback;
    } catch (_) {
      return fallback;
    }
  }
}

/// Persists the session between launches.
abstract class TokenStorage {
  Future<AuthTokens?> read();
  Future<void> write(AuthTokens tokens);
  Future<void> clear();
}

/// Stores tokens in the Android Keystore / iOS Keychain.
class SecureTokenStorage implements TokenStorage {
  SecureTokenStorage([this._storage = const FlutterSecureStorage()]);

  static const _key = 'watt_session';
  final FlutterSecureStorage _storage;

  @override
  Future<AuthTokens?> read() async {
    try {
      final raw = await _storage.read(key: _key);
      if (raw == null) return null;
      return AuthTokens.fromJson(jsonDecode(raw) as Map<String, dynamic>);
    } catch (_) {
      // Unreadable (e.g. keys lost after a device restore): sign in again
      // rather than leaving the app stuck.
      await clear();
      return null;
    }
  }

  @override
  Future<void> write(AuthTokens tokens) =>
      _storage.write(key: _key, value: jsonEncode(tokens.toJson()));

  @override
  Future<void> clear() async {
    try {
      await _storage.delete(key: _key);
    } catch (_) {
      // Nothing useful to do; the server session is revoked separately.
    }
  }
}

/// In-memory storage for tests.
class MemoryTokenStorage implements TokenStorage {
  MemoryTokenStorage([this.tokens]);
  AuthTokens? tokens;

  @override
  Future<AuthTokens?> read() async => tokens;
  @override
  Future<void> write(AuthTokens t) async => tokens = t;
  @override
  Future<void> clear() async => tokens = null;
}

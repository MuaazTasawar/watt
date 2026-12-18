import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:watt/core/api_client.dart';
import 'package:watt/core/token_storage.dart';

/// A fake Watt API that enforces the real server's rules: access tokens can
/// expire, and refresh tokens are single-use (reuse revokes the session).
class FakeServer implements HttpClientAdapter {
  bool offline = false;
  bool revoked = false;
  int refreshCalls = 0;
  int _generation = 1;
  final List<Map<String, dynamic>> homes = [];
  final List<String> log = [];

  /// Runs while a refresh is in flight, before it is answered.
  Future<void> Function()? duringRefresh;

  static const user = {
    'id': 'u1',
    'email': 'ali@example.com',
    'name': 'Ali',
    'created_at': '2026-01-01T00:00:00Z',
  };

  String get validAccess => 'access-$_generation';
  String get validRefresh => 'refresh-$_generation';

  /// Makes every issued access token invalid, as if it had expired.
  void expireAccess() => _accessExpired = true;
  bool _accessExpired = false;

  ApiClient client(TokenStorage storage) =>
      ApiClient(storage: storage, dio: Dio()..httpClientAdapter = this);

  AuthTokens tokens({Duration expiresIn = const Duration(minutes: 15)}) =>
      AuthTokens(
        access: validAccess,
        refresh: validRefresh,
        expiresAt: DateTime.now().add(expiresIn),
      );

  Map<String, dynamic> _session() => {
    'user': user,
    'access_token': validAccess,
    'refresh_token': validRefresh,
  };

  @override
  Future<ResponseBody> fetch(
    RequestOptions o,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    if (offline) {
      throw DioException.connectionError(requestOptions: o, reason: 'offline');
    }
    await Future<void>.delayed(Duration.zero);
    final path = o.uri.path.replaceFirst('/api/v1', '');
    log.add('${o.method} $path');
    final body = o.data is Map ? o.data as Map : const <String, dynamic>{};

    switch ('${o.method} $path') {
      case 'POST /auth/login':
        return body['password'] == 'correct-horse-battery'
            ? _json(200, _session())
            : _json(401, {'error': 'invalid email or password'});
      case 'POST /auth/refresh':
        refreshCalls++;
        await duringRefresh?.call();
        if (revoked || body['refresh_token'] != validRefresh) {
          revoked = true;
          return _json(401, {'error': 'invalid or expired refresh token'});
        }
        _generation++;
        _accessExpired = false;
        return _json(200, _session());
      case 'POST /auth/logout':
        return ResponseBody.fromString('', 204);
    }

    final authorized =
        !revoked &&
        !_accessExpired &&
        o.headers['Authorization'] == 'Bearer $validAccess';
    if (!authorized) {
      return _json(401, {'error': 'invalid or expired access token'});
    }
    if (path == '/me') return _json(200, user);
    if (path == '/homes' && o.method == 'GET') return _json(200, homes);
    if (path == '/homes') {
      final home = {
        'battery_min_soc': 20,
        ...body.cast<String, dynamic>(),
        'id': 'h${homes.length + 1}',
      };
      homes.add(home);
      return _json(201, {...home, 'device_secret': 'ab' * 32});
    }
    if (path.endsWith('/device')) {
      return _json(200, {
        'online': false,
        'agent_version': '',
        'last_seq': 0,
        'last_seen_at': null,
      });
    }
    return _json(404, {'error': 'route not found'});
  }

  ResponseBody _json(int status, Object body) => ResponseBody.fromString(
    jsonEncode(body),
    status,
    headers: {
      Headers.contentTypeHeader: [Headers.jsonContentType],
    },
  );

  @override
  void close({bool force = false}) {}
}

import 'dart:async';

import 'package:dio/dio.dart';

import 'config.dart';
import 'token_storage.dart';

/// An error the UI can show as-is.
class ApiException implements Exception {
  const ApiException(this.message, {this.statusCode});

  static const network = ApiException(
    "Can't reach Watt. Check your internet connection and try again.",
  );

  final String message;

  /// HTTP status, or null when the server could not be reached.
  final int? statusCode;

  bool get isNetwork => statusCode == null;
  bool get isUnauthorized => statusCode == 401;

  @override
  String toString() => message;
}

/// JSON client for the Watt API with automatic token refresh.
///
/// Refresh tokens are single-use: the server treats a second use as theft and
/// revokes the whole session. Several screens often load at once, so all
/// callers that find the token expired must share *one* refresh request.
class ApiClient {
  ApiClient({required this._storage, Dio? dio}) : _dio = dio ?? Dio() {
    _dio.options
      ..baseUrl = AppConfig.apiBaseUrl
      ..connectTimeout = const Duration(seconds: 10)
      ..sendTimeout = const Duration(seconds: 20)
      ..receiveTimeout = const Duration(seconds: 30)
      // Statuses are handled in _send, not by Dio exceptions.
      ..validateStatus = (_) => true;
  }

  final Dio _dio;
  final TokenStorage _storage;
  AuthTokens? _tokens;
  Future<void>? _refreshing;

  /// Called when the server ends the session (expired or revoked).
  void Function()? onSessionExpired;

  /// Restores the saved session. Returns false if there is none.
  Future<bool> loadSession() async {
    _tokens = await _storage.read();
    return _tokens != null;
  }

  /// Starts a session from a login/register response.
  Future<void> startSession(Map<String, dynamic> response) async {
    final tokens = AuthTokens.fromResponse(response);
    _tokens = tokens;
    await _storage.write(tokens);
  }

  /// Ends the session locally and returns the refresh token to revoke.
  Future<String?> endSession() async {
    final refresh = _tokens?.refresh;
    _tokens = null;
    await _storage.clear();
    return refresh;
  }

  Future<dynamic> get(String path, {Map<String, dynamic>? query}) =>
      _authed('GET', path, query: query);
  Future<dynamic> post(String path, [Object? body]) =>
      _authed('POST', path, body: body);
  Future<dynamic> put(String path, Object body) =>
      _authed('PUT', path, body: body);
  Future<dynamic> delete(String path) => _authed('DELETE', path);

  /// POST without a session (login, register, refresh, logout).
  Future<dynamic> postPublic(String path, Object body) async =>
      _unwrap(await _send('POST', path, body: body));

  /// A valid access token, refreshed first if it is about to expire.
  Future<String> accessToken() async {
    final t = _tokens;
    if (t == null) throw const ApiException('Please sign in.', statusCode: 401);
    if (t.expiresWithin(const Duration(seconds: 30))) await _refresh();
    final current = _tokens;
    if (current == null) throw _sessionEnded;
    return current.access;
  }

  static const _sessionEnded = ApiException(
    'Your session has ended. Please sign in again.',
    statusCode: 401,
  );

  Future<dynamic> _authed(
    String method,
    String path, {
    Object? body,
    Map<String, dynamic>? query,
  }) async {
    final token = await accessToken();
    var res = await _send(method, path, body: body, query: query, token: token);
    if (res.statusCode == 401) {
      // Another request may already have refreshed; only refresh if the token
      // we used is still the current one.
      if (_tokens?.access == token) await _refresh();
      final next = _tokens?.access;
      if (next == null) throw _sessionEnded;
      res = await _send(method, path, body: body, query: query, token: next);
    }
    return _unwrap(res);
  }

  Future<void> _refresh() =>
      _refreshing ??= _doRefresh().whenComplete(() => _refreshing = null);

  Future<void> _doRefresh() async {
    var used = _tokens;
    if (used == null) return;

    // Another browser tab shares this storage and may have rotated already.
    final stored = await _storage.read();
    if (stored != null && stored.refresh != used.refresh) {
      _tokens = used = stored;
      if (!stored.expiresWithin(const Duration(seconds: 30))) return;
    }

    final res = await _send(
      'POST',
      '/auth/refresh',
      body: {'refresh_token': used.refresh},
    );
    // Signed out (or in as someone else) while the request was in flight.
    if (_tokens?.refresh != used.refresh) return;

    if (res.statusCode == 401) {
      await endSession();
      onSessionExpired?.call();
      throw _sessionEnded;
    }
    await startSession(_unwrap(res) as Map<String, dynamic>);
  }

  /// Sends one request. Throws [ApiException.network] only if no response
  /// arrived, so a dropped connection is never mistaken for a sign-out.
  Future<Response<dynamic>> _send(
    String method,
    String path, {
    Object? body,
    Map<String, dynamic>? query,
    String? token,
  }) async {
    try {
      return await _dio.request<dynamic>(
        path,
        data: body,
        queryParameters: query,
        options: Options(
          method: method,
          headers: {if (token != null) 'Authorization': 'Bearer $token'},
        ),
      );
    } on DioException {
      throw ApiException.network;
    }
  }

  dynamic _unwrap(Response<dynamic> res) {
    final code = res.statusCode ?? 0;
    if (code >= 200 && code < 300) return res.data;
    final data = res.data;
    final message = data is Map && data['error'] is String
        ? data['error'] as String
        : 'Something went wrong (error $code). Please try again.';
    throw ApiException(_sentence(message), statusCode: code);
  }

  static String _sentence(String s) =>
      s.isEmpty ? s : s[0].toUpperCase() + s.substring(1);
}

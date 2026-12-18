import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:watt/core/api_client.dart';
import 'package:watt/core/token_storage.dart';

import 'fake_server.dart';

void main() {
  late FakeServer server;
  late MemoryTokenStorage storage;
  late ApiClient api;
  late int expired;

  Future<void> start({Duration expiresIn = const Duration(minutes: 15)}) async {
    server = FakeServer();
    storage = MemoryTokenStorage(server.tokens(expiresIn: expiresIn));
    expired = 0;
    api = server.client(storage)..onSessionExpired = () => expired++;
    await api.loadSession();
  }

  test('parallel requests share one refresh when the token expires', () async {
    await start();
    server.expireAccess();
    final results = await Future.wait([
      for (var i = 0; i < 5; i++) api.get('/me'),
    ]);
    expect(results, everyElement(containsPair('name', 'Ali')));
    expect(server.refreshCalls, 1);
    expect(server.revoked, isFalse, reason: 'a refresh token was reused');
    expect(storage.tokens!.refresh, server.validRefresh);
  });

  test('refreshes before sending when the token is about to expire', () async {
    await start(expiresIn: const Duration(seconds: 5));
    await api.get('/me');
    expect(server.log, ['POST /auth/refresh', 'GET /me']);
  });

  test('a revoked session is cleared and reported once', () async {
    await start();
    server.revoked = true;
    await expectLater(
      api.get('/me'),
      throwsA(isA<ApiException>().having((e) => e.statusCode, 'status', 401)),
    );
    expect(storage.tokens, isNull);
    expect(expired, 1);
  });

  test('being offline does not sign the user out', () async {
    await start(expiresIn: Duration.zero);
    server.offline = true;
    await expectLater(
      api.get('/me'),
      throwsA(isA<ApiException>().having((e) => e.isNetwork, 'network', true)),
    );
    expect(storage.tokens, isNotNull);
    expect(expired, 0);

    server.offline = false;
    expect(await api.get('/me'), containsPair('name', 'Ali'));
  });

  test('signing out during a refresh stays signed out', () async {
    await start(expiresIn: Duration.zero);
    server.duringRefresh = api.endSession;
    await expectLater(api.get('/me'), throwsA(isA<ApiException>()));
    expect(storage.tokens, isNull);
  });

  test('uses tokens another browser tab already refreshed', () async {
    await start(expiresIn: Duration.zero);
    final otherTab = server.client(storage);
    await otherTab.loadSession();
    await otherTab.get('/me');
    expect(await api.get('/me'), containsPair('name', 'Ali'));
    expect(server.refreshCalls, 1);
    expect(server.revoked, isFalse);
  });

  test('token lifetime ignores a wrong device clock', () {
    String part(Object o) =>
        base64Url.encode(utf8.encode(jsonEncode(o))).replaceAll('=', '');
    // Issued by a server whose clock is years away from this device's.
    final jwt = '${part({})}.${part({'iat': 1000, 'exp': 1900})}.sig';
    final now = DateTime(2026);
    final t = AuthTokens.fromResponse({
      'access_token': jwt,
      'refresh_token': 'r',
    }, now: now);
    expect(t.expiresAt, now.add(const Duration(minutes: 15)));
  });
}

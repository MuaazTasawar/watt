import 'package:flutter_test/flutter_test.dart';
import 'package:watt/core/token_storage.dart';
import 'package:watt/models/telemetry.dart';
import 'package:watt/services/telemetry_service.dart';

import 'fake_server.dart';

/// Waits for [done] itself rather than a fixed time, so a slow machine can't
/// fail the test. The test's own timeout catches a condition that never holds.
Future<void> until(bool Function() done) async {
  while (!done()) {
    await Future<void>.delayed(const Duration(milliseconds: 1));
  }
}

void main() {
  late FakeServer server;
  late List<FakeSocket> sockets;
  late TelemetryService service;

  setUp(() async {
    server = FakeServer();
    sockets = [];
    final api = server.client(MemoryTokenStorage(server.tokens()));
    await api.loadSession();
    service = TelemetryService(
      api,
      firstRetry: const Duration(milliseconds: 5),
      open: (uri) {
        final s = FakeSocket(uri);
        sockets.add(s);
        return s.asLive;
      },
    );
  });

  test('connects with a token and reconnects after a drop', () async {
    final got = <Sample>[];
    final sub = service.live('h1').listen(got.add);
    await until(() => sockets.isNotEmpty);
    expect(sockets.single.uri.path, '/api/v1/homes/h1/live');
    expect(sockets.single.uri.scheme, 'ws');
    expect(sockets.single.uri.queryParameters['access_token'], 'access-1');

    sockets[0].send(pv: 1000);
    await until(() => got.length == 1);
    sockets[0].drop();
    await until(() => sockets.length == 2);
    sockets[1].send(pv: 2000);
    await until(() => got.length == 2);
    expect(got.map((s) => s.pvW), [1000, 2000]);
    await sub.cancel();
  });

  test('closes the socket at once when the screen goes away', () async {
    final sub = service.live('h1').listen((_) {});
    await until(() => sockets.isNotEmpty);
    await sub.cancel();
    expect(sockets.single.closed, isTrue);
    // Well past the 5 ms retry delay: proves nothing was scheduled.
    await Future<void>.delayed(const Duration(milliseconds: 50));
    expect(sockets, hasLength(1), reason: 'must not reconnect');
  });

  test('gives up when the session is over instead of retrying', () async {
    server.revoked = true;
    final api = server.client(
      MemoryTokenStorage(server.tokens(expiresIn: Duration.zero)),
    );
    await api.loadSession();
    final s = TelemetryService(api, open: (_) => fail('must not connect'));
    await expectLater(s.live('h1'), emitsDone);
  });
}

import 'dart:async';
import 'dart:convert';

import 'package:web_socket_channel/web_socket_channel.dart';

import '../core/api_client.dart';
import '../core/config.dart';
import '../models/telemetry.dart';

/// An open WebSocket, reduced to what the app needs (easy to fake in tests).
class LiveSocket {
  const LiveSocket(this.messages, this.close);
  final Stream<dynamic> messages;
  final void Function() close;
}

typedef OpenSocket = LiveSocket Function(Uri uri);

LiveSocket _openSocket(Uri uri) {
  final channel = WebSocketChannel.connect(uri);
  // A failed connection is also reported on the stream, where it is handled.
  channel.ready.ignore();
  return LiveSocket(channel.stream, () => channel.sink.close().ignore());
}

class TelemetryService {
  TelemetryService(
    this._api, {
    this.open = _openSocket,
    this.firstRetry = const Duration(seconds: 1),
  });

  final ApiClient _api;
  final OpenSocket open;
  final Duration firstRetry;
  static const _maxRetry = Duration(seconds: 30);

  Future<EnergyTotals> today(String homeId) async => EnergyTotals.fromJson(
    await _api.get('/homes/$homeId/telemetry/energy') as Map<String, dynamic>,
  );

  /// Live readings. Reconnects with growing delays until cancelled, or until
  /// the user is signed out.
  Stream<Sample> live(String homeId) {
    late final StreamController<Sample> out;
    LiveSocket? socket;
    StreamSubscription<dynamic>? sub;
    Timer? timer;
    var delay = firstRetry;
    var cancelled = false;

    late Future<void> Function() connect;

    void retry() {
      sub?.cancel();
      sub = null;
      socket?.close();
      socket = null;
      if (cancelled) return;
      timer?.cancel();
      timer = Timer(delay, connect);
      delay *= 2;
      if (delay > _maxRetry) delay = _maxRetry;
    }

    connect = () async {
      final String token;
      try {
        token = await _api.accessToken();
      } on ApiException catch (e) {
        if (cancelled) return;
        if (e.isUnauthorized) {
          await out.close();
        } else {
          retry();
        }
        return;
      }
      if (cancelled) return;
      // Browsers can't set headers on WebSockets, so the token is a parameter.
      final uri = Uri.parse(
        '${AppConfig.apiBaseUrl.replaceFirst('http', 'ws')}/homes/$homeId/live',
      ).replace(queryParameters: {'access_token': token});
      final s = socket = open(uri);
      sub = s.messages.listen(
        (message) {
          delay = firstRetry;
          out.add(
            Sample.fromJson(
              jsonDecode(message as String) as Map<String, dynamic>,
            ),
          );
        },
        onError: (_) => retry(),
        onDone: retry,
        cancelOnError: true,
      );
    };

    out = StreamController<Sample>(
      onListen: connect,
      onCancel: () {
        cancelled = true;
        timer?.cancel();
        sub?.cancel();
        socket?.close();
      },
    );
    return out.stream;
  }
}

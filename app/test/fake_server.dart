import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:watt/core/api_client.dart';
import 'package:watt/core/token_storage.dart';
import 'package:watt/services/telemetry_service.dart';

/// A fake Watt API that enforces the real server's rules: access tokens can
/// expire, and refresh tokens are single-use (reuse revokes the session).
/// Response shapes are copied from the Go backend.
class FakeServer implements HttpClientAdapter {
  bool offline = false;
  bool revoked = false;
  int refreshCalls = 0;
  int _generation = 1;
  final List<Map<String, dynamic>> homes = [];
  final List<String> log = [];

  /// Bodies of every PUT/POST to a home, by "METHOD /suffix".
  final Map<String, dynamic> sent = {};

  Map<String, dynamic> settings = {
    'autopilot': false,
    'import_offpeak_rate': 45,
    'import_peak_rate': 56,
    'peak_start_hour': 18,
    'peak_end_hour': 22,
    'export_rate': 10,
    'outage_cost_rate': 120,
    'battery_wear_rate': 6,
    'currency': 'PKR',
  };
  final List<Map<String, dynamic>> outages = [];

  /// Runs while a refresh is in flight, before it is answered.
  Future<void> Function()? duringRefresh;

  static const user = {
    'id': 'u1',
    'email': 'ali@example.com',
    'name': 'Ali',
    'created_at': '2026-01-01T00:00:00Z',
  };

  static Map<String, dynamic> home({double batteryKwh = 10}) => {
    'id': 'h1',
    'name': 'Lahore home',
    'lat': 31.5204,
    'lon': 74.3587,
    'timezone': 'Asia/Karachi',
    'pv_kwp': 5.5,
    'panel_tilt_deg': 20,
    'panel_azimuth_deg': 170,
    'battery_kwh': batteryKwh,
    'battery_max_charge_kw': 5,
    'battery_max_discharge_kw': 5,
    'battery_min_soc': 25,
    'battery_round_trip_eff': 0.94,
    'inverter_max_kw': 6,
    'register_map': 'deye_hybrid',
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
    final body = o.data is Map
        ? (o.data as Map).cast<String, dynamic>()
        : const <String, dynamic>{};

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
      final created = {
        'battery_min_soc': 20,
        'battery_round_trip_eff': 0.9,
        'register_map': 'generic_hybrid',
        ...body,
        'id': 'h${homes.length + 1}',
      };
      homes.add(created);
      return _json(201, {...created, 'device_secret': 'ab' * 32});
    }

    final m = RegExp(r'^/homes/([^/]+)(/.*)?$').firstMatch(path);
    final at = homes.indexWhere((h) => h['id'] == m?[1]);
    if (m == null || at < 0) return _json(404, {'error': 'home not found'});
    return _home(o.method, at, m[2] ?? '', body);
  }

  ResponseBody _home(
    String method,
    int at,
    String path,
    Map<String, dynamic> body,
  ) {
    final request = '$method $path';
    if (method != 'GET') sent[request] = body;
    switch (request) {
      case 'PUT ':
        homes[at] = {...body, 'id': homes[at]['id']};
        return _json(200, homes[at]);
      case 'DELETE ':
        homes.removeAt(at);
        return ResponseBody.fromString('', 204);
      case 'POST /device-secret/rotate':
        return _json(200, {...homes[at], 'device_secret': 'cd' * 32});
      case 'GET /device':
        return _json(200, {
          'online': false,
          'agent_version': '',
          'last_seq': 0,
          'last_seen_at': null,
        });
      case 'GET /telemetry/energy':
        return _json(200, {
          'from': _iso(0),
          'to': _iso(0),
          'pv_kwh': 12.34,
          'load_kwh': 9.8,
          'grid_import_kwh': 2.1,
          'grid_export_kwh': 0,
          'battery_charge_kwh': 5,
          'battery_discharge_kwh': 4,
          'outage_minutes': 95,
          'self_sufficiency': 0.78,
        });
      case 'GET /savings':
        return _json(200, {
          'days': 30,
          'currency': 'PKR',
          'total': {'date': 'total', 'saved': 2767.3},
          'daily': [
            {'date': '2020-01-01', 'saved': 2767.3},
          ],
        });
      case 'GET /forecast':
        return _json(200, {
          'id': 1,
          'generated_at': _iso(0),
          'stale': false,
          'model': {
            'pv_calibration': {'global': 1.3, 'warning': 'Check your panels.'},
            'load': {'kind': 'default_profile', 'train_hours': 0},
          },
          'slots': [
            for (var h = 0; h < 48; h++)
              {
                'start': _iso(h),
                'pv_w': h % 24 < 8 ? 2000 + h * 10 : 0,
                'pv_p10': h % 24 < 8 ? 1500 : 0,
                'pv_p90': h % 24 < 8 ? 2600 : 0,
                'load_w': 700,
              },
          ],
        });
      case 'GET /settings':
        return _json(200, settings);
      case 'PUT /settings':
        settings = {...settings, ...body, 'updated_at': _iso(0)};
        return _json(200, settings);
      case 'GET /plan':
        return _json(200, {
          'id': 1,
          'created_at': _iso(0),
          'savings': 28.85,
          'notes': ['No live battery reading; assuming 50% state of charge.'],
          'steps': [
            for (var h = 0; h < 48; h++)
              {
                'start': _iso(h),
                'action': h < 3
                    ? 'self_use'
                    : h < 5
                    ? 'hold'
                    : 'discharge',
                'soc_start_pct': 50,
                'soc_end_pct': 50,
              },
          ],
        });
      case 'POST /plan/run' || 'POST /forecast/refresh':
        return _json(200, {});
      case 'GET /commands':
        return _json(200, [
          {
            'id': 'c1',
            'mode': 'self_use',
            'status': 'applied',
            'issued_at': _iso(0),
          },
        ]);
      case 'GET /outages/forecast':
        return _json(200, {
          'slots': [
            for (var h = 0; h < 24; h++)
              {'start': _iso(h), 'p_outage': h == 4 ? 0.8 : 0.05},
          ],
          'typical_duration_min': 75,
          'expected_outage_hours_24h': 2.1,
          'confidence': 'medium',
          'ongoing_outage': outages.any((e) => e['ended_at'] == null),
          'area': {'cell': 'ttsgk', 'expanded_to_neighbours': true},
        });
      case 'GET /outages':
        return _json(200, {'days': 7, 'events': outages});
      case 'POST /outages/report':
        if (body['status'] == 'down') {
          outages.insert(0, {
            'id': outages.length,
            'source': 'reported',
            'started_at': DateTime.now().toUtc().toIso8601String(),
            'ended_at': null,
          });
        } else {
          outages.first['ended_at'] = DateTime.now().toUtc().toIso8601String();
        }
        return _json(200, {'status': body['status'], 'changed': true});
    }
    return _json(404, {'error': 'route not found'});
  }

  /// The start of the current hour plus [hours].
  static String _iso(int hours) {
    final n = DateTime.now().toUtc();
    return DateTime.utc(
      n.year,
      n.month,
      n.day,
      n.hour + hours,
    ).toIso8601String();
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

/// A WebSocket controlled by the test.
class FakeSocket {
  FakeSocket(this.uri);
  final Uri uri;
  final _messages = StreamController<dynamic>();
  bool closed = false;

  LiveSocket get asLive => LiveSocket(_messages.stream, () => closed = true);

  void send({
    double pv = 2000,
    double load = 800,
    double grid = 0,
    double battery = -1200,
    double soc = 64,
    bool gridUp = true,
    Duration age = Duration.zero,
  }) => _messages.add(
    jsonEncode({
      'ts': DateTime.now().toUtc().subtract(age).toIso8601String(),
      'pv_w': pv,
      'load_w': load,
      'grid_w': grid,
      'battery_w': battery,
      'battery_soc': soc,
      'grid_voltage_v': gridUp ? 230 : 0,
      'grid_available': gridUp,
    }),
  );

  void drop() => _messages.close();
}

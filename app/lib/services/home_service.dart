import '../core/api_client.dart';
import '../models/home.dart';

class HomeService {
  const HomeService(this._api);
  final ApiClient _api;

  Future<List<Home>> list() async {
    final res = await _api.get('/homes') as List<dynamic>;
    return [for (final h in res) Home.fromJson(h as Map<String, dynamic>)];
  }

  Future<CreatedHome> create(HomeSpec spec) async {
    final res =
        await _api.post('/homes', spec.toJson()) as Map<String, dynamic>;
    return CreatedHome(
      home: Home.fromJson(res),
      deviceSecret: res['device_secret'] as String,
    );
  }

  Future<Home> update(String id, HomeSpec spec) async => Home.fromJson(
    await _api.put('/homes/$id', spec.toJson()) as Map<String, dynamic>,
  );

  Future<void> delete(String id) => _api.delete('/homes/$id');

  /// Replaces the device key; the old one stops working immediately.
  Future<CreatedHome> rotateKey(String id) async {
    final res = await _api.post(
      '/homes/$id/device-secret/rotate',
    ) as Map<String, dynamic>;
    return CreatedHome(
      home: Home.fromJson(res),
      deviceSecret: res['device_secret'] as String,
    );
  }

  Future<DeviceStatus> device(String homeId) async => DeviceStatus.fromJson(
    await _api.get('/homes/$homeId/device') as Map<String, dynamic>,
  );
}

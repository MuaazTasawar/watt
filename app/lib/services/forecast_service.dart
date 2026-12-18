import '../core/api_client.dart';
import '../models/forecast.dart';

class ForecastService {
  const ForecastService(this._api);
  final ApiClient _api;

  Future<Forecast> get(String homeId) async => Forecast.fromJson(
    await _api.get('/homes/$homeId/forecast') as Map<String, dynamic>,
  );

  /// Builds a new forecast now instead of serving the cached one.
  Future<void> refresh(String homeId) =>
      _api.post('/homes/$homeId/forecast/refresh');
}

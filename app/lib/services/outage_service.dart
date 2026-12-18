import '../core/api_client.dart';
import '../models/outage.dart';

class OutageService {
  const OutageService(this._api);
  final ApiClient _api;

  Future<OutageOutlook> outlook(String homeId) async => OutageOutlook.fromJson(
    await _api.get('/homes/$homeId/outages/forecast', query: {'hours': 24})
        as Map<String, dynamic>,
  );

  Future<List<OutageEvent>> history(String homeId) async {
    final res = await _api.get(
      '/homes/$homeId/outages',
      query: {'days': 7},
    ) as Map<String, dynamic>;
    return [
      for (final e in res['events'] as List<dynamic>)
        OutageEvent.fromJson(e as Map<String, dynamic>),
    ];
  }

  Future<void> report(String homeId, {required bool down}) => _api.post(
    '/homes/$homeId/outages/report',
    {'status': down ? 'down' : 'up'},
  );
}

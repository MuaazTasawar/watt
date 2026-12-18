import 'package:intl/intl.dart';

import '../core/api_client.dart';
import '../core/home_time.dart';
import '../models/home.dart';
import '../models/plan.dart';

class PlanService {
  const PlanService(this._api);
  final ApiClient _api;

  Future<Plan> plan(String homeId) async => Plan.fromJson(
    await _api.get('/homes/$homeId/plan') as Map<String, dynamic>,
  );

  /// Builds a fresh plan and, with autopilot on, sends it to the inverter.
  Future<void> run(String homeId) => _api.post('/homes/$homeId/plan/run');

  Future<InverterCommand?> lastCommand(String homeId) async {
    final res = await _api.get(
      '/homes/$homeId/commands',
      query: {'limit': 1},
    ) as List<dynamic>;
    return res.isEmpty
        ? null
        : InverterCommand.fromJson(res.first as Map<String, dynamic>);
  }

  Future<HomeSettings> settings(String homeId) async => HomeSettings.fromJson(
    await _api.get('/homes/$homeId/settings') as Map<String, dynamic>,
  );

  /// Updates only the fields in [changes].
  Future<HomeSettings> saveSettings(
    String homeId,
    Map<String, dynamic> changes,
  ) async => HomeSettings.fromJson(
    await _api.put('/homes/$homeId/settings', changes) as Map<String, dynamic>,
  );

  Future<Savings> savings(Home home, {int days = 30}) async {
    final res = await _api.get(
      '/homes/${home.id}/savings',
      query: {'days': days},
    ) as Map<String, dynamic>;
    final today = HomeClock(home.timezone).local(DateTime.now());
    return Savings.fromJson(res, today: DateFormat('yyyy-MM-dd').format(today));
  }
}

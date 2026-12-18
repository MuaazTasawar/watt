import 'home.dart';

double _d(Object? v) => (v as num).toDouble();

/// One live inverter reading, in watts.
class Sample {
  const Sample({
    required this.at,
    required this.pvW,
    required this.loadW,
    required this.gridW,
    required this.batteryW,
    required this.soc,
    required this.gridAvailable,
  });

  final DateTime at;
  final double pvW;
  final double loadW;

  /// Positive when importing, negative when exporting.
  final double gridW;

  /// Positive when discharging into the home, negative when charging.
  final double batteryW;

  /// Battery charge in percent.
  final double soc;
  final bool gridAvailable;

  /// Below this a flow is measurement noise, not worth showing.
  static const idleW = 30.0;

  factory Sample.fromJson(Map<String, dynamic> j) => Sample(
    at: DateTime.parse(j['ts'] as String),
    pvW: _d(j['pv_w']),
    loadW: _d(j['load_w']),
    gridW: _d(j['grid_w']),
    batteryW: _d(j['battery_w']),
    soc: _d(j['battery_soc']),
    gridAvailable: j['grid_available'] as bool,
  );

  bool isStale(DateTime now) => now.difference(at) > const Duration(minutes: 2);

  /// What is happening, in one sentence.
  String get headline {
    final sources = [
      if (pvW > idleW) 'solar',
      if (batteryW > idleW) 'battery',
      if (gridW > idleW) 'the grid',
    ];
    final running = switch (sources) {
      [] => 'Almost no power in use',
      [final a] => 'Running on $a',
      [final a, final b] => 'Running on $a and $b',
      _ => 'Running on solar, battery and the grid',
    };
    final also = [
      if (batteryW < -idleW) 'charging the battery',
      if (gridW < -idleW) 'exporting to the grid',
    ].join(' and ');
    final text = also.isEmpty ? running : '$running, $also';
    return gridAvailable ? text : 'Power is out. $text';
  }

  /// How long the battery lasts or takes to fill at the current rate, or null
  /// when it is idle. During an outage the inverter may use charge below the
  /// normal reserve, down to about 5%.
  String? batteryOutlook(Home home) {
    if (batteryW.abs() <= idleW) return null;
    if (batteryW < 0) {
      if (soc >= 99) return null;
      final h = (100 - soc) / 100 * home.batteryKwh * 1000 / -batteryW;
      return 'full in ${_about(h)}';
    }
    final floor = gridAvailable ? home.batteryMinSoc : 5.0;
    if (soc <= floor) return null;
    final h = (soc - floor) / 100 * home.batteryKwh * 1000 / batteryW;
    return gridAvailable
        ? 'reaches its reserve in ${_about(h)}'
        : '${_about(h)} of backup left';
  }

  static String _about(double hours) {
    if (hours > 24) return 'more than a day';
    if (hours >= 1) {
      final h = hours.round();
      return 'about $h hour${h == 1 ? '' : 's'}';
    }
    final m = (hours * 60 / 5).ceil() * 5;
    return 'about $m min';
  }
}

/// Energy totals since midnight at the home, in kWh.
class EnergyTotals {
  const EnergyTotals({
    required this.pv,
    required this.load,
    required this.gridImport,
    required this.gridExport,
    required this.outageMinutes,
  });

  final double pv;
  final double load;
  final double gridImport;
  final double gridExport;
  final double outageMinutes;

  factory EnergyTotals.fromJson(Map<String, dynamic> j) => EnergyTotals(
    pv: _d(j['pv_kwh']),
    load: _d(j['load_kwh']),
    gridImport: _d(j['grid_import_kwh']),
    gridExport: _d(j['grid_export_kwh']),
    outageMinutes: _d(j['outage_minutes']),
  );
}

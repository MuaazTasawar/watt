double _d(Object? v) => (v as num).toDouble();

/// One forecast hour; power values are averages over the hour, in watts.
class ForecastSlot {
  const ForecastSlot({
    required this.start,
    required this.pvW,
    required this.pvLow,
    required this.pvHigh,
    required this.loadW,
  });

  final DateTime start;
  final double pvW;
  final double pvLow;
  final double pvHigh;
  final double loadW;

  factory ForecastSlot.fromJson(Map<String, dynamic> j) => ForecastSlot(
    start: DateTime.parse(j['start'] as String),
    pvW: _d(j['pv_w']),
    pvLow: _d(j['pv_p10']),
    pvHigh: _d(j['pv_p90']),
    loadW: _d(j['load_w']),
  );
}

class Forecast {
  const Forecast({
    required this.generatedAt,
    required this.slots,
    required this.stale,
    required this.learnsUsage,
    this.warning,
  });

  final DateTime generatedAt;
  final List<ForecastSlot> slots;

  /// The weather service was unreachable, so this is an older forecast.
  final bool stale;

  /// False until there is enough history to predict this home's own usage.
  final bool learnsUsage;

  /// Set when the panels perform very differently from their specs.
  final String? warning;

  factory Forecast.fromJson(Map<String, dynamic> j) {
    final model = j['model'] as Map<String, dynamic>;
    final load = model['load'] as Map<String, dynamic>?;
    return Forecast(
      generatedAt: DateTime.parse(j['generated_at'] as String),
      slots: [
        for (final s in j['slots'] as List<dynamic>)
          ForecastSlot.fromJson(s as Map<String, dynamic>),
      ],
      stale: j['stale'] as bool? ?? false,
      learnsUsage: load?['kind'] != 'default_profile',
      warning:
          (model['pv_calibration'] as Map<String, dynamic>)['warning']
              as String?,
    );
  }

  /// Slots from the current hour on, at most [hours] of them.
  List<ForecastSlot> next(int hours, DateTime now) => slots
      .where((s) => s.start.add(const Duration(hours: 1)).isAfter(now))
      .take(hours)
      .toList();
}

/// The three-hour window with the most sun, or null when there is none.
({DateTime start, DateTime end})? sunniestWindow(List<ForecastSlot> slots) {
  double best = 100; // ignore a trickle
  int? at;
  for (var i = 0; i + 3 <= slots.length; i++) {
    final w = slots[i].pvW + slots[i + 1].pvW + slots[i + 2].pvW;
    if (w > best) {
      best = w;
      at = i;
    }
  }
  if (at == null) return null;
  return (
    start: slots[at].start,
    end: slots[at + 2].start.add(const Duration(hours: 1)),
  );
}

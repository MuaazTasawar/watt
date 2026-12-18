double _d(Object? v) => (v as num).toDouble();

class OutageSlot {
  const OutageSlot(this.start, this.probability);
  final DateTime start;
  final double probability;
}

/// Outage chances for the coming hours in the home's neighbourhood.
class OutageOutlook {
  const OutageOutlook({
    required this.slots,
    required this.expectedHours,
    required this.typicalMinutes,
    required this.confidence,
    required this.ongoing,
    this.reportingNow,
    this.downNow,
  });

  final List<OutageSlot> slots;
  final double expectedHours;
  final double typicalMinutes;
  final String confidence;
  final bool ongoing;

  /// Null when too few homes nearby report to share counts privately.
  final int? reportingNow;
  final int? downNow;

  factory OutageOutlook.fromJson(Map<String, dynamic> j) {
    final area = j['area'] as Map<String, dynamic>;
    return OutageOutlook(
      slots: [
        for (final s in j['slots'] as List<dynamic>)
          OutageSlot(
            DateTime.parse((s as Map<String, dynamic>)['start'] as String),
            _d(s['p_outage']),
          ),
      ],
      expectedHours: _d(j['expected_outage_hours_24h']),
      typicalMinutes: _d(j['typical_duration_min']),
      confidence: j['confidence'] as String,
      ongoing: j['ongoing_outage'] as bool,
      reportingNow: area['reporting_now'] as int?,
      downNow: area['down_now'] as int?,
    );
  }

  /// The next hour, within a day, when a cut is a real possibility.
  OutageSlot? nextRisk(DateTime now) {
    for (final s in slots.take(24)) {
      if (s.start.isAfter(now) && s.probability >= 0.4) return s;
    }
    return null;
  }
}

/// An outage this home went through.
class OutageEvent {
  const OutageEvent({
    required this.reported,
    required this.startedAt,
    this.endedAt,
  });

  /// Reported by the user, rather than detected by the inverter.
  final bool reported;
  final DateTime startedAt;
  final DateTime? endedAt;

  bool get isOpen => endedAt == null;

  factory OutageEvent.fromJson(Map<String, dynamic> j) => OutageEvent(
    reported: j['source'] == 'reported',
    startedAt: DateTime.parse(j['started_at'] as String),
    endedAt: j['ended_at'] == null
        ? null
        : DateTime.parse(j['ended_at'] as String),
  );
}

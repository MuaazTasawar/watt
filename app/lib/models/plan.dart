double _d(Object? v) => (v as num).toDouble();

enum PlanAction {
  selfUse('Normal use', 'Solar first, then battery, then grid'),
  charge('Charge the battery', 'From solar and the grid'),
  hold('Save the battery', 'Solar and the grid cover the home'),
  discharge('Use the battery', 'Instead of buying from the grid');

  const PlanAction(this.label, this.detail);
  final String label;
  final String detail;

  static PlanAction parse(String s) => switch (s) {
    'charge' => charge,
    'hold' => hold,
    'discharge' => discharge,
    _ => selfUse,
  };
}

/// What the battery should do in one hour.
class PlanStep {
  const PlanStep({
    required this.start,
    required this.action,
    required this.socStart,
    required this.socEnd,
  });

  final DateTime start;
  final PlanAction action;
  final double socStart;
  final double socEnd;

  /// The first step may start mid-hour but always ends on the hour.
  DateTime get end => start.add(const Duration(hours: 1));

  factory PlanStep.fromJson(Map<String, dynamic> j) => PlanStep(
    start: DateTime.parse(j['start'] as String),
    action: PlanAction.parse(j['action'] as String),
    socStart: _d(j['soc_start_pct']),
    socEnd: _d(j['soc_end_pct']),
  );
}

class Plan {
  const Plan({
    required this.createdAt,
    required this.steps,
    required this.savings,
    required this.notes,
  });

  final DateTime createdAt;
  final List<PlanStep> steps;

  /// Expected gain over the inverter's normal mode, counting electricity,
  /// battery wear and the cost of power cuts.
  final double savings;
  final List<String> notes;

  factory Plan.fromJson(Map<String, dynamic> j) => Plan(
    createdAt: DateTime.parse(j['created_at'] as String),
    steps: [
      for (final s in j['steps'] as List<dynamic>)
        PlanStep.fromJson(s as Map<String, dynamic>),
    ],
    savings: _d(j['savings']),
    notes: [for (final n in j['notes'] as List<dynamic>? ?? []) n as String],
  );
}

/// Consecutive hours with the same action.
class PlanBlock {
  const PlanBlock(this.action, this.start, this.end, this.socEnd);
  final PlanAction action;
  final DateTime start;
  final DateTime end;
  final double socEnd;
}

List<PlanBlock> groupSteps(Iterable<PlanStep> steps) {
  final out = <PlanBlock>[];
  for (final s in steps) {
    if (out.isNotEmpty && out.last.action == s.action) {
      final last = out.removeLast();
      out.add(PlanBlock(s.action, last.start, s.end, s.socEnd));
    } else {
      out.add(PlanBlock(s.action, s.start, s.end, s.socEnd));
    }
  }
  return out;
}

/// The last instruction sent to the inverter.
class InverterCommand {
  const InverterCommand({
    required this.mode,
    required this.status,
    required this.issuedAt,
  });

  final String mode;
  final String status;
  final DateTime issuedAt;

  factory InverterCommand.fromJson(Map<String, dynamic> j) => InverterCommand(
    mode: j['mode'] as String,
    status: j['status'] as String,
    issuedAt: DateTime.parse(j['issued_at'] as String),
  );

  String get summary => switch (status) {
    'applied' => 'The inverter is following the plan',
    'sent' => 'Waiting for the inverter to confirm',
    'rejected' => 'The Watt device refused the last instruction as unsafe',
    'expired' => "The inverter didn't confirm the last instruction",
    _ => "The last instruction couldn't be delivered",
  };

  bool get isProblem => status != 'applied' && status != 'sent';
}

/// Electricity rates and autopilot for a home.
class HomeSettings {
  const HomeSettings({
    required this.autopilot,
    required this.offPeakRate,
    required this.peakRate,
    required this.peakStart,
    required this.peakEnd,
    required this.exportRate,
    required this.outageCost,
    required this.batteryWear,
    required this.saved,
  });

  final bool autopilot;
  final double offPeakRate;
  final double peakRate;
  final int peakStart;
  final int peakEnd;
  final double exportRate;
  final double outageCost;
  final double batteryWear;

  /// False while the home still uses the built-in example rates.
  final bool saved;

  factory HomeSettings.fromJson(Map<String, dynamic> j) => HomeSettings(
    autopilot: j['autopilot'] as bool,
    offPeakRate: _d(j['import_offpeak_rate']),
    peakRate: _d(j['import_peak_rate']),
    peakStart: (j['peak_start_hour'] as num).toInt(),
    peakEnd: (j['peak_end_hour'] as num).toInt(),
    exportRate: _d(j['export_rate']),
    outageCost: _d(j['outage_cost_rate']),
    batteryWear: _d(j['battery_wear_rate']),
    saved: j['updated_at'] != null,
  );
}

/// Money saved against buying everything from the grid, in rupees.
class Savings {
  const Savings({required this.today, required this.total, required this.days});

  final double today;
  final double total;

  /// Days in the window that have any readings.
  final int days;

  factory Savings.fromJson(Map<String, dynamic> j, {required String today}) {
    final daily = [
      for (final d in j['daily'] as List<dynamic>) d as Map<String, dynamic>,
    ];
    return Savings(
      today: daily
          .where((d) => d['date'] == today)
          .fold(0, (sum, d) => sum + _d(d['saved'])),
      total: _d((j['total'] as Map<String, dynamic>)['saved']),
      days: daily.length,
    );
  }
}

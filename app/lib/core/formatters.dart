import 'package:intl/intl.dart';

/// Display formatting shared across screens.
class Fmt {
  const Fmt._();

  static final _whole = NumberFormat('#,##0');
  static final _trimmed = NumberFormat('#,##0.##');

  /// 6.5 -> "6.5", 10.0 -> "10"
  static String number(num v) => _trimmed.format(v);

  /// Watts to a readable power: 640 -> "640 W", 2350 -> "2.4 kW"
  static String power(num watts) => watts.abs() < 1000
      ? '${_whole.format(watts)} W'
      : '${(watts / 1000).toStringAsFixed(1)} kW';

  static String energy(num kwh) => '${kwh.toStringAsFixed(1)} kWh';

  static String rupees(num v) =>
      v < 0 ? '-Rs ${_whole.format(-v)}' : 'Rs ${_whole.format(v)}';

  static String percent(num v) => '${v.round()}%';

  /// "just now", "5 min ago", "3 h ago", "2 d ago"
  static String ago(DateTime t, {DateTime? now}) {
    final d = (now ?? DateTime.now()).difference(t);
    if (d.inMinutes < 1) return 'just now';
    if (d.inHours < 1) return '${d.inMinutes} min ago';
    if (d.inDays < 1) return '${d.inHours} h ago';
    return '${d.inDays} d ago';
  }
}

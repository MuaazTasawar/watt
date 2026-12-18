import 'package:intl/intl.dart';
import 'package:timezone/data/latest_10y.dart' as tzdata;
import 'package:timezone/timezone.dart' as tz;

/// Shows times in the *home's* time zone. Peak rates and load-shedding follow
/// the clock at the home, which matters to someone checking it from abroad.
class HomeClock {
  HomeClock(String timezone) : _location = _find(timezone);

  final tz.Location? _location;
  static bool _loaded = false;

  static tz.Location? _find(String name) {
    if (!_loaded) {
      tzdata.initializeTimeZones();
      _loaded = true;
    }
    try {
      return tz.getLocation(name);
    } catch (_) {
      return null; // unknown zone: fall back to the phone's own
    }
  }

  DateTime local(DateTime t) {
    final l = _location;
    return l == null ? t.toLocal() : tz.TZDateTime.from(t, l);
  }

  /// "6 PM"
  String hour(DateTime t) => DateFormat('h a').format(local(t));

  /// "6:05 PM"
  String time(DateTime t) => DateFormat('h:mm a').format(local(t));

  /// "Today", "Tomorrow", "Yesterday" or "Fri 18 Dec"
  String day(DateTime t, {DateTime? now}) {
    DateTime date(DateTime d) => DateTime.utc(d.year, d.month, d.day);
    final days = date(local(t))
        .difference(date(local(now ?? DateTime.now())))
        .inDays;
    return switch (days) {
      0 => 'Today',
      1 => 'Tomorrow',
      -1 => 'Yesterday',
      _ => DateFormat('EEE d MMM').format(local(t)),
    };
  }

  /// "Tomorrow, 6 PM"
  String dayHour(DateTime t, {DateTime? now}) =>
      '${day(t, now: now)}, ${hour(t)}';
}

/// An hour of the day as a label: 0 -> "12 AM", 18 -> "6 PM", 24 -> "Midnight"
String hourOfDay(int h) =>
    h == 24 ? 'Midnight' : DateFormat('h a').format(DateTime(2000, 1, 1, h));

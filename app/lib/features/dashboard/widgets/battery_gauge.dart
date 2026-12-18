import 'package:flutter/material.dart';

import '../../../core/formatters.dart';
import '../../../core/theme.dart';
import '../../../models/home.dart';
import '../../../models/telemetry.dart';
import '../../../widgets/async_section.dart';

/// Battery charge, the reserve kept for power cuts, and what happens next.
class BatteryGauge extends StatelessWidget {
  const BatteryGauge({
    required this.sample,
    required this.home,
    required this.live,
    super.key,
  });

  final Sample sample;
  final Home home;
  final bool live;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final low = sample.soc < home.batteryMinSoc;
    final color = low ? context.energy.outage : context.energy.battery;
    final stored = sample.soc / 100 * home.batteryKwh;

    final doing = sample.batteryW < -Sample.idleW
        ? 'Charging at ${Fmt.power(-sample.batteryW)}'
        : sample.batteryW > Sample.idleW
        ? 'Supplying ${Fmt.power(sample.batteryW)}'
        : 'Idle';
    final next = sample.batteryOutlook(home);

    return SectionCard(
      title: 'Battery',
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            crossAxisAlignment: WrapCrossAlignment.end,
            spacing: 12,
            children: [
              Text(
                Fmt.percent(sample.soc),
                style: theme.textTheme.displayMedium?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
              Padding(
                // Sits near the large number's baseline.
                padding: const EdgeInsets.only(bottom: 8),
                child: Text('${Fmt.energy(stored)} stored'),
              ),
            ],
          ),
          const SizedBox(height: 12),
          ExcludeSemantics(
            child: SizedBox(
              height: 20,
              width: double.infinity,
              child: CustomPaint(
                painter: _MeterPainter(
                  fraction: (sample.soc / 100).clamp(0, 1),
                  reserve: (home.batteryMinSoc / 100).clamp(0, 1),
                  color: color,
                  marker: theme.colorScheme.onSurface,
                ),
              ),
            ),
          ),
          const SizedBox(height: 8),
          if (live) Text(next == null ? doing : '$doing, $next'),
          const SizedBox(height: 4),
          if (low)
            Notice(
              'Below the ${Fmt.percent(home.batteryMinSoc)} reserve',
              icon: Icons.warning_amber,
              color: color,
            )
          else
            Text(
              'The mark is your ${Fmt.percent(home.batteryMinSoc)} reserve, '
              'kept for power cuts.',
              style: theme.textTheme.bodySmall,
            ),
        ],
      ),
    );
  }
}

class _MeterPainter extends CustomPainter {
  const _MeterPainter({
    required this.fraction,
    required this.reserve,
    required this.color,
    required this.marker,
  });

  final double fraction;
  final double reserve;
  final Color color;
  final Color marker;

  @override
  void paint(Canvas canvas, Size size) {
    const barHeight = 12.0;
    final top = (size.height - barHeight) / 2;
    final bar = RRect.fromRectAndRadius(
      Rect.fromLTWH(0, top, size.width, barHeight),
      const Radius.circular(6),
    );
    canvas
      ..drawRRect(bar, Paint()..color = color.withValues(alpha: 0.22))
      ..save()
      ..clipRRect(bar)
      ..drawRect(
        Rect.fromLTWH(0, top, size.width * fraction, barHeight),
        Paint()..color = color,
      )
      ..restore();
    if (reserve > 0) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          Rect.fromLTWH(size.width * reserve - 1, 0, 2, size.height),
          const Radius.circular(1),
        ),
        Paint()..color = marker,
      );
    }
  }

  @override
  bool shouldRepaint(_MeterPainter old) =>
      old.fraction != fraction ||
      old.reserve != reserve ||
      old.color != color ||
      old.marker != marker;
}

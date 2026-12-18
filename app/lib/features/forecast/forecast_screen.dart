import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/formatters.dart';
import '../../core/theme.dart';
import '../../models/forecast.dart';
import '../../providers/providers.dart';
import '../../widgets/async_section.dart';
import '../../widgets/charts.dart';

/// Expected solar output and home use.
class ForecastScreen extends ConsumerStatefulWidget {
  const ForecastScreen({super.key});

  @override
  ConsumerState<ForecastScreen> createState() => _ForecastScreenState();
}

class _ForecastScreenState extends ConsumerState<ForecastScreen> {
  int _hours = 24;

  @override
  Widget build(BuildContext context) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const SizedBox();
    final provider = forecastProvider(home.id);
    return RefreshablePage(
      onRefresh: () async {
        ref.invalidate(provider);
        await ref.read(provider.future);
      },
      children: [
        SegmentedButton<int>(
          segments: const [
            ButtonSegment(value: 24, label: Text('24 hours')),
            ButtonSegment(value: 48, label: Text('48 hours')),
          ],
          selected: {_hours},
          onSelectionChanged: (s) => setState(() => _hours = s.first),
        ),
        AsyncSection(
          value: ref.watch(provider),
          onRetry: () => ref.invalidate(provider),
          builder: _view,
        ),
      ],
    );
  }

  Widget _view(Forecast f) {
    final clock = ref.watch(homeClockProvider);
    final slots = f.next(_hours, DateTime.now());
    if (slots.isEmpty) {
      return const Text('No forecast for the coming hours yet.');
    }
    double kwh(double Function(ForecastSlot) w) =>
        slots.fold(0.0, (sum, s) => sum + w(s)) / 1000;
    final sun = kwh((s) => s.pvW);
    final use = kwh((s) => s.loadW);
    final best = sunniestWindow(slots);
    final bestText = best == null
        ? ''
        : ' Strongest sun: ${clock.dayHour(best.start)} to '
              '${clock.hour(best.end)}, a good time for heavy appliances.';

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      spacing: 16,
      children: [
        if (f.stale)
          Notice(
            'The weather service is unavailable. This forecast is from '
            '${Fmt.ago(f.generatedAt)}.',
            icon: Icons.cloud_off_outlined,
          ),
        if (f.warning case final w?)
          Notice(w, icon: Icons.warning_amber, color: context.energy.outage),
        SectionCard(
          title: 'Next ${slots.length} hours',
          subtitle:
              'About ${Fmt.energy(sun)} of solar for ${Fmt.energy(use)} of '
              'home use.$bestText',
          child: HourlyLineChart(
            times: [for (final s in slots) s.start],
            series: [
              ChartSeries(
                'Solar',
                context.energy.solar,
                [for (final s in slots) s.pvW / 1000],
                low: [for (final s in slots) s.pvLow / 1000],
                high: [for (final s in slots) s.pvHigh / 1000],
              ),
              ChartSeries('Home use', context.energy.load, [
                for (final s in slots) s.loadW / 1000,
              ]),
            ],
            clock: clock,
            format: (v) => '${Fmt.number(v)} kW',
            summary:
                'Hourly forecast: about ${Fmt.energy(sun)} of solar and '
                '${Fmt.energy(use)} of home use.',
          ),
        ),
        Text(
          'The shaded band is the likely range for solar. Clouds make it wider.'
          '${f.learnsUsage ? '' : ' Home use is a typical pattern until Watt '
                    'has a day of your own readings.'}',
          style: Theme.of(context).textTheme.bodySmall,
        ),
      ],
    );
  }
}

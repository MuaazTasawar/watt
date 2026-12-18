import 'dart:math' as math;

import 'package:fl_chart/fl_chart.dart';
import 'package:flutter/material.dart';

import '../core/home_time.dart';
import 'async_section.dart';

/// A clean axis maximum (with four equal steps) at or above [v].
double niceMax(double v) {
  if (v <= 0) return 4;
  final step = v / 4;
  final mag = math.pow(10, (math.log(step) / math.ln10).floor()).toDouble();
  for (final m in [1.0, 2.0, 2.5, 5.0, 10.0]) {
    if (step <= m * mag * 1.0001) return m * mag * 4;
  }
  return v;
}

/// One line on an hourly chart.
class ChartSeries {
  const ChartSeries(
    this.name,
    this.color,
    this.values, {
    this.low,
    this.high,
    this.filled = false,
  });

  final String name;
  final Color color;
  final List<double> values;

  /// Likely range, drawn as a light band.
  final List<double>? low;
  final List<double>? high;
  final bool filled;
}

/// A horizontal line that marks a limit, named on the chart.
class ChartLimit {
  const ChartLimit(this.label, this.value);
  final String label;
  final double value;
}

FlTitlesData _titles(
  BuildContext context,
  List<DateTime> times,
  HomeClock clock,
  double step,
  String Function(double) format,
) {
  final style = Theme.of(context).textTheme.labelSmall;
  // Label 12 AM, 6 AM, 12 PM and 6 PM; every 12 hours on longer charts.
  final every = times.length > 30 ? 12 : 6;
  const none = AxisTitles();
  return FlTitlesData(
    topTitles: none,
    rightTitles: none,
    leftTitles: AxisTitles(
      sideTitles: SideTitles(
        showTitles: true,
        reservedSize: 40,
        interval: step,
        getTitlesWidget: (v, meta) => SideTitleWidget(
          meta: meta,
          child: Text(format(v), style: style),
        ),
      ),
    ),
    bottomTitles: AxisTitles(
      sideTitles: SideTitles(
        showTitles: true,
        reservedSize: 28,
        interval: 1,
        getTitlesWidget: (v, meta) {
          final i = v.round();
          if (v != i || i < 0 || i >= times.length) return const SizedBox();
          if (clock.local(times[i]).hour % every != 0) return const SizedBox();
          return SideTitleWidget(
            meta: meta,
            // Keeps a label at the very edge from being cut off.
            fitInside: SideTitleFitInsideData.fromTitleMeta(
              meta,
              distanceFromEdge: 0,
            ),
            child: Text(clock.hour(times[i]), style: style),
          );
        },
      ),
    ),
  );
}

FlGridData _grid(BuildContext context, double step) => FlGridData(
  drawVerticalLine: false,
  horizontalInterval: step,
  getDrawingHorizontalLine: (_) => FlLine(
    color: Theme.of(context).colorScheme.outlineVariant.withValues(alpha: 0.5),
    strokeWidth: 1,
  ),
);

/// Hourly lines with a crosshair tooltip and a table alternative.
class HourlyLineChart extends StatelessWidget {
  const HourlyLineChart({
    required this.times,
    required this.series,
    required this.clock,
    required this.format,
    required this.summary,
    this.maxY,
    this.limit,
    super.key,
  });

  final List<DateTime> times;
  final List<ChartSeries> series;
  final HomeClock clock;
  final String Function(double) format;

  /// Spoken by screen readers in place of the drawing.
  final String summary;
  final double? maxY;
  final ChartLimit? limit;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final top =
        maxY ??
        niceMax(
          [
            for (final s in series) ...[...s.values, ...?s.high],
          ].fold(0, math.max),
        );
    List<FlSpot> spots(List<double> v) => [
      for (final (i, y) in v.indexed) FlSpot(i.toDouble(), y),
    ];
    LineChartBarData edge(List<double> v) => LineChartBarData(
      spots: spots(v),
      color: Colors.transparent,
      barWidth: 0,
      dotData: const FlDotData(show: false),
    );

    final bars = <LineChartBarData>[];
    final bands = <BetweenBarsData>[];
    final owner = <int, ChartSeries>{}; // bar index -> series, for tooltips
    for (final s in series) {
      if (s.low != null && s.high != null) {
        bands.add(
          BetweenBarsData(
            fromIndex: bars.length,
            toIndex: bars.length + 1,
            color: s.color.withValues(alpha: 0.18),
          ),
        );
        bars
          ..add(edge(s.low!))
          ..add(edge(s.high!));
      }
      owner[bars.length] = s;
      bars.add(
        LineChartBarData(
          spots: spots(s.values),
          color: s.color,
          barWidth: 2,
          isStrokeCapRound: true,
          isStrokeJoinRound: true,
          dotData: const FlDotData(show: false),
          belowBarData: BarAreaData(
            show: s.filled,
            color: s.color.withValues(alpha: 0.1),
          ),
        ),
      );
    }

    return _ChartFrame(
      summary: summary,
      legend: series.length < 2 ? const [] : series,
      times: times,
      clock: clock,
      format: format,
      columns: series,
      limit: limit,
      chart: LineChart(
        duration: Duration.zero,
        LineChartData(
          minX: 0,
          maxX: math.max(1, times.length - 1).toDouble(),
          minY: 0,
          maxY: top,
          lineBarsData: bars,
          betweenBarsData: bands,
          borderData: FlBorderData(show: false),
          gridData: _grid(context, top / 4),
          titlesData: _titles(context, times, clock, top / 4, format),
          extraLinesData: ExtraLinesData(
            horizontalLines: [
              if (limit case final l?)
                HorizontalLine(
                  y: l.value,
                  color: scheme.onSurfaceVariant,
                  strokeWidth: 1.5,
                  dashArray: const [6, 4],
                  label: HorizontalLineLabel(
                    show: true,
                    alignment: Alignment.topLeft,
                    style: Theme.of(context).textTheme.labelSmall,
                    labelResolver: (_) => '${l.label} ${format(l.value)}',
                  ),
                ),
            ],
          ),
          lineTouchData: LineTouchData(
            touchSpotThreshold: 40,
            // A hairline crosshair and a ringed dot on each visible line.
            getTouchedSpotIndicator: (bar, indexes) => [
              for (final _ in indexes)
                bar.barWidth == 0
                    ? null
                    : TouchedSpotIndicatorData(
                        FlLine(color: scheme.outline, strokeWidth: 1),
                        FlDotData(
                          getDotPainter: (_, _, bar, _) => FlDotCirclePainter(
                            radius: 4,
                            color: bar.color!,
                            strokeWidth: 2,
                            strokeColor: scheme.surfaceContainerLow,
                          ),
                        ),
                      ),
            ],
            touchTooltipData: LineTouchTooltipData(
              fitInsideHorizontally: true,
              fitInsideVertically: true,
              getTooltipColor: (_) => scheme.inverseSurface,
              getTooltipItems: (touched) {
                final style = TextStyle(color: scheme.onInverseSurface);
                var first = true;
                return [
                  for (final t in touched)
                    if (owner[t.barIndex] case final s?)
                      () {
                        final head = first
                            ? '${clock.dayHour(times[t.spotIndex])}\n'
                            : '';
                        first = false;
                        return LineTooltipItem(
                          '$head${s.name}: ${format(t.y)}',
                          style,
                        );
                      }()
                    else
                      null,
                ];
              },
            ),
          ),
        ),
      ),
    );
  }
}

/// Hourly columns for a single measure.
class HourlyBarChart extends StatelessWidget {
  const HourlyBarChart({
    required this.times,
    required this.series,
    required this.clock,
    required this.format,
    required this.summary,
    required this.maxY,
    super.key,
  });

  final List<DateTime> times;
  final ChartSeries series;
  final HomeClock clock;
  final String Function(double) format;
  final String summary;
  final double maxY;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return _ChartFrame(
      summary: summary,
      legend: const [],
      times: times,
      clock: clock,
      format: format,
      columns: [series],
      chart: LayoutBuilder(
        builder: (context, box) {
          final slot = (box.maxWidth - 40) / math.max(1, times.length);
          return BarChart(
            duration: Duration.zero,
            BarChartData(
              minY: 0,
              maxY: maxY,
              alignment: BarChartAlignment.spaceAround,
              borderData: FlBorderData(show: false),
              gridData: _grid(context, maxY / 4),
              titlesData: _titles(context, times, clock, maxY / 4, format),
              barGroups: [
                for (final (i, v) in series.values.indexed)
                  BarChartGroupData(
                    x: i,
                    barRods: [
                      BarChartRodData(
                        toY: v,
                        color: series.color,
                        width: (slot - 2).clamp(2, 24).toDouble(),
                        borderRadius: const BorderRadius.vertical(
                          top: Radius.circular(4),
                        ),
                      ),
                    ],
                  ),
              ],
              barTouchData: BarTouchData(
                touchExtraThreshold: const EdgeInsets.only(top: 200),
                touchTooltipData: BarTouchTooltipData(
                  fitInsideHorizontally: true,
                  fitInsideVertically: true,
                  getTooltipColor: (_) => scheme.inverseSurface,
                  getTooltipItem: (group, _, rod, _) => BarTooltipItem(
                    '${clock.dayHour(times[group.x])}\n${format(rod.toY)}',
                    TextStyle(color: scheme.onInverseSurface),
                  ),
                ),
              ),
            ),
          );
        },
      ),
    );
  }
}

/// Legend, chart, and a button that swaps the chart for a table.
class _ChartFrame extends StatefulWidget {
  const _ChartFrame({
    required this.summary,
    required this.legend,
    required this.chart,
    required this.times,
    required this.clock,
    required this.format,
    required this.columns,
    this.limit,
  });

  final String summary;
  final List<ChartSeries> legend;
  final Widget chart;
  final List<DateTime> times;
  final HomeClock clock;
  final String Function(double) format;
  final List<ChartSeries> columns;
  final ChartLimit? limit;

  @override
  State<_ChartFrame> createState() => _ChartFrameState();
}

class _ChartFrameState extends State<_ChartFrame> {
  bool _table = false;

  @override
  Widget build(BuildContext context) {
    final w = widget;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (w.legend.isNotEmpty) ...[
          Wrap(
            spacing: 16,
            runSpacing: 4,
            children: [
              for (final s in w.legend)
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Container(width: 14, height: 3, color: s.color),
                    const SizedBox(width: 8),
                    Text(s.name),
                  ],
                ),
            ],
          ),
          const SizedBox(height: 12),
        ],
        if (_table)
          _buildTable(context)
        else
          Semantics(
            label: w.summary,
            image: true,
            excludeSemantics: true,
            child: SizedBox(height: 220, child: w.chart),
          ),
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton(
            onPressed: () => setState(() => _table = !_table),
            child: Text(_table ? 'Show as chart' : 'Show as table'),
          ),
        ),
      ],
    );
  }

  Widget _buildTable(BuildContext context) {
    final w = widget;
    const numbers = TextStyle(fontFeatures: [FontFeature.tabularFigures()]);
    Widget cell(String t, {bool end = true, TextStyle? style}) => Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Text(t, textAlign: end ? TextAlign.end : null, style: style),
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Table(
          columnWidths: const {0: FlexColumnWidth(1.6)},
          children: [
            TableRow(
              children: [
                cell('Hour', end: false),
                for (final s in w.columns) cell(s.name),
              ],
            ),
            for (var i = 0; i < w.times.length; i++)
              TableRow(
                children: [
                  cell(w.clock.dayHour(w.times[i]), end: false),
                  for (final s in w.columns)
                    cell(
                      i < s.values.length ? w.format(s.values[i]) : '',
                      style: numbers,
                    ),
                ],
              ),
          ],
        ),
        if (w.limit case final l?)
          Notice('${l.label}: ${w.format(l.value)}', icon: Icons.remove),
      ],
    );
  }
}

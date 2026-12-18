import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api_client.dart';
import '../../core/formatters.dart';
import '../../core/theme.dart';
import '../../models/outage.dart';
import '../../providers/providers.dart';
import '../../widgets/async_section.dart';
import '../../widgets/charts.dart';

/// Power cuts: report one, see what is likely, and what has happened.
class OutageScreen extends ConsumerWidget {
  const OutageScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const SizedBox();
    final outlook = outageOutlookProvider(home.id);
    final history = outageHistoryProvider(home.id);
    return RefreshablePage(
      onRefresh: () async {
        ref
          ..invalidate(outlook)
          ..invalidate(history);
        await ref.read(outlook.future);
      },
      children: [
        _ReportCard(homeId: home.id),
        AsyncSection(
          value: ref.watch(outlook),
          onRetry: () => ref.invalidate(outlook),
          builder: (o) => _OutlookCard(o),
        ),
        AsyncSection(
          value: ref.watch(history),
          onRetry: () => ref.invalidate(history),
          builder: (events) => _HistoryCard(events),
        ),
      ],
    );
  }
}

class _ReportCard extends ConsumerStatefulWidget {
  const _ReportCard({required this.homeId});
  final String homeId;

  @override
  ConsumerState<_ReportCard> createState() => _ReportCardState();
}

class _ReportCardState extends ConsumerState<_ReportCard> {
  bool _busy = false;

  Future<void> _report(bool down) async {
    setState(() => _busy = true);
    try {
      await ref.read(outageServiceProvider).report(widget.homeId, down: down);
      ref
        ..invalidate(outageOutlookProvider(widget.homeId))
        ..invalidate(outageHistoryProvider(widget.homeId));
      await ref.read(outageHistoryProvider(widget.homeId).future);
      if (mounted) {
        showMessage(
          context,
          down
              ? 'Reported. This also warns homes near you.'
              : 'Thanks, marked as back on.',
        );
      }
    } on ApiException catch (e) {
      if (mounted) showMessage(context, e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final events = ref.watch(outageHistoryProvider(widget.homeId)).value ?? [];
    final open = events.where((e) => e.isOpen).toList();
    final reported = open.any((e) => e.reported);
    // The live reading knows first; the recorded event follows seconds later.
    final live = ref.watch(liveSampleProvider(widget.homeId)).value;
    final detected =
        open.any((e) => !e.reported) ||
        (live != null &&
            !live.gridAvailable &&
            !live.isStale(ref.watch(nowProvider).value ?? DateTime.now()));
    // "Ongoing" includes this home, so it only means the neighbours once this
    // home's own outages are known.
    final nearby =
        ref.watch(outageHistoryProvider(widget.homeId)).hasValue &&
        (ref.watch(outageOutlookProvider(widget.homeId)).value?.ongoing ??
            false);
    final out = reported || detected;

    final (title, detail) = switch ((detected, reported, nearby)) {
      (true, _, _) => (
        'Power is out at your home',
        'Your inverter noticed, so there is nothing to report.',
      ),
      (_, true, _) => (
        'You reported a power cut',
        'Tell Watt when the power is back.',
      ),
      (_, _, true) => (
        'Homes near you have lost power',
        'Is yours out too? Reporting it helps your neighbours.',
      ),
      _ => (
        'Is your power out?',
        'Reports warn homes near you and improve the forecast.',
      ),
    };

    return SectionCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 16,
        children: [
          ListTile(
            contentPadding: EdgeInsets.zero,
            leading: Icon(
              out || nearby ? Icons.power_off : Icons.power_outlined,
              color: out || nearby ? context.energy.outage : null,
            ),
            title: Text(title, style: Theme.of(context).textTheme.titleMedium),
            subtitle: Text(detail),
          ),
          if (reported)
            FilledButton(
              onPressed: _busy ? null : () => _report(false),
              child: const Text('Power is back'),
            )
          else if (!detected)
            OutlinedButton(
              onPressed: _busy ? null : () => _report(true),
              child: const Text('Report a power cut'),
            ),
        ],
      ),
    );
  }
}

class _OutlookCard extends ConsumerWidget {
  const _OutlookCard(this.outlook);
  final OutageOutlook outlook;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final clock = ref.watch(homeClockProvider);
    final o = outlook;
    final risk = o.nextRisk(DateTime.now());
    final expected = o.expectedHours < 0.5
        ? 'Less than half an hour'
        : 'About ${Fmt.number(o.expectedHours)} hours';
    final trust = switch (o.confidence) {
      'high' => 'Based on plenty of readings from your area.',
      'medium' => 'Based on a limited number of readings from your area.',
      _ =>
        'There are few readings from your area yet, so this leans on a '
            'national average.',
    };

    return SectionCard(
      title: 'Chance of a power cut',
      subtitle:
          '$expected without power expected in the next 24 hours.'
          '${risk == null ? '' : ' Most likely from ${clock.dayHour(risk.start)}.'}',
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 8,
        children: [
          HourlyBarChart(
            times: [for (final s in o.slots) s.start],
            series: ChartSeries('Chance', context.energy.outage, [
              for (final s in o.slots) s.probability * 100,
            ]),
            clock: clock,
            format: Fmt.percent,
            maxY: 100,
            summary:
                'Hourly chance of a power cut. $expected expected in the '
                'next 24 hours.',
          ),
          if (o.reportingNow case final n?)
            Notice(
              '${o.downNow} of $n homes nearby are without power now.',
              icon: Icons.holiday_village_outlined,
            ),
          Text(
            'Cuts here usually last about ${Fmt.minutes(o.typicalMinutes)}. '
            '$trust',
            style: Theme.of(context).textTheme.bodySmall,
          ),
        ],
      ),
    );
  }
}

class _HistoryCard extends ConsumerWidget {
  const _HistoryCard(this.events);
  final List<OutageEvent> events;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final clock = ref.watch(homeClockProvider);
    return SectionCard(
      title: 'Your last 7 days',
      child: events.isEmpty
          ? const Text('No power cuts recorded.')
          : Column(
              children: [
                for (final e in events.take(20))
                  MergeSemantics(
                    child: ListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(
                        '${clock.day(e.startedAt)}, ${clock.time(e.startedAt)}',
                      ),
                      subtitle: Text(
                        e.reported ? 'You reported it' : 'Seen by the inverter',
                      ),
                      trailing: Text(
                        e.isOpen
                            ? 'Still out'
                            : Fmt.minutes(
                                e.endedAt!.difference(e.startedAt).inSeconds /
                                    60,
                              ),
                      ),
                    ),
                  ),
              ],
            ),
    );
  }
}

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api_client.dart';
import '../../core/formatters.dart';
import '../../core/theme.dart';
import '../../models/home.dart';
import '../../models/plan.dart';
import '../../providers/providers.dart';
import '../../widgets/async_section.dart';
import '../../widgets/charts.dart';

/// The battery schedule for the next day, and whether Watt carries it out.
class PlanScreen extends ConsumerWidget {
  const PlanScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const SizedBox();
    if (!home.hasBattery) {
      return const RefreshablePage(
        onRefresh: _nothing,
        children: [
          SectionCard(
            title: 'No battery to plan for',
            child: Text(
              'Watt schedules when a battery charges and discharges. If you '
              'add one, enter it under Settings, Edit home and system.',
            ),
          ),
        ],
      );
    }
    return RefreshablePage(
      onRefresh: () async {
        ref
          ..invalidate(planProvider(home.id))
          ..invalidate(lastCommandProvider(home.id));
        await ref.read(planProvider(home.id).future);
      },
      children: [
        _AutopilotCard(home: home),
        AsyncSection(
          value: ref.watch(planProvider(home.id)),
          onRetry: () => ref.invalidate(planProvider(home.id)),
          builder: (plan) => _PlanView(plan: plan, home: home),
        ),
      ],
    );
  }

  static Future<void> _nothing() async {}
}

class _AutopilotCard extends ConsumerStatefulWidget {
  const _AutopilotCard({required this.home});
  final Home home;

  @override
  ConsumerState<_AutopilotCard> createState() => _AutopilotCardState();
}

class _AutopilotCardState extends ConsumerState<_AutopilotCard> {
  bool _busy = false;

  Future<void> _set(bool on) async {
    if (on &&
        !await confirm(
          context,
          title: 'Turn on autopilot?',
          message:
              'Watt will control when your battery charges and discharges. '
              'You can turn it off at any time. If Watt loses its connection, '
              'your inverter returns to normal on its own.',
          action: 'Turn on',
        )) {
      return;
    }
    if (!mounted) return;
    setState(() => _busy = true);
    try {
      await ref.read(settingsProvider(widget.home.id).notifier).save({
        'autopilot': on,
      });
    } on ApiException catch (e) {
      if (mounted) showMessage(context, e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final id = widget.home.id;
    return AsyncSection<HomeSettings>(
      value: ref.watch(settingsProvider(id)),
      onRetry: () => ref.invalidate(settingsProvider(id)),
      builder: (settings) {
        final on = settings.autopilot;
        final command = on ? ref.watch(lastCommandProvider(id)).value : null;
        return SectionCard(
          child: Column(
            children: [
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Autopilot'),
                subtitle: Text(
                  _busy
                      ? 'Updating...'
                      : on
                      ? 'Watt is running your battery to this plan.'
                      : 'Off. This plan is only a suggestion.',
                ),
                value: on,
                onChanged: _busy ? null : _set,
              ),
              if (command != null) ...[
                const SizedBox(height: 8),
                Notice(
                  '${command.summary} (${Fmt.ago(command.issuedAt)}).',
                  icon: command.isProblem
                      ? Icons.warning_amber
                      : command.status == 'applied'
                      ? Icons.check_circle_outline
                      : Icons.schedule,
                  color: command.isProblem ? context.energy.outage : null,
                ),
              ],
            ],
          ),
        );
      },
    );
  }
}

class _PlanView extends ConsumerWidget {
  const _PlanView({required this.plan, required this.home});
  final Plan plan;
  final Home home;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final clock = ref.watch(homeClockProvider);
    final now = DateTime.now();
    final steps = plan.steps.where((s) => s.end.isAfter(now)).take(24).toList();
    final hours = plan.steps.length;
    if (steps.isEmpty) return const Text('No plan for the coming hours yet.');

    // Below Rs 1 the optimizer found nothing worth changing.
    final gain = plan.savings >= 1
        ? 'Worth about ${Fmt.rupees(plan.savings)} over the next $hours hours '
              "compared with the inverter's normal mode, counting electricity, "
              'battery wear and power cuts.'
        : "The inverter's normal mode is already the best choice for the next "
              '$hours hours.';

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      spacing: 16,
      children: [
        for (final n in plan.notes) Notice(n, icon: Icons.info_outline),
        SectionCard(
          title: 'Next 24 hours',
          subtitle: gain,
          child: Column(
            children: [
              for (final b in groupSteps(steps))
                MergeSemantics(
                  child: ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: Icon(_icon(b.action)),
                    title: Text(b.action.label),
                    subtitle: Text(
                      '${b.start.isBefore(now) ? 'Now' : clock.dayHour(b.start)}'
                      ' to ${clock.hour(b.end)}, ending at '
                      '${Fmt.percent(b.socEnd)}\n${b.action.detail}',
                    ),
                  ),
                ),
            ],
          ),
        ),
        SectionCard(
          title: 'Battery level',
          child: HourlyLineChart(
            times: [for (final s in steps) s.start, steps.last.end],
            series: [
              ChartSeries('Battery', context.energy.battery, [
                for (final s in steps) s.socStart,
                steps.last.socEnd,
              ], filled: true),
            ],
            clock: clock,
            format: Fmt.percent,
            maxY: 100,
            limit: ChartLimit('Reserve', home.batteryMinSoc),
            summary:
                'Planned battery level, from ${Fmt.percent(steps.first.socStart)} '
                'now to ${Fmt.percent(steps.last.socEnd)} in '
                '${steps.length} hours.',
          ),
        ),
      ],
    );
  }

  static IconData _icon(PlanAction a) => switch (a) {
    PlanAction.selfUse => Icons.autorenew,
    PlanAction.charge => Icons.battery_charging_full,
    PlanAction.hold => Icons.lock_outline,
    PlanAction.discharge => Icons.arrow_outward,
  };
}

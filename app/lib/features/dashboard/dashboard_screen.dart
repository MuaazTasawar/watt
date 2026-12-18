import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/formatters.dart';
import '../../core/router.dart';
import '../../core/theme.dart';
import '../../models/home.dart';
import '../../models/telemetry.dart';
import '../../providers/providers.dart';
import '../../widgets/async_section.dart';
import 'widgets/battery_gauge.dart';
import 'widgets/energy_flow_card.dart';

/// What the home is doing right now.
class DashboardScreen extends ConsumerStatefulWidget {
  const DashboardScreen({super.key});

  @override
  ConsumerState<DashboardScreen> createState() => _DashboardScreenState();
}

class _DashboardScreenState extends ConsumerState<DashboardScreen> {
  late final AppLifecycleListener _lifecycle;

  @override
  void initState() {
    super.initState();
    // Phones silently drop sockets while the app is in the background.
    _lifecycle = AppLifecycleListener(
      onResume: () => ref.invalidate(liveSampleProvider),
    );
  }

  @override
  void dispose() {
    _lifecycle.dispose();
    super.dispose();
  }

  Future<void> _refresh(Home home) async {
    ref
      ..invalidate(liveSampleProvider(home.id))
      ..invalidate(deviceStatusProvider(home.id))
      ..invalidate(energyTodayProvider(home.id))
      ..invalidate(savingsProvider(home))
      ..invalidate(outageOutlookProvider(home.id));
    await ref.read(energyTodayProvider(home.id).future);
  }

  @override
  Widget build(BuildContext context) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const SizedBox();
    final sample = ref.watch(liveSampleProvider(home.id)).value;
    final now = ref.watch(nowProvider).value ?? DateTime.now();
    final live = sample != null && !sample.isStale(now);

    return RefreshablePage(
      onRefresh: () => _refresh(home),
      children: [
        if (live)
          Semantics(
            liveRegion: true,
            child: Text(
              sample.headline,
              style: Theme.of(context).textTheme.headlineSmall,
            ),
          )
        else
          _DeviceCard(homeId: home.id),
        if (live && sample.gridAvailable) _OutageRisk(homeId: home.id),
        if (sample != null) ...[
          EnergyFlowCard(
            sample: sample,
            hasBattery: home.hasBattery,
            live: live,
          ),
          if (home.hasBattery)
            BatteryGauge(sample: sample, home: home, live: live),
          _TodayCard(home: home),
        ],
      ],
    );
  }
}

/// Connection status, shown only while there is no live data.
class _DeviceCard extends ConsumerWidget {
  const _DeviceCard({required this.homeId});
  final String homeId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final status = ref.watch(deviceStatusProvider(homeId));
    final muted = Theme.of(context).colorScheme.onSurfaceVariant;
    final (icon, color, title, detail) = switch (status) {
      AsyncValue(:final error?) => (
        Icons.cloud_off_outlined,
        muted,
        "Couldn't check the inverter",
        '$error',
      ),
      AsyncValue(value: final s?) when s.online => (
        Icons.sensors,
        muted,
        'Connecting to live data...',
        '',
      ),
      AsyncValue(value: final s?) when s.lastSeenAt != null => (
        Icons.sensors_off,
        context.energy.outage,
        'Inverter offline',
        'Last reading ${Fmt.ago(s.lastSeenAt!)}. Check that the Watt device '
            'has power and internet.',
      ),
      AsyncValue(hasValue: true) => (
        Icons.sensors_off,
        muted,
        'Waiting for your inverter',
        'Start the Watt device with the home ID and secret from setup. Live '
            'data appears here by itself.',
      ),
      _ => (Icons.sensors, muted, 'Checking the inverter...', ''),
    };
    return Card(
      child: ListTile(
        contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
        leading: Icon(icon, color: color),
        title: Text(title, style: Theme.of(context).textTheme.titleMedium),
        subtitle: detail.isEmpty ? null : Text(detail),
      ),
    );
  }
}

/// A heads-up when a power cut is likely in the next day. Silent otherwise.
class _OutageRisk extends ConsumerWidget {
  const _OutageRisk({required this.homeId});
  final String homeId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final risk = ref
        .watch(outageOutlookProvider(homeId))
        .value
        ?.nextRisk(DateTime.now());
    if (risk == null) return const SizedBox.shrink();
    final clock = ref.watch(homeClockProvider);
    return InkWell(
      onTap: () => context.go(Routes.outages),
      child: Notice(
        'Power cut likely: ${clock.dayHour(risk.start)} '
        '(${Fmt.percent(risk.probability * 100)} chance)',
        icon: Icons.warning_amber,
        color: context.energy.outage,
      ),
    );
  }
}

class _TodayCard extends ConsumerWidget {
  const _TodayCard({required this.home});
  final Home home;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final savings = ref.watch(savingsProvider(home)).value;
    final ownRates = ref.watch(settingsProvider(home.id)).value?.saved ?? true;
    return SectionCard(
      title: 'Today',
      child: AsyncSection<EnergyTotals>(
        value: ref.watch(energyTodayProvider(home.id)),
        onRetry: () => ref.invalidate(energyTodayProvider(home.id)),
        builder: (e) => Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _Stat('Solar made', Fmt.energy(e.pv)),
            _Stat('Home used', Fmt.energy(e.load)),
            _Stat('Bought from the grid', Fmt.energy(e.gridImport)),
            if (e.gridExport >= 0.05)
              _Stat('Sold to the grid', Fmt.energy(e.gridExport)),
            if (e.outageMinutes >= 1)
              _Stat('Without grid power', Fmt.minutes(e.outageMinutes)),
            if (savings != null) ...[
              const Divider(height: 24),
              _Stat('Saved today', Fmt.rupees(savings.today)),
              _Stat(
                savings.days < 2
                    ? 'Saved so far'
                    : 'Saved over ${savings.days} days',
                Fmt.rupees(savings.total),
              ),
              const SizedBox(height: 8),
              Text(
                ownRates
                    ? 'Compared with buying all your electricity.'
                    : 'Uses example rates. Enter the rates from your bill in '
                          'Settings for real figures.',
                style: Theme.of(context).textTheme.bodySmall,
              ),
            ],
          ],
        ),
      ),
    );
  }
}

class _Stat extends StatelessWidget {
  const _Stat(this.label, this.value);
  final String label;
  final String value;

  @override
  Widget build(BuildContext context) => MergeSemantics(
    child: Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(
        children: [
          Expanded(child: Text(label)),
          const SizedBox(width: 12),
          Text(value, style: Theme.of(context).textTheme.titleMedium),
        ],
      ),
    ),
  );
}

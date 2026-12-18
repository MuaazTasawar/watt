import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/formatters.dart';
import '../../core/router.dart';
import '../../core/theme.dart';
import '../../models/home.dart';
import '../../providers/providers.dart';
import '../../widgets/page_body.dart';

/// The selected home: device connection and system specs.
class DashboardScreen extends ConsumerWidget {
  const DashboardScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const Scaffold(); // the router is moving away
    final homes = ref.watch(homesControllerProvider).value!;

    return Scaffold(
      appBar: AppBar(
        title: Text(home.name),
        actions: [
          PopupMenuButton<VoidCallback>(
            tooltip: 'Homes and account',
            onSelected: (action) => action(),
            itemBuilder: (_) => [
              if (homes.length > 1) ...[
                for (final h in homes)
                  CheckedPopupMenuItem(
                    checked: h.id == home.id,
                    value: () =>
                        ref.read(selectedHomeIdProvider.notifier).select(h.id),
                    child: Text(h.name),
                  ),
                const PopupMenuDivider(),
              ],
              PopupMenuItem(
                value: () => context.go(Routes.setup),
                child: const Text('Add another home'),
              ),
              PopupMenuItem(
                value: ref.read(authControllerProvider.notifier).logout,
                child: const Text('Sign out'),
              ),
            ],
          ),
        ],
      ),
      body: RefreshIndicator(
        onRefresh: () async {
          try {
            ref.invalidate(deviceStatusProvider(home.id));
            await ref.read(deviceStatusProvider(home.id).future);
          } catch (_) {
            // The card shows the error.
          }
        },
        child: PageBody(
          children: [
            _DeviceCard(homeId: home.id),
            const SizedBox(height: 16),
            _SystemCard(home: home),
          ],
        ),
      ),
    );
  }
}

class _DeviceCard extends ConsumerWidget {
  const _DeviceCard({required this.homeId});
  final String homeId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final status = ref.watch(deviceStatusProvider(homeId));
    final (icon, color, title, detail) = switch (status) {
      AsyncValue(:final error?) => (
        Icons.cloud_off_outlined,
        context.energy.load,
        "Couldn't check the inverter",
        '$error',
      ),
      AsyncValue(value: final s?) when s.online => (
        Icons.sensors,
        context.energy.battery,
        'Inverter connected',
        'Last reading ${Fmt.ago(s.lastSeenAt!)}',
      ),
      AsyncValue(value: final s?) when s.lastSeenAt != null => (
        Icons.sensors_off,
        context.energy.outage,
        'Inverter offline',
        'Last reading ${Fmt.ago(s.lastSeenAt!)}. Check the Watt device has '
            'power and internet.',
      ),
      AsyncValue(hasValue: true) => (
        Icons.sensors_off,
        context.energy.load,
        'Waiting for your inverter',
        'Start the Watt device with the home ID and secret from setup. '
            'Then pull down to refresh.',
      ),
      _ => (Icons.sensors, context.energy.load, 'Checking the inverter...', ''),
    };
    final text = Theme.of(context).textTheme;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Icon(icon, color: color),
            const SizedBox(width: 16),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(title, style: text.titleMedium),
                  if (detail.isNotEmpty) ...[
                    const SizedBox(height: 4),
                    Text(detail),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _SystemCard extends StatelessWidget {
  const _SystemCard({required this.home});
  final Home home;

  @override
  Widget build(BuildContext context) {
    final c = context.energy;
    final rows = [
      (Icons.wb_sunny_outlined, c.solar, 'Panels', home.pvKwp, 'kW'),
      (Icons.electrical_services, c.grid, 'Inverter', home.inverterMaxKw, 'kW'),
      if (home.hasBattery)
        (
          Icons.battery_charging_full,
          c.battery,
          'Battery',
          home.batteryKwh,
          'kWh',
        ),
    ];
    return Card(
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Column(
          children: [
            for (final (icon, color, label, value, unit) in rows)
              ListTile(
                leading: Icon(icon, color: color),
                title: Text(label),
                trailing: Text(
                  '${Fmt.number(value)} $unit',
                  style: Theme.of(context).textTheme.titleMedium,
                ),
              ),
          ],
        ),
      ),
    );
  }
}

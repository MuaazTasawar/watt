import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../providers/providers.dart';

/// The app frame: current home at the top, five tabs at the bottom.
class ShellScaffold extends ConsumerWidget {
  const ShellScaffold({required this.shell, super.key});
  final StatefulNavigationShell shell;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const Scaffold(); // the router is moving away
    final homes = ref.watch(homesControllerProvider).value!;

    return Scaffold(
      appBar: AppBar(
        title: homes.length < 2
            ? Text(home.name)
            : PopupMenuButton<String>(
                tooltip: 'Switch home',
                onSelected: ref.read(selectedHomeIdProvider.notifier).select,
                itemBuilder: (_) => [
                  for (final h in homes)
                    CheckedPopupMenuItem(
                      checked: h.id == home.id,
                      value: h.id,
                      child: Text(h.name),
                    ),
                ],
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Flexible(
                      child: Text(home.name, overflow: TextOverflow.ellipsis),
                    ),
                    const Icon(Icons.arrow_drop_down),
                  ],
                ),
              ),
      ),
      body: shell,
      bottomNavigationBar: NavigationBar(
        selectedIndex: shell.currentIndex,
        onDestinationSelected: (i) =>
            shell.goBranch(i, initialLocation: i == shell.currentIndex),
        destinations: const [
          NavigationDestination(
            icon: Icon(Icons.bolt_outlined),
            selectedIcon: Icon(Icons.bolt),
            label: 'Now',
          ),
          NavigationDestination(
            icon: Icon(Icons.battery_charging_full_outlined),
            label: 'Plan',
          ),
          NavigationDestination(
            icon: Icon(Icons.wb_sunny_outlined),
            selectedIcon: Icon(Icons.wb_sunny),
            label: 'Forecast',
          ),
          NavigationDestination(
            icon: Icon(Icons.power_off_outlined),
            selectedIcon: Icon(Icons.power_off),
            label: 'Outages',
          ),
          NavigationDestination(icon: Icon(Icons.tune), label: 'Settings'),
        ],
      ),
    );
  }
}

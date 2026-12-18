import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/api_client.dart';
import '../../core/formatters.dart';
import '../../core/home_time.dart';
import '../../core/router.dart';
import '../../models/home.dart';
import '../../models/plan.dart';
import '../../providers/providers.dart';
import '../../widgets/async_section.dart';
import '../../widgets/page_body.dart';
import '../onboarding/home_setup_screen.dart';

class SettingsScreen extends ConsumerWidget {
  const SettingsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final home = ref.watch(currentHomeProvider);
    if (home == null) return const SizedBox();
    final settings = settingsProvider(home.id);
    return RefreshablePage(
      onRefresh: () async {
        ref.invalidate(settings);
        await ref.read(settings.future);
      },
      children: [
        AsyncSection(
          value: ref.watch(settings),
          onRetry: () => ref.invalidate(settings),
          builder: (s) =>
              _RatesCard(key: ValueKey(home.id), home: home, settings: s),
        ),
        _HomeCard(home: home),
        Card(
          child: Column(
            children: [
              ListTile(
                leading: const Icon(Icons.add_home_outlined),
                title: const Text('Add another home'),
                onTap: () => context.go(Routes.setup),
              ),
              ListTile(
                leading: const Icon(Icons.logout),
                title: const Text('Sign out'),
                subtitle: Text(
                  ref.watch(authControllerProvider).value?.email ?? '',
                ),
                onTap: ref.read(authControllerProvider.notifier).logout,
              ),
            ],
          ),
        ),
      ],
    );
  }
}

class _RatesCard extends ConsumerStatefulWidget {
  const _RatesCard({required this.home, required this.settings, super.key});
  final Home home;
  final HomeSettings settings;

  @override
  ConsumerState<_RatesCard> createState() => _RatesCardState();
}

class _RatesCardState extends ConsumerState<_RatesCard> {
  final _form = GlobalKey<FormState>();
  late final HomeSettings _s = widget.settings;
  late final _offPeak = _controller(_s.offPeakRate);
  late final _peak = _controller(_s.peakRate);
  late final _export = _controller(_s.exportRate);
  late final _outage = _controller(_s.outageCost);
  late final _wear = _controller(_s.batteryWear);
  late int _start = _s.peakStart;
  late int _end = _s.peakEnd;
  bool _busy = false;
  String? _error;

  static TextEditingController _controller(double v) =>
      TextEditingController(text: Fmt.plain(v));

  @override
  void dispose() {
    for (final c in [_offPeak, _peak, _export, _outage, _wear]) {
      c.dispose();
    }
    super.dispose();
  }

  Future<void> _save() async {
    if (_busy || !_form.currentState!.validate()) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    double n(TextEditingController c) => double.parse(c.text.trim());
    try {
      await ref.read(settingsProvider(widget.home.id).notifier).save({
        'import_offpeak_rate': n(_offPeak),
        'import_peak_rate': n(_peak),
        'export_rate': n(_export),
        'peak_start_hour': _start,
        'peak_end_hour': _end,
        'outage_cost_rate': n(_outage),
        'battery_wear_rate': n(_wear),
      });
      if (mounted) showMessage(context, 'Rates saved');
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Widget _rate(
    TextEditingController c,
    String label, {
    String? helper,
    double max = 1000,
  }) => TextFormField(
    controller: c,
    decoration: InputDecoration(
      labelText: label,
      helperText: helper,
      prefixText: 'Rs ',
      suffixText: 'per unit',
    ),
    keyboardType: const TextInputType.numberWithOptions(decimal: true),
    validator: numberIn(0, max, '45', minInclusive: true),
  );

  Widget _hour(
    String label,
    int value,
    int first,
    int last,
    void Function(int) set,
  ) => Expanded(
    child: DropdownButtonFormField<int>(
      initialValue: value,
      isExpanded: true,
      decoration: InputDecoration(labelText: label),
      items: [
        for (var h = first; h <= last; h++)
          DropdownMenuItem(value: h, child: Text(hourOfDay(h))),
      ],
      onChanged: (h) => set(h!),
    ),
  );

  @override
  Widget build(BuildContext context) => SectionCard(
    title: 'Electricity rates',
    subtitle: widget.settings.saved
        ? 'Used for your savings and the battery plan. One unit is 1 kWh.'
        : 'These are example rates. Replace them with the ones on your '
              'electricity bill. One unit is 1 kWh.',
    child: Form(
      key: _form,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 16,
        children: [
          _rate(_offPeak, 'Off-peak rate'),
          _rate(_peak, 'Peak rate'),
          Row(
            spacing: 12,
            children: [
              _hour('Peak starts', _start, 0, 23, (h) => _start = h),
              _hour('Peak ends', _end, 0, 24, (h) => _end = h),
            ],
          ),
          Text(
            'No peak rate? Choose the same time for both.',
            style: Theme.of(context).textTheme.bodySmall,
          ),
          _rate(
            _export,
            'Rate for power you sell',
            helper: 'Enter 0 if you have no net metering.',
          ),
          if (widget.home.hasBattery)
            ExpansionTile(
              title: const Text('Fine-tune the battery plan'),
              tilePadding: EdgeInsets.zero,
              childrenPadding: const EdgeInsets.only(top: 8, bottom: 8),
              shape: const Border(),
              // Keep the fields in the form so they validate while collapsed.
              maintainState: true,
              children: [
                _rate(
                  _outage,
                  'Cost of a power cut',
                  max: 10000,
                  helper:
                      'What a unit is worth to you when the power is out, such '
                      'as generator fuel. Higher keeps more in reserve.',
                ),
                const SizedBox(height: 16),
                _rate(
                  _wear,
                  'Battery wear',
                  helper: 'What each unit through the battery costs in ageing.',
                ),
              ],
            ),
          if (_error != null) ErrorBanner(_error!),
          BusyButton(label: 'Save rates', busy: _busy, onPressed: _save),
        ],
      ),
    ),
  );
}

class _HomeCard extends ConsumerWidget {
  const _HomeCard({required this.home});
  final Home home;

  Future<void> _rotate(BuildContext context, WidgetRef ref) async {
    if (!await confirm(
      context,
      title: 'Get a new device key?',
      message:
          'The current key stops working immediately. Live data and autopilot '
          'pause until you put the new key on your Watt device.',
      action: 'Get new key',
      destructive: true,
    )) {
      return;
    }
    try {
      final created = await ref.read(homeServiceProvider).rotateKey(home.id);
      if (!context.mounted) return;
      await Navigator.of(context, rootNavigator: true).push(
        MaterialPageRoute<void>(
          builder: (context) => DeviceKeyView(
            created: created,
            isNewHome: false,
            onDone: () => Navigator.of(context).pop(),
          ),
        ),
      );
    } on ApiException catch (e) {
      if (context.mounted) showMessage(context, e.message);
    }
  }

  Future<void> _delete(BuildContext context, WidgetRef ref) async {
    if (!await confirm(
      context,
      title: 'Delete ${home.name}?',
      message:
          'This permanently deletes the home with all its readings, savings '
          'and settings. It cannot be undone.',
      action: 'Delete home',
      destructive: true,
    )) {
      return;
    }
    try {
      await ref.read(homesControllerProvider.notifier).delete(home.id);
    } on ApiException catch (e) {
      if (context.mounted) showMessage(context, e.message);
    }
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final error = Theme.of(context).colorScheme.error;
    final battery = home.hasBattery
        ? '${Fmt.number(home.batteryKwh)} kWh battery'
        : 'no battery';
    return Card(
      child: Column(
        children: [
          ListTile(
            leading: const Icon(Icons.edit_outlined),
            title: const Text('Edit home and system'),
            subtitle: Text('${Fmt.number(home.pvKwp)} kW panels, $battery'),
            onTap: () => context.go(Routes.editHome),
          ),
          ListTile(
            leading: const Icon(Icons.key_outlined),
            title: const Text('New device key'),
            subtitle: const Text('If the key was lost or shared'),
            onTap: () => _rotate(context, ref),
          ),
          ListTile(
            leading: Icon(Icons.delete_outline, color: error),
            title: Text('Delete home', style: TextStyle(color: error)),
            onTap: () => _delete(context, ref),
          ),
        ],
      ),
    );
  }
}

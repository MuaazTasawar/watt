import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/api_client.dart';
import '../../core/formatters.dart';
import '../../core/router.dart';
import '../../models/home.dart';
import '../../providers/providers.dart';
import '../../services/location_service.dart';
import '../../widgets/page_body.dart';

/// Parses "31.5204, 74.3587" (the format Google Maps copies).
({double lat, double lon})? parseCoordinates(String? text) {
  final m = RegExp(
    r'^\s*\(?\s*(-?\d{1,2}(?:\.\d+)?)\s*[,\s]\s*(-?\d{1,3}(?:\.\d+)?)\s*\)?\s*$',
  ).firstMatch(text ?? '');
  if (m == null) return null;
  final lat = double.parse(m[1]!), lon = double.parse(m[2]!);
  if (lat.abs() > 90 || lon.abs() > 180) return null;
  return (lat: lat, lon: lon);
}

/// Validates a number in (min, max], or [min, max] when [minInclusive].
FormFieldValidator<String> numberIn(
  double min,
  double max,
  String example, {
  bool minInclusive = false,
}) => (v) {
  final n = double.tryParse((v ?? '').trim());
  if (n == null || !n.isFinite) return 'Enter a number, for example $example';
  if (n < min || (n == min && !minInclusive)) {
    return minInclusive
        ? 'Must be at least ${min.round()}'
        : 'Must be more than ${min.round()}';
  }
  if (n > max) return 'Must be ${max.round()} or less';
  return null;
};

const _directions = {
  180: 'South',
  135: 'South-east',
  225: 'South-west',
  90: 'East',
  270: 'West',
  45: 'North-east',
  315: 'North-west',
  0: 'North',
};

/// Adds a home in three short steps, then shows its one-time device key.
/// With [editing], the same steps change an existing home instead.
class HomeSetupScreen extends ConsumerStatefulWidget {
  const HomeSetupScreen({this.editing, super.key});
  final Home? editing;

  @override
  ConsumerState<HomeSetupScreen> createState() => _HomeSetupScreenState();
}

class _HomeSetupScreenState extends ConsumerState<HomeSetupScreen> {
  static const _titles = ['Your home', 'Solar panels', 'Battery'];

  final _form = GlobalKey<FormState>();
  late final Home? _old = widget.editing;
  late final _name = TextEditingController(text: _old?.name ?? 'Home');
  late final _coords = TextEditingController(
    text: _old == null ? '' : '${_old.lat}, ${_old.lon}',
  );
  late final _timezone = TextEditingController(
    text: _old?.timezone ?? 'Asia/Karachi',
  );
  late final _pv = _number(_old?.pvKwp);
  late final _inverter = _number(_old?.inverterMaxKw);
  late final _tilt = _number(_old?.panelTiltDeg ?? 20);
  late final _battery = _number(_batteryOf(_old?.batteryKwh));
  late final _charge = _number(_batteryOf(_old?.batteryMaxChargeKw));
  late final _discharge = _number(_batteryOf(_old?.batteryMaxDischargeKw));
  late final _reserve = _number(_old?.batteryMinSoc ?? 20);

  static TextEditingController _number(double? v) =>
      TextEditingController(text: v == null ? '' : Fmt.plain(v));

  /// Battery fields start empty for a home without one.
  double? _batteryOf(double? v) => _old?.hasBattery ?? false ? v : null;

  int _step = 0;
  late int _azimuth = _old?.panelAzimuthDeg.round() ?? 180;
  late bool _hasBattery = _old?.hasBattery ?? true;
  bool _locating = false;
  bool _busy = false;
  String? _error;
  CreatedHome? _created;

  @override
  void dispose() {
    for (final c in [
      _name,
      _coords,
      _timezone,
      _pv,
      _inverter,
      _tilt,
      _battery,
      _charge,
      _discharge,
      _reserve,
    ]) {
      c.dispose();
    }
    super.dispose();
  }

  double _num(TextEditingController c) => double.parse(c.text.trim());

  void _back() => setState(() {
    _step--;
    _error = null;
  });

  void _next() {
    if (_busy || !_form.currentState!.validate()) return;
    if (_step < _titles.length - 1) {
      setState(() {
        _step++;
        _error = null;
      });
    } else {
      _submit();
    }
  }

  Future<void> _locate() async {
    setState(() {
      _locating = true;
      _error = null;
    });
    try {
      final p = await ref.read(locationServiceProvider).current();
      _coords.text = '${p.lat.toStringAsFixed(5)}, ${p.lon.toStringAsFixed(5)}';
    } on LocationException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) setState(() => _locating = false);
    }
  }

  Future<void> _submit() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    final at = parseCoordinates(_coords.text)!;
    final spec = HomeSpec(
      name: _name.text.trim(),
      lat: at.lat,
      lon: at.lon,
      timezone: _timezone.text.trim(),
      pvKwp: _num(_pv),
      inverterMaxKw: _num(_inverter),
      panelTiltDeg: _num(_tilt),
      panelAzimuthDeg: _azimuth.toDouble(),
      batteryKwh: _hasBattery ? _num(_battery) : 0,
      batteryMaxChargeKw: _hasBattery ? _num(_charge) : 0,
      batteryMaxDischargeKw: _hasBattery ? _num(_discharge) : 0,
      batteryMinSoc: _hasBattery ? _num(_reserve) : _old?.batteryMinSoc,
      batteryRoundTripEff: _old?.batteryRoundTripEff,
      registerMap: _old?.registerMap,
    );
    final homes = ref.read(homesControllerProvider.notifier);
    try {
      if (_old != null) {
        await homes.edit(_old.id, spec);
        if (mounted) context.go(Routes.settings);
      } else {
        final created = await homes.create(spec);
        if (mounted) setState(() => _created = created);
      }
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final created = _created;
    if (created != null) {
      return DeviceKeyView(
        created: created,
        onDone: () => context.go(Routes.dashboard),
      );
    }

    final hasHomes =
        ref.watch(homesControllerProvider).value?.isNotEmpty ?? false;
    final text = Theme.of(context).textTheme;

    return PopScope(
      canPop: _step == 0,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !_busy) _back();
      },
      child: Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          leading: _step > 0
              ? BackButton(onPressed: _busy ? null : _back)
              : hasHomes
              ? CloseButton(onPressed: () => context.go(Routes.settings))
              : null,
          title: Text('Step ${_step + 1} of ${_titles.length}'),
          actions: [
            if (!hasHomes)
              TextButton(
                onPressed: _busy
                    ? null
                    : ref.read(authControllerProvider.notifier).logout,
                child: const Text('Sign out'),
              ),
          ],
        ),
        body: PageBody(
          children: [
            Text(_titles[_step], style: text.headlineMedium),
            const SizedBox(height: 24),
            Form(
              key: _form,
              child: Column(
                // Fresh field state per step, so errors don't carry over.
                key: ValueKey(_step),
                crossAxisAlignment: CrossAxisAlignment.stretch,
                spacing: 16,
                children: switch (_step) {
                  0 => _homeFields(),
                  1 => _solarFields(),
                  _ => _batteryFields(),
                },
              ),
            ),
            if (_error != null) ...[
              const SizedBox(height: 16),
              ErrorBanner(_error!),
            ],
            const SizedBox(height: 24),
            BusyButton(
              label: _step < _titles.length - 1
                  ? 'Continue'
                  : _old == null
                  ? 'Add home'
                  : 'Save changes',
              busy: _busy,
              onPressed: _next,
            ),
          ],
        ),
      ),
    );
  }

  List<Widget> _homeFields() => [
    TextFormField(
      controller: _name,
      decoration: const InputDecoration(labelText: 'Name'),
      maxLength: 40,
      validator: (v) => v!.trim().isEmpty ? 'Give this home a name' : null,
    ),
    TextFormField(
      controller: _coords,
      decoration: const InputDecoration(
        labelText: 'Location',
        hintText: '31.5204, 74.3587',
        helperText:
            'Used for sunshine and outage forecasts. In Google Maps, press '
            'and hold on your home to copy its coordinates.',
      ),
      validator: (v) => parseCoordinates(v) == null
          ? 'Enter latitude and longitude, like 31.5204, 74.3587'
          : null,
    ),
    OutlinedButton.icon(
      onPressed: _locating ? null : _locate,
      icon: const Icon(Icons.my_location),
      label: Text(_locating ? 'Finding you...' : 'Use my current location'),
    ),
    TextFormField(
      controller: _timezone,
      decoration: const InputDecoration(
        labelText: 'Time zone',
        helperText: 'Change this only if the home is outside Pakistan.',
      ),
      autocorrect: false,
      validator: (v) => v!.trim().isEmpty ? 'Enter a time zone' : null,
    ),
  ];

  List<Widget> _solarFields() => [
    _numberField(
      _pv,
      'Panel capacity',
      'kW',
      numberIn(0, 1000, '5'),
      helper: 'Add up all your panels. Ten 550 W panels are 5.5 kW.',
    ),
    _numberField(
      _inverter,
      'Inverter size',
      'kW',
      numberIn(0, 1000, '6'),
      helper: 'Printed on the inverter label.',
    ),
    DropdownButtonFormField<int>(
      initialValue: _azimuth,
      decoration: const InputDecoration(labelText: 'Panels face'),
      items: [
        for (final d in _directions.entries)
          DropdownMenuItem(value: d.key, child: Text(d.value)),
        if (!_directions.containsKey(_azimuth))
          DropdownMenuItem(value: _azimuth, child: Text('$_azimuth° compass')),
      ],
      onChanged: (v) => _azimuth = v!,
    ),
    _numberField(
      _tilt,
      'Panel tilt',
      '°',
      numberIn(0, 90, '20', minInclusive: true),
      helper: '0° is flat. Most rooftop frames are 15° to 30°.',
    ),
  ];

  List<Widget> _batteryFields() => [
    SwitchListTile(
      contentPadding: EdgeInsets.zero,
      title: const Text('This home has a battery'),
      value: _hasBattery,
      onChanged: _busy ? null : (v) => setState(() => _hasBattery = v),
    ),
    if (_hasBattery) ...[
      _numberField(
        _battery,
        'Battery capacity',
        'kWh',
        numberIn(0, 1000, '10'),
        helper: 'A 48 V 200 Ah battery is about 9.6 kWh.',
      ),
      _numberField(
        _charge,
        'Maximum charging power',
        'kW',
        numberIn(0, 1000, '5'),
        helper: 'From the battery or inverter datasheet.',
      ),
      _numberField(
        _discharge,
        'Maximum discharging power',
        'kW',
        numberIn(0, 1000, '5'),
      ),
      _numberField(
        _reserve,
        'Reserve for power cuts',
        '%',
        numberIn(10, 90, '20', minInclusive: true),
        helper: 'While the grid is on, the battery stops at this level.',
      ),
    ] else
      const Text(
        'Watt will still track your solar and savings. Battery scheduling '
        'needs a battery.',
      ),
  ];

  Widget _numberField(
    TextEditingController controller,
    String label,
    String unit,
    FormFieldValidator<String> validator, {
    String? helper,
  }) => TextFormField(
    controller: controller,
    decoration: InputDecoration(
      labelText: label,
      suffixText: unit,
      helperText: helper,
    ),
    keyboardType: const TextInputType.numberWithOptions(decimal: true),
    validator: validator,
  );
}

/// Shows the device key. The server never returns it again, so leaving needs
/// the user to say they have saved it.
class DeviceKeyView extends StatefulWidget {
  const DeviceKeyView({
    required this.created,
    required this.onDone,
    this.isNewHome = true,
    super.key,
  });

  final CreatedHome created;
  final VoidCallback onDone;

  /// False when replacing the key of an existing home.
  final bool isNewHome;

  @override
  State<DeviceKeyView> createState() => _DeviceKeyViewState();
}

class _DeviceKeyViewState extends State<DeviceKeyView> {
  bool _saved = false;

  String get _config =>
      'WATT_EDGE_HOME_ID=${widget.created.home.id}\n'
      'WATT_EDGE_DEVICE_SECRET=${widget.created.deviceSecret}';

  Future<void> _copy() async {
    await Clipboard.setData(ClipboardData(text: _config));
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(content: Text('Copied. Paste it somewhere safe.')),
    );
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return PopScope(
      canPop: false,
      child: Scaffold(
        appBar: AppBar(automaticallyImplyLeading: false),
        body: PageBody(
          children: [
            Text('Connect your inverter', style: text.headlineMedium),
            const SizedBox(height: 12),
            Text(
              '${widget.isNewHome ? '${widget.created.home.name} is added.' : 'The old key no longer works.'} '
              'Put these two lines in '
              "the .env file of the Watt device next to your inverter. The "
              "secret is shown only once, so save it now.",
              style: text.bodyLarge,
            ),
            const SizedBox(height: 20),
            Card(
              child: Padding(
                padding: const EdgeInsets.all(16),
                child: SelectableText(
                  _config,
                  style: const TextStyle(fontFamily: 'monospace', height: 1.5),
                ),
              ),
            ),
            const SizedBox(height: 12),
            OutlinedButton.icon(
              onPressed: _copy,
              icon: const Icon(Icons.copy),
              label: const Text('Copy both lines'),
            ),
            const SizedBox(height: 12),
            CheckboxListTile(
              contentPadding: EdgeInsets.zero,
              controlAffinity: ListTileControlAffinity.leading,
              title: const Text('I have saved the secret'),
              value: _saved,
              onChanged: (v) => setState(() => _saved = v!),
            ),
            const SizedBox(height: 12),
            FilledButton(
              onPressed: _saved ? widget.onDone : null,
              child: Text(widget.isNewHome ? 'Go to my home' : 'Done'),
            ),
          ],
        ),
      ),
    );
  }
}

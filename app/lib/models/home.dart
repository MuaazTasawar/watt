double _d(Object? v) => (v as num).toDouble();

/// A home and its solar + battery system.
class Home {
  const Home({
    required this.id,
    required this.name,
    required this.lat,
    required this.lon,
    required this.timezone,
    required this.pvKwp,
    required this.panelTiltDeg,
    required this.panelAzimuthDeg,
    required this.batteryKwh,
    required this.batteryMaxChargeKw,
    required this.batteryMaxDischargeKw,
    required this.batteryMinSoc,
    required this.inverterMaxKw,
    this.batteryRoundTripEff = 0.9,
    this.registerMap = 'generic_hybrid',
  });

  final String id;
  final String name;
  final double lat;
  final double lon;
  final String timezone;
  final double pvKwp;
  final double panelTiltDeg;
  final double panelAzimuthDeg;
  final double batteryKwh;
  final double batteryMaxChargeKw;
  final double batteryMaxDischargeKw;
  final double batteryMinSoc;
  final double inverterMaxKw;
  final double batteryRoundTripEff;
  final String registerMap;

  bool get hasBattery => batteryKwh > 0;

  factory Home.fromJson(Map<String, dynamic> json) => Home(
    id: json['id'] as String,
    name: json['name'] as String,
    lat: _d(json['lat']),
    lon: _d(json['lon']),
    timezone: json['timezone'] as String,
    pvKwp: _d(json['pv_kwp']),
    panelTiltDeg: _d(json['panel_tilt_deg']),
    panelAzimuthDeg: _d(json['panel_azimuth_deg']),
    batteryKwh: _d(json['battery_kwh']),
    batteryMaxChargeKw: _d(json['battery_max_charge_kw']),
    batteryMaxDischargeKw: _d(json['battery_max_discharge_kw']),
    batteryMinSoc: _d(json['battery_min_soc']),
    inverterMaxKw: _d(json['inverter_max_kw']),
    batteryRoundTripEff: _d(json['battery_round_trip_eff']),
    registerMap: json['register_map'] as String,
  );
}

/// What the user enters when adding or editing a home.
class HomeSpec {
  const HomeSpec({
    required this.name,
    required this.lat,
    required this.lon,
    required this.timezone,
    required this.pvKwp,
    required this.inverterMaxKw,
    required this.panelTiltDeg,
    required this.panelAzimuthDeg,
    this.batteryKwh = 0,
    this.batteryMaxChargeKw = 0,
    this.batteryMaxDischargeKw = 0,
    this.batteryMinSoc,
    this.batteryRoundTripEff,
    this.registerMap,
  });

  final String name;
  final double lat;
  final double lon;
  final String timezone;
  final double pvKwp;
  final double inverterMaxKw;
  final double panelTiltDeg;
  final double panelAzimuthDeg;
  final double batteryKwh;
  final double batteryMaxChargeKw;
  final double batteryMaxDischargeKw;

  /// Null means the server's default. An edit replaces the whole spec, so it
  /// must send these three or they would silently be reset.
  final double? batteryMinSoc;
  final double? batteryRoundTripEff;
  final String? registerMap;

  Map<String, dynamic> toJson() => {
    'name': name,
    'lat': lat,
    'lon': lon,
    'timezone': timezone,
    'pv_kwp': pvKwp,
    'inverter_max_kw': inverterMaxKw,
    'panel_tilt_deg': panelTiltDeg,
    'panel_azimuth_deg': panelAzimuthDeg,
    'battery_kwh': batteryKwh,
    'battery_max_charge_kw': batteryMaxChargeKw,
    'battery_max_discharge_kw': batteryMaxDischargeKw,
    'battery_min_soc': ?batteryMinSoc,
    'battery_round_trip_eff': ?batteryRoundTripEff,
    'register_map': ?registerMap,
  };
}

/// A newly created home plus its device key, which the server shows only once.
class CreatedHome {
  const CreatedHome({required this.home, required this.deviceSecret});
  final Home home;
  final String deviceSecret;
}

/// Whether the home's edge device is talking to the cloud.
class DeviceStatus {
  const DeviceStatus({
    required this.online,
    required this.agentVersion,
    this.lastSeenAt,
  });

  final bool online;
  final String agentVersion;
  final DateTime? lastSeenAt;

  factory DeviceStatus.fromJson(Map<String, dynamic> json) => DeviceStatus(
    online: json['online'] as bool,
    agentVersion: json['agent_version'] as String,
    lastSeenAt: json['last_seen_at'] == null
        ? null
        : DateTime.parse(json['last_seen_at'] as String),
  );
}

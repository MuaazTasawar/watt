import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:watt/core/formatters.dart';
import 'package:watt/core/router.dart';
import 'package:watt/features/auth/register_screen.dart';
import 'package:watt/features/onboarding/home_setup_screen.dart';
import 'package:watt/models/home.dart';
import 'package:watt/models/user.dart';

const _user = User(id: 'u', email: 'a@b.co', name: 'A');
const _home = Home(
  id: 'h',
  name: 'Home',
  lat: 31.5,
  lon: 74.3,
  timezone: 'Asia/Karachi',
  pvKwp: 5,
  panelTiltDeg: 20,
  panelAzimuthDeg: 180,
  batteryKwh: 10,
  batteryMaxChargeKw: 5,
  batteryMaxDischargeKw: 5,
  batteryMinSoc: 20,
  inverterMaxKw: 6,
);

void main() {
  group('redirectFor', () {
    const signedOut = AsyncData<User?>(null);
    const signedIn = AsyncData<User?>(_user);
    const noHomes = AsyncData<List<Home>>([]);
    const oneHome = AsyncData<List<Home>>([_home]);
    const loading = AsyncLoading<List<Home>>();
    const error = AsyncError<User?>('offline', StackTrace.empty);

    final cases =
        <(String, AsyncValue<User?>, AsyncValue<List<Home>>, String, String?)>[
          ('restoring', const AsyncLoading(), noHomes, '/', '/splash'),
          ('restore failed: stay for retry', error, noHomes, '/splash', null),
          ('signed out', signedOut, noHomes, '/', '/login'),
          ('signed out may register', signedOut, noHomes, '/register', null),
          ('homes loading', signedIn, loading, '/login', '/splash'),
          ('first home needed', signedIn, noHomes, '/login', '/setup'),
          ('ready', signedIn, oneHome, '/login', '/'),
          ('ready after splash', signedIn, oneHome, '/splash', '/'),
          ('device key stays visible', signedIn, oneHome, '/setup', null),
          ('settled', signedIn, oneHome, '/', null),
        ];
    for (final (name, auth, homes, from, want) in cases) {
      test(name, () {
        expect(redirectFor(auth: auth, homes: homes, location: from), want);
      });
    }
  });

  test('parseCoordinates accepts what map apps copy', () {
    expect(parseCoordinates('31.5204, 74.3587'), (lat: 31.5204, lon: 74.3587));
    expect(parseCoordinates('(31.5, 74.3)'), (lat: 31.5, lon: 74.3));
    expect(parseCoordinates('-33.9 151.2'), (lat: -33.9, lon: 151.2));
    for (final bad in ['', 'Lahore', '31.5', '95, 74', '31.5, 190', null]) {
      expect(parseCoordinates(bad), isNull, reason: '$bad');
    }
  });

  test('numberIn enforces its range', () {
    final size = numberIn(0, 1000, '5');
    expect(size('5.5'), isNull);
    for (final bad in ['0', '-1', '1001', 'five', '', 'NaN']) {
      expect(size(bad), isNotNull, reason: bad);
    }
    expect(numberIn(0, 90, '20', minInclusive: true)('0'), isNull);
  });

  test('account rules match the server', () {
    expect(validateNewPassword('123456789'), isNotNull);
    expect(validateNewPassword('1234567890'), isNull);
    expect(validateEmail(' ali@example.com '), isNull);
    expect(validateEmail('ali@example'), isNotNull);
  });

  test('formatters', () {
    expect(Fmt.power(640), '640 W');
    expect(Fmt.power(-2350), '-2.4 kW');
    expect(Fmt.rupees(2767.3), 'Rs 2,767');
    expect(Fmt.rupees(-50), '-Rs 50');
    expect(Fmt.number(10.0), '10');
    final now = DateTime(2026, 1, 1, 12);
    expect(Fmt.ago(DateTime(2026, 1, 1, 11, 55), now: now), '5 min ago');
  });
}

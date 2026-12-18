import 'package:flutter/foundation.dart';

/// App configuration, overridable at build time:
///
///   flutter run --dart-define=WATT_API_URL=https://api.example.com
class AppConfig {
  const AppConfig._();

  static const _override = String.fromEnvironment('WATT_API_URL');

  /// Server origin, without a trailing slash.
  static String get apiOrigin {
    if (_override.isNotEmpty) {
      return _override.endsWith('/')
          ? _override.substring(0, _override.length - 1)
          : _override;
    }
    // The Android emulator reaches the host machine through 10.0.2.2.
    if (!kIsWeb && defaultTargetPlatform == TargetPlatform.android) {
      return 'http://10.0.2.2:8080';
    }
    return 'http://localhost:8080';
  }

  static String get apiBaseUrl => '$apiOrigin/api/v1';
}

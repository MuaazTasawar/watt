import 'package:geolocator/geolocator.dart';

class LocationException implements Exception {
  const LocationException(this.message);
  final String message;
  @override
  String toString() => message;
}

/// Reads the phone's position once, on request. Never runs in the background.
class LocationService {
  const LocationService();

  Future<({double lat, double lon})> current() async {
    try {
      if (!await Geolocator.isLocationServiceEnabled()) {
        throw const LocationException(
          'Location is turned off. Turn it on, or paste coordinates instead.',
        );
      }
      var permission = await Geolocator.checkPermission();
      if (permission == LocationPermission.denied) {
        permission = await Geolocator.requestPermission();
      }
      if (permission == LocationPermission.denied ||
          permission == LocationPermission.deniedForever) {
        throw const LocationException(
          'Watt has no location permission. Paste coordinates instead.',
        );
      }
      final p = await Geolocator.getCurrentPosition(
        locationSettings: const LocationSettings(
          accuracy: LocationAccuracy.medium,
          timeLimit: Duration(seconds: 20),
        ),
      );
      return (lat: p.latitude, lon: p.longitude);
    } on LocationException {
      rethrow;
    } catch (_) {
      throw const LocationException(
        "Couldn't get your location. Paste coordinates instead.",
      );
    }
  }
}

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'app.dart';

void main() {
  runApp(
    // Failed loads are shown with a Retry button instead of being retried
    // silently in the background (Riverpod's default).
    ProviderScope(retry: (_, _) => null, child: const WattApp()),
  );
}

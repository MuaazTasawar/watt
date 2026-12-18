import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../widgets/page_body.dart';
import 'watt_mark.dart';

/// Shown while the session and homes load, and when that fails.
class SplashScreen extends ConsumerWidget {
  const SplashScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final auth = ref.watch(authControllerProvider);
    final homes = ref.watch(homesControllerProvider);
    final loading = auth.isLoading || homes.isLoading;
    final error = auth.error ?? homes.error;

    return Scaffold(
      body: PageBody(
        centered: true,
        children: [
          const Center(child: WattMark(size: 64)),
          const SizedBox(height: 32),
          if (!loading && error != null) ...[
            ErrorBanner('$error'),
            const SizedBox(height: 16),
            FilledButton(
              onPressed: () => ref.invalidate(
                auth.hasError
                    ? authControllerProvider
                    : homesControllerProvider,
              ),
              child: const Text('Try again'),
            ),
            if (auth.value != null)
              TextButton(
                onPressed: ref.read(authControllerProvider.notifier).logout,
                child: const Text('Sign out'),
              ),
          ] else
            const Center(
              child: CircularProgressIndicator(semanticsLabel: 'Loading'),
            ),
        ],
      ),
    );
  }
}

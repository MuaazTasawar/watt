import 'package:flutter/material.dart';

/// One fixed colour per energy source, used everywhere that source appears
/// (flow diagram, charts, gauges) so colours carry meaning. The four sources
/// are checked for colour-blind separation and contrast on each theme's card
/// colour; [outage] is a status colour and always comes with an icon or text.
@immutable
class EnergyColors extends ThemeExtension<EnergyColors> {
  const EnergyColors({
    required this.solar,
    required this.battery,
    required this.grid,
    required this.load,
    required this.outage,
  });

  final Color solar;
  final Color battery;
  final Color grid;
  final Color load;
  final Color outage;

  static const light = EnergyColors(
    solar: Color(0xFFC98500),
    battery: Color(0xFF12805C),
    grid: Color(0xFF3B6FDB),
    load: Color(0xFF7A4FC9),
    outage: Color(0xFFC2362B),
  );

  static const dark = EnergyColors(
    solar: Color(0xFFC98500),
    battery: Color(0xFF199E70),
    grid: Color(0xFF3987E5),
    load: Color(0xFF9085E9),
    outage: Color(0xFFFF7A6E),
  );

  @override
  EnergyColors copyWith({
    Color? solar,
    Color? battery,
    Color? grid,
    Color? load,
    Color? outage,
  }) => EnergyColors(
    solar: solar ?? this.solar,
    battery: battery ?? this.battery,
    grid: grid ?? this.grid,
    load: load ?? this.load,
    outage: outage ?? this.outage,
  );

  @override
  EnergyColors lerp(EnergyColors? other, double t) {
    if (other == null) return this;
    return EnergyColors(
      solar: Color.lerp(solar, other.solar, t)!,
      battery: Color.lerp(battery, other.battery, t)!,
      grid: Color.lerp(grid, other.grid, t)!,
      load: Color.lerp(load, other.load, t)!,
      outage: Color.lerp(outage, other.outage, t)!,
    );
  }
}

extension EnergyColorsX on BuildContext {
  EnergyColors get energy => Theme.of(this).extension<EnergyColors>()!;
}

class AppTheme {
  const AppTheme._();

  static final light = _build(
    ColorScheme.fromSeed(
      seedColor: const Color(0xFF12805C),
      primary: const Color(0xFF0B5D45),
      surface: const Color(0xFFF2F6F4),
      surfaceContainerLow: Colors.white,
      error: const Color(0xFFB3261E),
    ),
    EnergyColors.light,
  );

  static final dark = _build(
    ColorScheme.fromSeed(
      seedColor: const Color(0xFF12805C),
      brightness: Brightness.dark,
      primary: const Color(0xFFFFC23D),
      onPrimary: const Color(0xFF2B1D00),
      surface: const Color(0xFF0D1412),
      surfaceContainerLow: const Color(0xFF15201C),
    ),
    EnergyColors.dark,
  );

  static ThemeData _build(ColorScheme scheme, EnergyColors energy) {
    final base = ThemeData(colorScheme: scheme, extensions: [energy]);
    const radius = BorderRadius.all(Radius.circular(12));
    return base.copyWith(
      scaffoldBackgroundColor: scheme.surface,
      textTheme: base.textTheme.copyWith(
        headlineMedium: base.textTheme.headlineMedium?.copyWith(
          fontWeight: FontWeight.w700,
          letterSpacing: -0.5,
        ),
        titleMedium: base.textTheme.titleMedium?.copyWith(
          fontWeight: FontWeight.w600,
        ),
      ),
      appBarTheme: AppBarTheme(
        backgroundColor: scheme.surface,
        surfaceTintColor: Colors.transparent,
        centerTitle: false,
      ),
      cardTheme: CardThemeData(
        color: scheme.surfaceContainerLow,
        elevation: 0,
        margin: EdgeInsets.zero,
        shape: RoundedRectangleBorder(
          borderRadius: const BorderRadius.all(Radius.circular(16)),
          side: BorderSide(color: scheme.outlineVariant.withValues(alpha: 0.6)),
        ),
      ),
      inputDecorationTheme: InputDecorationThemeData(
        filled: true,
        fillColor: scheme.surfaceContainerLow,
        border: const OutlineInputBorder(borderRadius: radius),
        enabledBorder: OutlineInputBorder(
          borderRadius: radius,
          borderSide: BorderSide(color: scheme.outlineVariant),
        ),
        helperMaxLines: 3,
        errorMaxLines: 3,
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(
          minimumSize: const Size(64, 52),
          shape: const RoundedRectangleBorder(borderRadius: radius),
          textStyle: const TextStyle(fontSize: 16, fontWeight: FontWeight.w600),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(
          minimumSize: const Size(64, 52),
          shape: const RoundedRectangleBorder(borderRadius: radius),
        ),
      ),
    );
  }
}

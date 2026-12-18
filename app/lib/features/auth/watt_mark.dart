import 'package:flutter/material.dart';

import '../../core/theme.dart';

/// The Watt mark: a sun setting into a battery level.
class WattMark extends StatelessWidget {
  const WattMark({this.size = 48, super.key});
  final double size;

  @override
  Widget build(BuildContext context) => Semantics(
    label: 'Watt',
    image: true,
    child: CustomPaint(
      size: Size.square(size),
      painter: _MarkPainter(context.energy),
    ),
  );
}

class _MarkPainter extends CustomPainter {
  const _MarkPainter(this.colors);
  final EnergyColors colors;

  @override
  void paint(Canvas canvas, Size s) {
    final u = s.width / 16;
    final horizon = 9 * u;

    canvas.save();
    canvas.clipRect(Rect.fromLTWH(0, 0, s.width, horizon));
    canvas.drawCircle(
      Offset(8 * u, horizon),
      5.5 * u,
      Paint()..color = colors.solar,
    );
    canvas.restore();

    // Battery charge: three bars, the last one partly empty.
    final bar = Paint()..color = colors.battery;
    final widths = [13.0, 10.0, 5.0];
    for (var i = 0; i < widths.length; i++) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          Rect.fromLTWH(
            (16 - widths[i]) / 2 * u,
            horizon + (1 + i * 2) * u,
            widths[i] * u,
            1.2 * u,
          ),
          Radius.circular(0.6 * u),
        ),
        bar,
      );
    }
  }

  @override
  bool shouldRepaint(_MarkPainter old) => old.colors != colors;
}

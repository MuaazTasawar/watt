import 'package:flutter/material.dart';

import '../../../core/formatters.dart';
import '../../../core/theme.dart';
import '../../../models/telemetry.dart';
import '../../../widgets/async_section.dart';

/// Where power is coming from and going to right now. Dots travel along each
/// line in the direction the power flows.
class EnergyFlowCard extends StatefulWidget {
  const EnergyFlowCard({
    required this.sample,
    required this.hasBattery,
    required this.live,
    super.key,
  });

  final Sample sample;
  final bool hasBattery;

  /// False for an old reading, which must not look like it is moving.
  final bool live;

  @override
  State<EnergyFlowCard> createState() => _EnergyFlowCardState();
}

class _EnergyFlowCardState extends State<EnergyFlowCard>
    with SingleTickerProviderStateMixin {
  late final _motion = AnimationController(
    vsync: this,
    duration: const Duration(seconds: 2),
  );

  void _sync() {
    if (widget.live && !MediaQuery.disableAnimationsOf(context)) {
      if (!_motion.isAnimating) _motion.repeat();
    } else {
      _motion.stop();
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _sync();
  }

  @override
  void didUpdateWidget(EnergyFlowCard old) {
    super.didUpdateWidget(old);
    _sync();
  }

  @override
  void dispose() {
    _motion.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.sample;
    final c = context.energy;
    bool on(double w) => w.abs() > Sample.idleW;

    // Positions on a -1..1 grid; every line meets at a hub level with the two
    // side nodes, which move down when there is no battery below them.
    final side = widget.hasBattery ? 0.0 : 1.0;
    final nodes = [
      _Node(
        const Alignment(0, -1),
        Icons.wb_sunny_outlined,
        'Solar',
        Fmt.power(s.pvW),
        c.solar,
        flow: on(s.pvW) ? 1 : 0,
      ),
      _Node(
        Alignment(-1, side),
        s.gridAvailable ? Icons.electrical_services : Icons.power_off,
        !s.gridAvailable
            ? 'Grid is out'
            : s.gridW < -Sample.idleW
            ? 'To the grid'
            : 'Grid',
        s.gridAvailable ? Fmt.power(s.gridW.abs()) : '-',
        s.gridAvailable ? c.grid : c.outage,
        flow: !on(s.gridW) ? 0 : (s.gridW > 0 ? 1 : -1),
      ),
      if (widget.hasBattery)
        _Node(
          const Alignment(0, 1),
          Icons.battery_charging_full,
          s.batteryW < -Sample.idleW ? 'Charging' : 'Battery',
          Fmt.power(s.batteryW.abs()),
          c.battery,
          flow: !on(s.batteryW) ? 0 : (s.batteryW > 0 ? 1 : -1),
        ),
      _Node(
        Alignment(1, side),
        Icons.home_outlined,
        'Home',
        Fmt.power(s.loadW),
        c.load,
        flow: on(s.loadW) ? -1 : 0,
      ),
    ];

    return SectionCard(
      child: SizedBox(
        height: widget.hasBattery ? 300 : 210,
        child: CustomPaint(
          painter: _FlowPainter(
            nodes,
            _motion,
            idle: Theme.of(context).colorScheme.outlineVariant,
            moving: widget.live,
          ),
          child: Stack(
            children: [
              for (final n in nodes)
                Align(alignment: n.at, child: _NodeView(n)),
            ],
          ),
        ),
      ),
    );
  }
}

class _Node {
  const _Node(
    this.at,
    this.icon,
    this.label,
    this.value,
    this.color, {
    required this.flow,
  });

  final Alignment at;
  final IconData icon;
  final String label;
  final String value;
  final Color color;

  /// 1 towards the middle, -1 away from it, 0 idle.
  final int flow;
}

const _nodeSize = Size(96, 92);
const _iconRadius = 24.0;

class _NodeView extends StatelessWidget {
  const _NodeView(this.node);
  final _Node node;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return MergeSemantics(
      child: SizedBox.fromSize(
        size: _nodeSize,
        child: Column(
          children: [
            Container(
              width: _iconRadius * 2,
              height: _iconRadius * 2,
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: theme.colorScheme.surfaceContainerLow,
                border: Border.all(color: node.color, width: 2),
              ),
              child: Icon(node.icon, color: node.color),
            ),
            const SizedBox(height: 2),
            Expanded(
              child: FittedBox(
                fit: BoxFit.scaleDown,
                child: Column(
                  children: [
                    Text(node.value, style: theme.textTheme.titleMedium),
                    Text(node.label, style: theme.textTheme.bodySmall),
                  ],
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _FlowPainter extends CustomPainter {
  _FlowPainter(
    this.nodes,
    this.motion, {
    required this.idle,
    required this.moving,
  }) : super(repaint: motion);

  final List<_Node> nodes;
  final Animation<double> motion;
  final Color idle;
  final bool moving;

  @override
  void paint(Canvas canvas, Size size) {
    Offset iconCentre(_Node n) =>
        n.at.inscribe(_nodeSize, Offset.zero & size).topCenter +
        const Offset(0, _iconRadius);

    // Level with the side icons, so those two lines run straight.
    final hub = Offset(size.width / 2, iconCentre(nodes[1]).dy);

    for (final n in nodes) {
      final centre = iconCentre(n);
      final toHub = (hub - centre) / (hub - centre).distance;
      // Lines that leave downwards start below the node's text.
      final start = toHub.dy > 0.5
          ? Offset(centre.dx, centre.dy - _iconRadius + _nodeSize.height)
          : centre + toHub * _iconRadius;
      final active = n.flow != 0;
      canvas.drawLine(
        start,
        hub,
        Paint()
          ..color = active ? n.color : idle
          ..strokeWidth = active ? 2 : 1.5
          ..strokeCap = StrokeCap.round,
      );
      if (!active || !moving) continue;
      for (var i = 0; i < 2; i++) {
        final t = (motion.value + i / 2) % 1;
        canvas.drawCircle(
          Offset.lerp(start, hub, n.flow > 0 ? t : 1 - t)!,
          4,
          Paint()..color = n.color,
        );
      }
    }
    canvas.drawCircle(hub, 5, Paint()..color = idle);
  }

  @override
  bool shouldRepaint(_FlowPainter old) => true;
}

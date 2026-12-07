import SwiftUI

/// PhysicsLoader is a comet running round a lemniscate (∞), drawn on a Canvas.
struct PhysicsLoader: View {
    private static let frameIntervalSeconds = 1.0 / 30.0
    private static let restingTimeSeconds = 0.21

    var size: CGFloat = 18
    var color: Color = Ink.fg
    var alwaysAnimates = false

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private var store: Store { Store.shared }

    var body: some View {
        let isAnimating = (alwaysAnimates || store.motion) && !reduceMotion
        Group {
            if isAnimating {
                TimelineView(.animation(minimumInterval: Self.frameIntervalSeconds)) { timeline in
                    LemniscateCanvas(timeSeconds: timeline.date.timeIntervalSinceReferenceDate, color: color)
                }
            } else {
                LemniscateCanvas(timeSeconds: Self.restingTimeSeconds, color: color)
            }
        }
        .frame(width: size, height: size)
    }
}

private struct LemniscateCanvas: View {
    private static let radiusRatio = 0.39
    private static let verticalStretch = 1.08
    private static let trackSegmentCount = 64
    private static let minimumStrokeWidth: CGFloat = 1.3
    private static let strokeWidthRatio: CGFloat = 0.078
    private static let trackOpacity = 0.16
    private static let cometSpeedRadiansPerSecond = 3.4
    private static let tailSpanRadians = 1.55
    private static let tailSegmentCount = 22

    let timeSeconds: Double
    let color: Color

    var body: some View {
        let verticalStretch = Self.verticalStretch
        Canvas { context, canvasSize in
            let side = min(canvasSize.width, canvasSize.height)
            let center = CGPoint(x: canvasSize.width / 2, y: canvasSize.height / 2)
            let radius = side * Self.radiusRatio
            let style = StrokeStyle(lineWidth: max(Self.minimumStrokeWidth, side * Self.strokeWidthRatio), lineCap: .round, lineJoin: .round)

            func point(at angle: Double) -> CGPoint {
                let sine = sin(angle), cosine = cos(angle)
                let denominator = 1.0 + sine * sine
                return CGPoint(
                    x: center.x + radius * CGFloat(cosine / denominator),
                    y: center.y + radius * CGFloat(sine * cosine / denominator * verticalStretch)
                )
            }

            func path(from startAngle: Double, spanning span: Double, segments: Int) -> Path {
                var path = Path()
                for segment in 0...segments {
                    let angle = startAngle + span * Double(segment) / Double(segments)
                    if segment == 0 { path.move(to: point(at: angle)) } else { path.addLine(to: point(at: angle)) }
                }
                return path
            }

            let track = path(from: 0, spanning: 2 * .pi, segments: Self.trackSegmentCount)
            context.stroke(track, with: .color(color.opacity(Self.trackOpacity)), style: style)
            let headAngle = timeSeconds * Self.cometSpeedRadiansPerSecond
            let comet = path(from: headAngle - Self.tailSpanRadians, spanning: Self.tailSpanRadians, segments: Self.tailSegmentCount)
            context.stroke(comet, with: .color(color), style: style)
        }
    }
}

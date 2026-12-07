import SwiftUI

struct SpendModelsList: View {
    let agent: UsageReport.Group
    var defaultLimit: Int = 3
    var expandable: Bool = false
    @State private var isExpanded = false

    private static let expandAnimationSeconds: Double = 0.2

    var body: some View {
        let models = agent.models ?? []
        let shouldFold = models.count > defaultLimit + 1
        let shownModels = (!shouldFold || (expandable && isExpanded)) ? models : Array(models.prefix(defaultLimit))
        VStack(spacing: 4) {
            ForEach(shownModels) { model in
                HStack(spacing: 10) {
                    Text(model.name).foregroundStyle(Ink.fgSecondary).lineLimit(1).truncationMode(.middle)
                    Spacer(minLength: 6)
                    Text(compact(model.in + model.out)).foregroundStyle(Ink.muted).frame(minWidth: 44, alignment: .trailing).rolls(model.in + model.out)
                    Text(costToTheCent(model.cost)).foregroundStyle(Ink.fgSecondary).frame(minWidth: 58, alignment: .trailing).rolls(costToTheCent(model.cost))
                }
                .help(callsText(model.calls))
            }
            if shouldFold {
                let hiddenCount = models.count - defaultLimit
                if expandable {
                    Button {
                        withAnimation(.easeInOut(duration: Self.expandAnimationSeconds)) { isExpanded.toggle() }
                    } label: {
                        HStack(spacing: 4) {
                            Text(isExpanded ? L("Show less") : L("More (+\(hiddenCount))"))
                            Image(systemName: isExpanded ? "chevron.up" : "chevron.down")
                                .font(.system(size: 9, weight: .medium))
                        }
                        .foregroundStyle(Ink.muted)
                        .padding(.top, 2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                } else {
                    Text(L("\(hiddenCount) more models")).foregroundStyle(Ink.faint).frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .font(.ui(0.846)).monospacedDigit()
    }
}

struct SpendBarChart: View {
    let agent: UsageReport.Group
    let report: UsageReport
    var height: CGFloat = 84
    @State private var hoveredIndex: Int?
    @State private var plotWidth: CGFloat = 0
    @State private var tipWidth: CGFloat = 160

    private static let minimumPlotHeight: CGFloat = 46
    private static let axisLabelHeight: CGFloat = 18
    private static let plotTopPadding: CGFloat = 8
    private static let plotBottomPadding: CGFloat = 3
    private static let pointInsetX: CGFloat = 5
    private static let dotSpacing: CGFloat = 3.8
    private static let dotRadius: CGFloat = 0.85
    private static let haloRadius: CGFloat = 6.5
    private static let pointRadius: CGFloat = 2.8
    private static let tipOffsetY: CGFloat = -44
    private static let hourlyAxisStride = 6
    private static let maxDailyLabelsShownInFull = 7

    private var currency: String? { Currency.sorted(agent.cost ?? [:]).first?.key }
    private struct Bar: Identifiable { let date: Date; let value: Double; let figures: Figures; var id: Date { date } }

    var body: some View {
        let isHourly = report.bucket == "hour"
        let dates = report.series.map { parseTime($0.time) }
        let series = agent.series ?? []
        let bars = series.enumerated().compactMap { index, figures -> Bar? in
            guard index < dates.count, let date = dates[index] else { return nil }
            return Bar(date: date, value: value(figures), figures: figures)
        }
        return dottedLineChart(bars: bars, isHourly: isHourly)
    }

    private static func pointX(index: Int, count: Int, width: CGFloat) -> CGFloat {
        count == 1 ? width * 0.5 : (width - pointInsetX * 2) * CGFloat(index) / CGFloat(max(1, count - 1)) + pointInsetX
    }

    private func dottedLineChart(bars: [Bar], isHourly: Bool) -> some View {
        let count = bars.count
        let maxValue = max(bars.map(\.value).max() ?? 0, 0.0001)
        let activeIndex: Int? = hoveredIndex ?? bars.lastIndex(where: { $0.value > 0 }) ?? (count > 0 ? count - 1 : nil)
        let axisIndices = Self.axisIndices(count: count, isHourly: isHourly)
        let plotHeight = max(Self.minimumPlotHeight, height - Self.axisLabelHeight)

        return VStack(alignment: .leading, spacing: 5) {
            Canvas { context, size in
                let width = size.width
                let height = size.height
                let topPadding = Self.plotTopPadding
                let usableHeight = max(1, height - topPadding - Self.plotBottomPadding)
                let baseY = height - Self.plotBottomPadding

                for fraction in [0.0, 0.5, 1.0] {
                    let gridY = topPadding + usableHeight * CGFloat(fraction)
                    var grid = Path()
                    grid.move(to: CGPoint(x: 0, y: gridY))
                    grid.addLine(to: CGPoint(x: width, y: gridY))
                    context.stroke(grid, with: .color(Ink.line.opacity(0.65)), style: StrokeStyle(lineWidth: 0.75, dash: [2, 3]))
                }

                guard count > 0 else { return }

                let points: [CGPoint] = bars.enumerated().map { index, bar in
                    let x = Self.pointX(index: index, count: count, width: width)
                    let normalized = CGFloat(bar.value / maxValue)
                    return CGPoint(x: x, y: baseY - normalized * usableHeight)
                }

                let linePath = Self.monotonePath(points)
                var areaPath = linePath
                if let last = points.last, let first = points.first {
                    areaPath.addLine(to: CGPoint(x: last.x, y: baseY))
                    areaPath.addLine(to: CGPoint(x: first.x, y: baseY))
                    areaPath.closeSubpath()
                }

                context.drawLayer { layer in
                    layer.clip(to: areaPath)
                    let spacing = Self.dotSpacing
                    let radius = Self.dotRadius
                    var y = topPadding
                    var row = 0
                    while y <= baseY {
                        let depth = max(0, min(1, (y - topPadding) / max(1, usableHeight)))
                        let alpha = 0.34 * (1.0 - 0.72 * depth)
                        let xOffset: CGFloat = (row % 2 == 0) ? 0 : spacing * 0.5
                        var x = xOffset
                        var rowDots = Path()
                        while x <= width {
                            rowDots.addEllipse(in: CGRect(x: x - radius, y: y - radius, width: radius * 2, height: radius * 2))
                            x += spacing
                        }
                        layer.fill(rowDots, with: .color(Ink.data.opacity(alpha)))
                        y += spacing
                        row += 1
                    }
                }

                context.stroke(
                    linePath,
                    with: .color(Ink.data.opacity(0.88)),
                    style: StrokeStyle(lineWidth: 1.75, lineCap: .round, lineJoin: .round)
                )

                if let index = activeIndex, index < points.count {
                    let point = points[index]
                    if hoveredIndex != nil {
                        var guide = Path()
                        guide.move(to: CGPoint(x: point.x, y: topPadding))
                        guide.addLine(to: CGPoint(x: point.x, y: baseY))
                        context.stroke(guide, with: .color(Ink.fg.opacity(0.18)), style: StrokeStyle(lineWidth: 1))
                    }
                    let halo = Self.haloRadius
                    context.fill(
                        Path(ellipseIn: CGRect(x: point.x - halo, y: point.y - halo, width: halo * 2, height: halo * 2)),
                        with: .color(Ink.data.opacity(0.16))
                    )
                    let radius = Self.pointRadius
                    context.fill(
                        Path(ellipseIn: CGRect(x: point.x - radius, y: point.y - radius, width: radius * 2, height: radius * 2)),
                        with: .color(Ink.data)
                    )
                }
            }
            .frame(height: plotHeight)
            .onGeometryChange(for: CGFloat.self, of: \.size.width) { plotWidth = $0 }
            .contentShape(.rect)
            .onContinuousHover { phase in
                switch phase {
                case .active(let location):
                    guard count > 0, plotWidth > 0 else { return }
                    let fraction = max(0, min(1, (location.x - Self.pointInsetX) / max(1, plotWidth - Self.pointInsetX * 2)))
                    hoveredIndex = min(count - 1, max(0, Int((fraction * CGFloat(max(1, count - 1))).rounded())))
                case .ended:
                    hoveredIndex = nil
                }
            }
            .overlay(alignment: .topLeading) {
                if let index = hoveredIndex, index < bars.count, bars[index].figures.calls > 0 {
                    let bar = bars[index]
                    let pointX = Self.pointX(index: index, count: count, width: plotWidth)
                    let tipX = min(max(0, pointX - tipWidth / 2), max(0, plotWidth - tipWidth))
                    Tip(title: spanLabel(bar.date, hourly: isHourly), calls: Double(bar.figures.calls), out: bar.figures.out, in: bar.figures.in, cost: bar.figures.cost)
                        .onGeometryChange(for: CGFloat.self, of: \.size.width) { tipWidth = $0 }
                        .offset(x: tipX, y: Self.tipOffsetY)
                        .allowsHitTesting(false)
                }
            }

            if !axisIndices.isEmpty {
                ZStack(alignment: .topLeading) {
                    ForEach(axisIndices.filter { $0 < bars.count }, id: \.self) { barIndex in
                        let pointX = Self.pointX(index: barIndex, count: count, width: plotWidth)
                        let axisWidth = plotWidth
                        Text(Self.xLabel(bars[barIndex].date, isHourly: isHourly))
                            .font(.ui(0.73))
                            .foregroundStyle(Ink.muted)
                            .monospacedDigit()
                            .lineLimit(1)
                            .fixedSize()
                            .alignmentGuide(.leading) { label in
                                -min(max(0, pointX - label.width / 2), max(0, axisWidth - label.width))
                            }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.top, 4)
        .frame(height: height)
    }

    private static func monotonePath(_ points: [CGPoint]) -> Path {
        var path = Path()
        guard let first = points.first else { return path }
        path.move(to: first)
        guard points.count > 1 else { return path }
        if points.count == 2 {
            path.addLine(to: points[1])
            return path
        }
        for index in 0..<(points.count - 1) {
            let previous = index > 0 ? points[index - 1] : points[index]
            let start = points[index]
            let end = points[index + 1]
            let next = index + 2 < points.count ? points[index + 2] : points[index + 1]
            let control1 = CGPoint(x: start.x + (end.x - previous.x) / 6, y: start.y + (end.y - previous.y) / 6)
            let control2 = CGPoint(x: end.x - (next.x - start.x) / 6, y: end.y - (next.y - start.y) / 6)
            let minY = min(start.y, end.y), maxY = max(start.y, end.y)
            let clampedControl1 = CGPoint(x: control1.x, y: min(maxY, max(minY, control1.y)))
            let clampedControl2 = CGPoint(x: control2.x, y: min(maxY, max(minY, control2.y)))
            path.addCurve(to: end, control1: clampedControl1, control2: clampedControl2)
        }
        return path
    }

    static func axisIndices(count: Int, isHourly: Bool) -> [Int] {
        guard count > 0 else { return [] }
        if isHourly {
            return Array(stride(from: 0, to: count, by: hourlyAxisStride))
        }
        if count <= maxDailyLabelsShownInFull {
            return Array(0..<count)
        }
        let step = max(1, (count - 1) / 4)
        var indices = Array(stride(from: 0, to: count - 1, by: step))
        if let last = indices.last, count - 1 - last < step { indices.removeLast() }
        indices.append(count - 1)
        return indices
    }

    private static func xLabel(_ date: Date, isHourly: Bool) -> String {
        if isHourly {
            return twentyFourHourClock(date)
        }
        return date.formatted(.dateTime.month(.abbreviated).day().locale(L10n.locale))
    }

    private func value(_ figures: Figures) -> Double {
        currency.map { figures.cost?[$0] ?? 0 } ?? Double(figures.in + figures.out)
    }
}

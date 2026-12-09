import AppKit

// The mark is two threads y = 12 ± amplitude·sin(π(x-9)/6) on a 24-unit square. Each is cut where it passes under the
// other: that makes the braid readable in one colour.
enum Mark {
    static let startX = 4.0, endX = 20.0, amplitude = 4.8, strokeWidth = 1.8, crossingGap = 1.0
    static let crossings = [9.0, 15.0]

    private static let squareSide = 24.0
    private static let pixelsPerPoint = 2
    private static let samplesPerPixelSide = 4
    private static let segmentsPerStroke = 200
    private static let cache = ImageCache()

    private final class ImageCache: @unchecked Sendable {
        private let lock = NSLock()
        private var staticByPoints: [Int: NSImage] = [:]
        private var frameByPoints: [Int: (seconds: Double, dim: Double, image: NSImage)] = [:]

        func staticImage(key: Int, render: () -> NSImage) -> NSImage {
            lock.lock()
            if let cached = staticByPoints[key] {
                lock.unlock()
                return cached
            }
            lock.unlock()
            let rendered = render()
            lock.lock()
            staticByPoints[key] = rendered
            lock.unlock()
            return rendered
        }

        func frameImage(key: Int, seconds: Double, dim: Double, render: () -> NSImage) -> NSImage {
            lock.lock()
            if let cached = frameByPoints[key], cached.seconds == seconds, cached.dim == dim {
                lock.unlock()
                return cached.image
            }
            lock.unlock()
            let rendered = render()
            lock.lock()
            frameByPoints[key] = (seconds, dim, rendered)
            lock.unlock()
            return rendered
        }
    }

    private static func pointsKey(_ points: CGFloat) -> Int {
        Int((points * 10).rounded())
    }

    static func image(points: CGFloat, glow: (seconds: Double, dim: Double)?) -> NSImage {
        guard let glow else { return image(points: points) }
        return cache.frameImage(key: pointsKey(points), seconds: glow.seconds, dim: glow.dim) {
            renderImage(points: points, lit: lit(seconds: glow.seconds, dim: glow.dim))
        }
    }

    static func image(points: CGFloat, lit opacityOfThreadAt: ((_ thread: Int, _ x: Double) -> Double)? = nil) -> NSImage {
        if let opacityOfThreadAt {
            return renderImage(points: points, lit: opacityOfThreadAt)
        }
        return cache.staticImage(key: pointsKey(points)) {
            renderImage(points: points, lit: nil)
        }
    }

    private static func renderImage(points: CGFloat, lit opacityOfThreadAt: ((_ thread: Int, _ x: Double) -> Double)?) -> NSImage {
        let pixelSide = Int(points * CGFloat(pixelsPerPoint)), sampleSide = pixelSide * samplesPerPixelSide
        let samplesPerUnit = Double(sampleSide) / squareSide, halfWidth = strokeWidth / 2
        var coverage = [Double](repeating: 0, count: sampleSide * sampleSide)
        func stampSegment(_ ax: Double, _ ay: Double, _ bx: Double, _ by: Double, opacity: Double) {
            let firstColumn = Int((min(ax, bx) - halfWidth) * samplesPerUnit), endColumn = Int((max(ax, bx) + halfWidth) * samplesPerUnit) + 1
            let firstRow = Int((min(ay, by) - halfWidth) * samplesPerUnit), endRow = Int((max(ay, by) + halfWidth) * samplesPerUnit) + 1
            let dx = bx - ax, dy = by - ay, lengthSquared = dx * dx + dy * dy
            for sampleRow in max(firstRow, 0)..<min(endRow, sampleSide) {
                for sampleColumn in max(firstColumn, 0)..<min(endColumn, sampleSide) {
                    let x = (Double(sampleColumn) + 0.5) / samplesPerUnit, y = (Double(sampleRow) + 0.5) / samplesPerUnit
                    let nearest = lengthSquared > 0 ? max(0, min(1, ((x - ax) * dx + (y - ay) * dy) / lengthSquared)) : 0
                    if hypot(ax + nearest * dx - x, ay + nearest * dy - y) <= halfWidth {
                        let sample = sampleRow * sampleSide + sampleColumn
                        coverage[sample] = max(coverage[sample], opacity)
                    }
                }
            }
        }
        for (thread, sign) in [1.0, -1.0].enumerated() {
            let threadY = { (x: Double) in 12 + sign * amplitude * sin(.pi * (x - crossings[0]) / 6) }
            let crossingUnder = crossings[1 - thread], halfCut = halfWidth + crossingGap
            for (strokeStart, strokeEnd) in [(startX, crossingUnder - halfCut), (crossingUnder + halfCut, endX)] {
                for segment in 0..<segmentsPerStroke {
                    let x0 = strokeStart + (strokeEnd - strokeStart) * Double(segment) / Double(segmentsPerStroke)
                    let x1 = strokeStart + (strokeEnd - strokeStart) * Double(segment + 1) / Double(segmentsPerStroke)
                    stampSegment(x0, threadY(x0), x1, threadY(x1), opacity: opacityOfThreadAt?(thread, (x0 + x1) / 2) ?? 1)
                }
            }
        }
        let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixelSide, pixelsHigh: pixelSide, bitsPerSample: 8, samplesPerPixel: 4,
                                      hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: pixelSide * 4, bitsPerPixel: 32)!
        let bytes = bitmap.bitmapData!
        for pixelRow in 0..<pixelSide {
            for pixelColumn in 0..<pixelSide {
                var covered = 0.0
                for sampleRow in 0..<samplesPerPixelSide {
                    for sampleColumn in 0..<samplesPerPixelSide {
                        covered += coverage[(pixelRow * samplesPerPixelSide + sampleRow) * sampleSide + pixelColumn * samplesPerPixelSide + sampleColumn]
                    }
                }
                let red = (pixelRow * pixelSide + pixelColumn) * 4, alpha = red + 3
                bytes[red] = 0; bytes[red + 1] = 0; bytes[red + 2] = 0
                bytes[alpha] = UInt8(covered * 255 / Double(samplesPerPixelSide * samplesPerPixelSide))
            }
        }
        bitmap.size = NSSize(width: points, height: points)
        let image = NSImage(size: bitmap.size)
        image.addRepresentation(bitmap)
        image.isTemplate = true
        return image
    }

    // The light runs out along thread 0 and back along thread 1 in a lap.
    static let lapSeconds = 2.0, restingOpacity = 0.28, lightLengthShareOfThread = 0.55

    private static let lightRiseShare = 0.88, lightFallShare = 0.12

    static let along: (xs: [Double], arcLengths: [Double]) = {
        let threadY = { (x: Double) in 12 + amplitude * sin(.pi * (x - crossings[0]) / 6) }
        let sampleCount = 400
        var xs = [startX], arcLengths = [0.0]
        for sample in 1...sampleCount {
            let x = startX + (endX - startX) * Double(sample) / Double(sampleCount)
            arcLengths.append(arcLengths[sample - 1] + hypot(x - xs[sample - 1], threadY(x) - threadY(xs[sample - 1])))
            xs.append(x)
        }
        return (xs, arcLengths)
    }()

    static func xAlong(_ arcLength: Double) -> Double {
        let (xs, arcLengths) = along, last = arcLengths.count - 1
        if arcLength <= 0 { return startX + arcLength }
        if arcLength >= arcLengths[last] { return endX + arcLength - arcLengths[last] }
        let after = arcLengths.firstIndex { $0 >= arcLength }!, before = after - 1
        return xs[before] + (arcLength - arcLengths[before]) / (arcLengths[after] - arcLengths[before]) * (xs[after] - xs[before])
    }

    static func lit(seconds: Double, dim: Double) -> (Int, Double) -> Double {
        let threadLength = along.arcLengths.last!, halfLap = lapSeconds / 2
        var headX = [0.0, 0.0], tailX = [0.0, 0.0], isLit = [false, false]
        for thread in 0..<2 {
            let secondsOnThread = seconds - Double(thread) * halfLap
            if secondsOnThread < 0 { continue }
            let headArcLength = secondsOnThread.truncatingRemainder(dividingBy: lapSeconds) / halfLap * threadLength
            headX[thread] = xAlong(headArcLength); tailX[thread] = xAlong(headArcLength - lightLengthShareOfThread * threadLength); isLit[thread] = true
            if thread == 1 { headX[thread] = squareSide - headX[thread]; tailX[thread] = squareSide - tailX[thread] }
        }
        let threadOpacity = 1 - (1 - restingOpacity) * dim
        return { thread, x in
            var glow = 0.0
            let shareFromTail = (x - tailX[thread]) / (headX[thread] - tailX[thread])
            if isLit[thread] && shareFromTail >= 0 && shareFromTail <= 1 {
                glow = min(shareFromTail / lightRiseShare, (1 - shareFromTail) / lightFallShare)
            }
            let lightOpacity = dim * glow
            return lightOpacity + threadOpacity * (1 - lightOpacity)
        }
    }
}

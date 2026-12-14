// Renders the app icon artwork to a 1024 px PNG.
// Usage: swift make-icon.swift OUTPUT.png
import AppKit

let output = CommandLine.arguments.dropFirst().first ?? "icon_1024.png"
let size: CGFloat = 1024
// macOS icon grid: 824 px artwork centred in a 1024 px canvas.
let inset: CGFloat = 100
let art = CGRect(x: inset, y: inset, width: size - inset * 2, height: size - inset * 2)
let radius = art.width * 0.225

let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size), pixelsHigh: Int(size), bitsPerSample: 8,
                           samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
let ctx = NSGraphicsContext.current!.cgContext

func rgb(_ hex: UInt32, _ a: CGFloat = 1) -> NSColor {
    NSColor(srgbRed: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255, blue: CGFloat(hex & 0xFF) / 255, alpha: a)
}

let squircle = NSBezierPath(roundedRect: art, xRadius: radius, yRadius: radius)

// Drop shadow under the tile.
ctx.saveGState()
ctx.setShadow(offset: CGSize(width: 0, height: -12), blur: 28, color: NSColor.black.withAlphaComponent(0.28).cgColor)
rgb(0x2B1E7A).setFill()
squircle.fill()
ctx.restoreGState()

// Background: deep indigo to teal.
ctx.saveGState()
squircle.addClip()
NSGradient(colors: [rgb(0x3A2BB8), rgb(0x2F6FE0), rgb(0x14B8A6)], atLocations: [0, 0.55, 1], colorSpace: .sRGB)!
    .draw(in: art, angle: -55)

// Soft light from the top-left, like glass catching light.
NSGradient(colors: [NSColor.white.withAlphaComponent(0.32), NSColor.white.withAlphaComponent(0)])!
    .draw(fromCenter: CGPoint(x: art.minX + art.width * 0.25, y: art.maxY - art.height * 0.15), radius: 0,
          toCenter: CGPoint(x: art.minX + art.width * 0.25, y: art.maxY - art.height * 0.15), radius: art.width * 0.8, options: [])

// Swept "dust" particles trailing the wind.
for (x, y, r, a) in [(0.20, 0.30, 16.0, 0.55), (0.14, 0.42, 10.0, 0.4), (0.27, 0.22, 9.0, 0.45), (0.10, 0.27, 7.0, 0.3), (0.32, 0.36, 6.0, 0.35)] as [(CGFloat, CGFloat, CGFloat, CGFloat)] {
    rgb(0xFFFFFF, a).setFill()
    NSBezierPath(ovalIn: CGRect(x: art.minX + art.width * x - r, y: art.minY + art.height * y - r, width: r * 2, height: r * 2)).fill()
}
ctx.restoreGState()

// Glyph: SF Symbol "wind", white with a soft shadow.
let config = NSImage.SymbolConfiguration(pointSize: 430, weight: .semibold)
    .applying(NSImage.SymbolConfiguration(paletteColors: [.white]))
if let symbol = NSImage(systemSymbolName: "wind", accessibilityDescription: nil)?.withSymbolConfiguration(config) {
    let s = symbol.size
    let rect = CGRect(x: art.midX - s.width / 2 + 20, y: art.midY - s.height / 2 + 30, width: s.width, height: s.height)
    ctx.saveGState()
    ctx.setShadow(offset: CGSize(width: 0, height: -10), blur: 24, color: NSColor.black.withAlphaComponent(0.25).cgColor)
    symbol.draw(in: rect)
    ctx.restoreGState()
}

// Sparkle: the "clean" result.
let sparkleConfig = NSImage.SymbolConfiguration(pointSize: 150, weight: .bold)
    .applying(NSImage.SymbolConfiguration(paletteColors: [rgb(0xFFF4C2)]))
if let sparkle = NSImage(systemSymbolName: "sparkle", accessibilityDescription: nil)?.withSymbolConfiguration(sparkleConfig) {
    let s = sparkle.size
    sparkle.draw(in: CGRect(x: art.maxX - s.width - 95, y: art.maxY - s.height - 90, width: s.width, height: s.height))
}

// Hairline edge highlight.
rgb(0xFFFFFF, 0.22).setStroke()
let edge = NSBezierPath(roundedRect: art.insetBy(dx: 2, dy: 2), xRadius: radius - 2, yRadius: radius - 2)
edge.lineWidth = 4
edge.stroke()

NSGraphicsContext.restoreGraphicsState()
try! rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: output))
print("wrote \(output)")

// Draws fh's interim "fh" monogram (web/public/favicon.svg, #250) as PNGs:
// the app icon and the menu-bar template image. Run by scripts/make-icons.sh.
// Usage: swift make-icons.swift <app-icon.png> <tray-template.png>
import AppKit

func png(size: Int, draw: (CGFloat) -> Void) -> Data {
    let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: size, pixelsHigh: size,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    draw(CGFloat(size))
    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

func mark(_ s: CGFloat, fontSize: CGFloat, color: NSColor, in rect: NSRect) {
    let style = NSMutableParagraphStyle()
    style.alignment = .center
    let attrs: [NSAttributedString.Key: Any] = [
        .font: NSFont.systemFont(ofSize: fontSize, weight: .bold),
        .foregroundColor: color,
        .kern: -fontSize / 19,
        .paragraphStyle: style,
    ]
    let text = NSAttributedString(string: "fh", attributes: attrs)
    let h = text.size().height
    text.draw(in: NSRect(x: rect.minX, y: rect.midY - h / 2, width: rect.width, height: h))
}

let args = CommandLine.arguments
// App icon: the favicon's tile, inset the way macOS app icons are.
let icon = png(size: 1024) { s in
    let inset = s * 0.1
    let tile = NSRect(x: inset, y: inset, width: s - 2 * inset, height: s - 2 * inset)
    NSColor(srgbRed: 0x0d / 255, green: 0x6b / 255, blue: 0x5f / 255, alpha: 1).setFill()
    NSBezierPath(roundedRect: tile, xRadius: tile.width * 0.22, yRadius: tile.width * 0.22).fill()
    mark(s, fontSize: tile.width * 0.6, color: .white, in: tile)
}
try! icon.write(to: URL(fileURLWithPath: args[1]))
// Menu-bar template: black on clear, 22pt at 2x. macOS recolours it.
let tray = png(size: 44) { s in
    mark(s, fontSize: s * 0.72, color: .black, in: NSRect(x: 0, y: 0, width: s, height: s))
}
try! tray.write(to: URL(fileURLWithPath: args[2]))

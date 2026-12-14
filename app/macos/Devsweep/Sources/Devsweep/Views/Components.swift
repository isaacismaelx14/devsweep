import AppKit
import Charts
import DevsweepKit
import SwiftUI

// MARK: Kind styling

extension CandidateKind {
    var symbol: String {
        switch self {
        case .worktree: "arrow.triangle.branch"
        case .nodeModules: "shippingbox.fill"
        case .cache: "tray.full.fill"
        case .pnpmStore: "cylinder.split.1x2.fill"
        case .nvmNode: "hexagon.fill"
        case .unknown: "questionmark.square.dashed"
        }
    }

    var color: Color {
        let palette = paletteColor
        return .adaptive(light: palette.light, dark: palette.dark)
    }
}

extension Color {
    static func adaptive(light: UInt32, dark: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            let hex = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? dark : light
            return NSColor(
                srgbRed: CGFloat((hex >> 16) & 0xFF) / 255,
                green: CGFloat((hex >> 8) & 0xFF) / 255,
                blue: CGFloat(hex & 0xFF) / 255,
                alpha: 1
            )
        })
    }
}

/// A kind glyph on a soft tinted tile.
struct KindIcon: View {
    let kind: CandidateKind
    var size: CGFloat = 28

    var body: some View {
        Image(systemName: kind.symbol)
            .font(.system(size: size * 0.46, weight: .semibold))
            .foregroundStyle(kind.color)
            .frame(width: size, height: size)
            .background(kind.color.opacity(0.16), in: .rect(cornerRadius: size * 0.3, style: .continuous))
            .accessibilityHidden(true)
    }
}

// MARK: Verdict pill

struct VerdictPill: View {
    let verdict: Verdict

    private var style: (title: String, symbol: String, color: Color) {
        switch verdict {
        case .safe: ("Safe", "checkmark.circle.fill", .accentColor)
        case .keep: ("Keep", "lock.fill", .secondary)
        case .needsReview: ("Review", "exclamationmark.triangle.fill", .orange)
        case .unknown(let raw): (raw, "questionmark.circle", .secondary)
        }
    }

    var body: some View {
        Label(style.title, systemImage: style.symbol)
            .font(.caption.weight(.semibold))
            .labelStyle(.titleAndIcon)
            .foregroundStyle(style.color)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(style.color.opacity(0.14), in: .capsule)
            .fixedSize()
            .accessibilityLabel("Verdict: \(style.title)")
    }
}

// MARK: Hero number

struct HeroBytes: View {
    let bytes: Int64
    var size: CGFloat = 48
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let parts = ByteCount.parts(bytes)
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            Text(parts.value)
                .font(.system(size: size, weight: .bold, design: .rounded))
                .tracking(-0.02 * size)
                .contentTransition(.numericText(value: parts.number))
            Text(parts.unit)
                .font(.system(size: size * 0.46, weight: .semibold, design: .rounded))
                .foregroundStyle(.secondary)
        }
        .monospacedDigit()
        .animation(reduceMotion ? nil : .spring(duration: 0.45, bounce: 0.15), value: bytes)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(ByteCount.string(bytes))
    }
}

// MARK: Donut

struct KindDonut: View {
    let slices: [KindSlice]
    var lineWidthRatio: Double = 0.64
    var showsCenter = true
    @State private var selectedAngle: Int64?

    private var selected: KindSlice? {
        guard let selectedAngle else { return nil }
        var running: Int64 = 0
        for slice in slices {
            running += slice.bytes
            if selectedAngle <= running { return slice }
        }
        return nil
    }

    var body: some View {
        Chart(slices) { slice in
            SectorMark(
                angle: .value("Bytes", slice.bytes),
                innerRadius: .ratio(lineWidthRatio),
                angularInset: 1.5
            )
            .cornerRadius(4)
            .foregroundStyle(slice.kind.color)
            .opacity(selected == nil || selected == slice ? 1 : 0.35)
            .accessibilityLabel(slice.kind.displayName)
            .accessibilityValue(ByteCount.string(slice.bytes))
        }
        .chartLegend(.hidden)
        .chartAngleSelection(value: $selectedAngle)
        .chartBackground { proxy in
            GeometryReader { geo in
                if showsCenter, let frame = proxy.plotFrame {
                    let rect = geo[frame]
                    VStack(spacing: 0) {
                        if let selected {
                            Image(systemName: selected.kind.symbol).foregroundStyle(selected.kind.color)
                            Text(ByteCount.string(selected.bytes)).font(.headline.monospacedDigit())
                            Text(selected.kind.displayName).font(.caption2).foregroundStyle(.secondary)
                        } else {
                            Image(systemName: "sparkles").font(.title3).foregroundStyle(.tint)
                        }
                    }
                    .position(x: rect.midX, y: rect.midY)
                }
            }
        }
        .overlay {
            if slices.isEmpty {
                Circle().strokeBorder(.quaternary, lineWidth: 10)
            }
        }
    }
}

/// Color dot + name + size; the legend that carries identity next to every chart.
struct KindLegendRow: View {
    let kind: CandidateKind
    let bytes: Int64

    var body: some View {
        HStack(spacing: 8) {
            Circle().fill(kind.color).frame(width: 8, height: 8)
            Text(kind.displayName).foregroundStyle(.primary)
            Spacer(minLength: 8)
            Text(ByteCount.string(bytes)).foregroundStyle(.secondary).monospacedDigit()
        }
        .font(.callout)
        .accessibilityElement(children: .combine)
    }
}

// MARK: Permission card

struct PermissionCard: View {
    var compact = false
    @AppModelEnvironment private var model

    var body: some View {
        VStack(alignment: .leading, spacing: compact ? 8 : 12) {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: "lock.shield.fill")
                    .font(.system(size: compact ? 22 : 30))
                    .foregroundStyle(.orange)
                    .symbolRenderingMode(.hierarchical)
                VStack(alignment: .leading, spacing: 4) {
                    Text("Devsweep needs Full Disk Access")
                        .font(compact ? .headline : .title3.weight(.semibold))
                    Text("macOS blocked some folders, so the results are partial. Turn on Devsweep under Privacy & Security › Full Disk Access, then check again. Devsweep only reads until you confirm a clean.")
                        .font(compact ? .caption : .callout)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            GlassEffectContainer(spacing: 8) {
                HStack(spacing: 8) {
                    Button("Open Privacy Settings", systemImage: "gearshape") { model.openFullDiskAccessSettings() }
                        .primaryActionStyle(tint: .orange)
                    Button("Check Again", systemImage: "arrow.clockwise") { model.scan() }
                        .secondaryActionStyle()
                        .disabled(model.store.isScanning)
                }
                .controlSize(compact ? .small : .regular)
            }
        }
        .padding(compact ? 12 : 18)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.orange.opacity(0.10), in: .rect(cornerRadius: compact ? 14 : 20, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: compact ? 14 : 20, style: .continuous)
                .strokeBorder(.orange.opacity(0.25), lineWidth: 1)
        }
        .accessibilityElement(children: .contain)
    }
}

struct DemoBadge: View {
    var body: some View {
        Text("DEMO")
            .font(.system(size: 9, weight: .heavy, design: .rounded))
            .foregroundStyle(.white)
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(.purple.gradient, in: .capsule)
            .accessibilityLabel("Demo mode: fixture data, nothing on disk is changed")
            .help("Demo mode: fixture data, nothing on disk is changed")
    }
}

extension Animation {
    /// The app's one motion curve: short, critically damped unless momentum warrants more.
    static let sweep = Animation.spring(duration: 0.35, bounce: 0)
}

// MARK: Paths

/// Path display relative to the home the plan was made in. Demo fixtures come from
/// `/Users/demo`, so demo mode abbreviates against that instead of the real home.
@MainActor
enum Display {
    static var home = NSHomeDirectory()

    static func path(_ path: String) -> String { PathDisplay.abbreviate(path, home: home) }

    /// Abbreviates every home path inside free text (evidence lines, reasons).
    static func text(_ text: String) -> String {
        text.replacingOccurrences(of: home + "/", with: "~/")
    }
}

extension Candidate {
    /// pnpm stores carry 0 bytes because what a prune frees is unknown, not zero.
    var sizeText: String {
        kind == .pnpmStore && bytes == 0 ? "Size unknown" : ByteCount.string(bytes)
    }
}

// MARK: Action styles

extension View {
    /// The one primary action of a screen: prominent glass in the accent color
    /// (or a semantic tint such as red for the destructive confirm).
    func primaryActionStyle(tint: Color = .accentColor) -> some View {
        modifier(ActionStyle(prominent: true, tint: tint))
    }

    /// Primary action in a panel that AppKit may not treat as key (the menu
    /// bar panel): tinted glass keeps its color either way.
    func panelPrimaryActionStyle(tint: Color = .accentColor) -> some View {
        modifier(PanelPrimaryStyle(tint: tint))
    }

    /// Secondary actions: plain glass with a full-contrast label, so an
    /// enabled button never reads as disabled. Apply `.disabled` after this.
    func secondaryActionStyle() -> some View {
        modifier(ActionStyle(prominent: false, tint: nil))
    }
}

private struct PanelPrimaryStyle: ViewModifier {
    let tint: Color

    func body(content: Content) -> some View {
        content.buttonStyle(FilledCapsuleButtonStyle(tint: tint))
    }
}

/// A solid accent capsule. Unlike prominent glass it does not lose its color
/// when AppKit considers the hosting window inactive.
private struct FilledCapsuleButtonStyle: ButtonStyle {
    let tint: Color
    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.controlSize) private var controlSize

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.body.weight(.medium))
            .foregroundStyle(isEnabled ? AnyShapeStyle(.white) : AnyShapeStyle(.tertiary))
            .padding(.horizontal, 14)
            .frame(minHeight: controlSize == .large ? 34 : 28)
            .background {
                Capsule().fill(isEnabled ? AnyShapeStyle(tint) : AnyShapeStyle(.quaternary))
                    .brightness(configuration.isPressed ? -0.08 : 0)
            }
            .contentShape(.capsule)
            .scaleEffect(configuration.isPressed ? 0.98 : 1)
            .animation(.sweep, value: configuration.isPressed)
    }
}

private struct ActionStyle: ViewModifier {
    let prominent: Bool
    let tint: Color?
    @Environment(\.isEnabled) private var isEnabled

    func body(content: Content) -> some View {
        if prominent {
            content
                .buttonStyle(.glassProminent)
                .tint(tint)
                // Disabled prominent glass keeps its shape; dimming makes the
                // state obvious next to an enabled one.
                .opacity(isEnabled ? 1 : 0.45)
        } else {
            content
                .buttonStyle(.glass)
                .foregroundStyle(isEnabled ? AnyShapeStyle(.primary) : AnyShapeStyle(.tertiary))
        }
    }
}

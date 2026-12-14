/// A kind's chart and icon color, as sRGB hex for light and dark appearance.
public struct KindColor: Hashable, Sendable {
    public let token: String
    public let light: UInt32
    public let dark: UInt32
}

extension CandidateKind {
    /// The one place kind colors are defined. Checked with the dataviz palette
    /// validator on every pair (not just neighbors), since the sidebar, cards
    /// and donut show all kinds together:
    /// - light on #f2f2f2: CVD ΔE ≥ 9.9, normal ΔE ≥ 23.3
    /// - dark on #2a2a2a: CVD ΔE ≥ 8.6, normal ΔE ≥ 16.6, all ≥ 3:1
    /// Sky and gold sit below 3:1 in light mode, so every color is shown next
    /// to its label. Red and orange hues are left out: they read as errors and
    /// the "needs review" pill already uses orange.
    public var paletteColor: KindColor {
        switch self {
        case .worktree: KindColor(token: "indigo", light: 0x4159D4, dark: 0x5673F0)
        case .nodeModules: KindColor(token: "green", light: 0x326402, dark: 0x4E822C)
        case .cache: KindColor(token: "sky", light: 0x28B8E5, dark: 0x12AEDB)
        case .pnpmStore: KindColor(token: "gold", light: 0xB18E15, dark: 0xBB9725)
        case .nvmNode: KindColor(token: "plum", light: 0x96026D, dark: 0xCA449A)
        case .unknown: KindColor(token: "neutral", light: 0x8A8A8E, dark: 0x98989D)
        }
    }
}

import Testing
@testable import DevsweepKit

@Suite("Kind palette")
struct KindPaletteTests {
    private let allKinds = CandidateKind.known + [.unknown("docker_image")]

    @Test("every kind has its own color token")
    func distinctTokens() {
        let tokens = allKinds.map(\.paletteColor.token)
        #expect(Set(tokens).count == allKinds.count)
    }

    @Test("light and dark values are distinct across kinds")
    func distinctValues() {
        let light = allKinds.map(\.paletteColor.light)
        let dark = allKinds.map(\.paletteColor.dark)
        #expect(Set(light).count == allKinds.count)
        #expect(Set(dark).count == allKinds.count)
    }

    @Test("unknown kinds share the neutral token")
    func unknownIsNeutral() {
        #expect(CandidateKind.unknown("a").paletteColor == CandidateKind.unknown("b").paletteColor)
        #expect(CandidateKind.unknown("a").paletteColor.token == "neutral")
    }

    @Test("node_modules and Node versions no longer share a hue")
    func nodeKindsDiffer() {
        #expect(CandidateKind.nodeModules.paletteColor.token != CandidateKind.nvmNode.paletteColor.token)
    }
}

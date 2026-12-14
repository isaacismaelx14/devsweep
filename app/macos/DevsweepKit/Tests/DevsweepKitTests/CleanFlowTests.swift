import Foundation
import Testing
@testable import DevsweepKit

@MainActor
@Suite("Clean flow")
struct CleanFlowTests {
    let planURL = URL(fileURLWithPath: "/tmp/devsweep-plan.json")
    let a = candidate(id: "aaaaaaaaaaaaaaaa", path: "/Users/demo/Development/a/node_modules", bytes: 100)
    let b = candidate(id: "bbbbbbbbbbbbbbbb", kind: .worktree, path: "/Users/demo/Development/b", bytes: 50)
    let keep = candidate(id: "kkkkkkkkkkkkkkkk", bytes: 999, verdict: .keep)

    @Test("only safe candidates enter the flow")
    func onlySafe() {
        let flow = CleanFlowModel(engine: StubEngine(), planURL: planURL, candidates: [a, keep, b])
        #expect(flow.candidates.map(\.id) == [a.id, b.id])
        #expect(flow.plannedBytes == 150)
        #expect(flow.stage == .ready)
    }

    @Test("preview runs a dry run for exactly the selected IDs")
    func preview() async {
        let engine = StubEngine(dryRunEvents: [.start(total: 2, dryRun: true), outcome(a, .wouldRemove), outcome(b, .wouldRemove), done(true, wouldRemove: 2, freed: 150), .exited(.ok)])
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [a, b])
        await flow.preview()
        #expect(engine.applyCalls == [.init(planURL: planURL, ids: [a.id, b.id], dryRun: true)])
        #expect(flow.stage == .review)
        #expect(flow.canConfirm)
        #expect(flow.preview.wouldRemoveIDs == [a.id, b.id])
    }

    @Test("confirm before a preview does nothing")
    func confirmWithoutPreview() async {
        let engine = StubEngine()
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [a])
        await flow.confirm()
        #expect(engine.applyCalls.isEmpty)
        #expect(flow.stage == .ready)
    }

    @Test("confirm runs the real apply once, only for IDs the dry run would remove")
    func confirmOnlyWouldRemove() async {
        let engine = StubEngine(
            dryRunEvents: [.start(total: 2, dryRun: true), outcome(a, .wouldRemove), outcome(b, .skipped, reason: "no longer safe: has uncommitted changes"), done(true, wouldRemove: 1, skipped: 1, freed: 100), .exited(.skipped)],
            realEvents: [.start(total: 1, dryRun: false), outcome(a, .removed), done(false, removed: 1, freed: 100), .exited(.ok)]
        )
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [a, b])
        await flow.preview()
        await flow.confirm()
        await flow.confirm()
        #expect(engine.applyCalls.filter { !$0.dryRun } == [.init(planURL: planURL, ids: [a.id], dryRun: false)])
        #expect(flow.stage == .finished)
        #expect(flow.run.freedBytes == 100)
        #expect(flow.run.exitStatus == .ok)
    }

    @Test("nothing to confirm when the dry run would remove nothing")
    func nothingToConfirm() async {
        let engine = StubEngine(dryRunEvents: [.start(total: 1, dryRun: true), outcome(a, .skipped), done(true, skipped: 1), .exited(.skipped)])
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [a])
        await flow.preview()
        #expect(!flow.canConfirm)
        await flow.confirm()
        #expect(engine.applyCalls.allSatisfy { $0.dryRun })
    }

    @Test("engine errors surface as a failed stage")
    func failure() async {
        let engine = StubEngine(applyError: .usage("unsupported plan schema_version 2"))
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [a])
        await flow.preview()
        guard case .failed(let message) = flow.stage else { Issue.record("not failed: \(flow.stage)"); return }
        #expect(message.contains("schema_version 2"))
        #expect(!flow.canConfirm)
    }

    @Test("a dry run with a candidate the stream never reports is not confirmable for that ID")
    func previewItemLookup() async {
        let engine = StubEngine(dryRunEvents: [.start(total: 2, dryRun: true), outcome(a, .wouldRemove), done(true, wouldRemove: 1, freed: 100), .exited(.ok)])
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [a, b])
        await flow.preview()
        #expect(flow.previewOutcome(for: a)?.status == .wouldRemove)
        #expect(flow.previewOutcome(for: b) == nil)
        #expect(flow.confirmBytes == 100)
    }

    @Test("an empty selection never calls the engine")
    func emptySelection() async {
        let engine = StubEngine()
        let flow = CleanFlowModel(engine: engine, planURL: planURL, candidates: [keep])
        await flow.preview()
        #expect(engine.applyCalls.isEmpty)
        #expect(!flow.canConfirm)
    }
}

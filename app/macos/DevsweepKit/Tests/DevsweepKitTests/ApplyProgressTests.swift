import Foundation
import Testing
@testable import DevsweepKit

@Suite("Apply progress reducer")
struct ApplyProgressTests {
    private func reduce(_ events: [ApplyEvent]) -> ApplyProgress {
        events.reduce(into: ApplyProgress()) { $0.reduce($1) }
    }

    @Test("starts idle with no progress")
    func idle() {
        let p = ApplyProgress()
        #expect(p.phase == .idle)
        #expect(p.fraction == 0)
    }

    @Test("start sets total and dry run")
    func start() {
        let p = reduce([.start(total: 4, dryRun: true)])
        #expect(p.phase == .running)
        #expect(p.total == 4)
        #expect(p.dryRun)
        #expect(p.fraction == 0)
    }

    @Test("candidates advance the fraction and keep arrival order")
    func candidates() throws {
        let events = try Fixtures.events("apply-mixed.ndjson")
        let partial = reduce(Array(events.prefix(3)))
        #expect(partial.completed == 2)
        #expect(partial.fraction == 2.0 / 5.0)
        #expect(partial.items.map(\.status) == [.removed, .skipped])
        #expect(partial.freedBytes == 1_799_188_480)
    }

    @Test("done finishes with authoritative counts")
    func done() throws {
        let p = reduce(try Fixtures.events("apply-mixed.ndjson"))
        #expect(p.phase == .finished)
        #expect(p.fraction == 1)
        #expect(p.summary?.failed == 1)
        #expect(p.skipped.count == 3)
        #expect(p.failed.count == 1)
        #expect(p.succeeded.count == 1)
        #expect(p.outcome(for: "deadbeefdeadbeef")?.reason == "id not in plan")
    }

    @Test("dry run lists the IDs that would be removed")
    func dryRun() throws {
        let p = reduce(try Fixtures.events("apply-dry-run.ndjson"))
        #expect(p.dryRun)
        #expect(p.succeeded.count == 5)
        #expect(p.wouldRemoveIDs.count == 5)
        #expect(p.freedBytes == p.summary?.freedBytes)
    }

    @Test("exit status is recorded; unknown events are ignored")
    func exitAndUnknown() {
        let p = reduce([.start(total: 0, dryRun: false), .unknown("heartbeat"), .done(ApplySummary(removed: 0, wouldRemove: 0, skipped: 0, failed: 0, freedBytes: 0, dryRun: false)), .exited(.ok)])
        #expect(p.exitStatus == .ok)
        #expect(p.fraction == 1)
        #expect(p.items.isEmpty)
    }

    @Test("an empty run completes at 100%")
    func emptyRun() {
        let p = reduce([.start(total: 0, dryRun: true)])
        #expect(p.fraction == 0)
        let finished = reduce([.start(total: 0, dryRun: true), .done(ApplySummary(removed: 0, wouldRemove: 0, skipped: 0, failed: 0, freedBytes: 0, dryRun: true))])
        #expect(finished.fraction == 1)
    }
}

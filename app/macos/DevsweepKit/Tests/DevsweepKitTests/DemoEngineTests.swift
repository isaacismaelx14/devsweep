import Foundation
import Testing
@testable import DevsweepKit

@Suite("Demo engine")
struct DemoEngineTests {
    private let engine = DemoEngine(fixtures: Fixtures.directory, scanDelay: .zero, eventDelay: .zero)

    private func planURL(_ name: String = "plan.json") -> URL { Fixtures.directory.appending(path: name) }

    private func collect(_ ids: [String], dryRun: Bool, engine: DemoEngine? = nil) async throws -> [ApplyEvent] {
        var events: [ApplyEvent] = []
        for try await e in (engine ?? self.engine).apply(planURL: planURL(), ids: ids, dryRun: dryRun) { events.append(e) }
        return events
    }

    private func outcomes(_ events: [ApplyEvent]) -> [CandidateOutcome] {
        events.compactMap { if case .candidate(let o) = $0 { o } else { nil } }
    }

    @Test("scan returns the fixture plan and raw bytes")
    func scan() async throws {
        let report = try await engine.scan(.default)
        #expect(report.plan == (try Fixtures.plan()))
        #expect(report.rawJSON == (try Fixtures.data("plan.json")))
        #expect(report.exitStatus == .ok)
    }

    @Test("a permission demo scan reports exit 3")
    func permissionScan() async throws {
        let report = try await DemoEngine(fixtures: Fixtures.directory, planName: "plan-permission-denied.json", scanDelay: .zero, eventDelay: .zero).scan(.default)
        #expect(report.exitStatus == .permissionDenied)
    }

    @Test("dry run reports would_remove for safe IDs, deepest path first")
    func dryRun() async throws {
        let p = try Fixtures.plan()
        let worktree = try #require(p.candidates.first { $0.path.hasSuffix("/captions") || $0.path.hasSuffix("/cr-1137") })
        let nested = try #require(p.candidates.first { $0.path.hasSuffix("/captions/node_modules") })
        let events = try await collect([worktree.id, nested.id], dryRun: true)
        #expect(events.first == .start(total: 2, dryRun: true))
        #expect(outcomes(events).allSatisfy { $0.status == .wouldRemove })
        #expect(outcomes(events).first?.id == nested.id)
        guard case .done(let summary) = events[events.count - 2] else { Issue.record("no done"); return }
        #expect(summary.wouldRemove == 2)
        #expect(summary.freedBytes == worktree.bytes + nested.bytes)
        #expect(events.last == .exited(.ok))
    }

    @Test("real run replays skipped and failed outcomes from the mixed fixture")
    func realRunMixed() async throws {
        let p = try Fixtures.plan()
        let uv = try #require(p.candidates.first { $0.path.hasSuffix("/.cache/uv") })
        let npm = try #require(p.candidates.first { $0.path.hasSuffix("/.npm/_cacache") })
        let events = try await collect([uv.id, npm.id], dryRun: false)
        let byID = Dictionary(uniqueKeysWithValues: outcomes(events).map { ($0.id, $0) })
        #expect(byID[uv.id]?.status == .skipped)
        #expect(byID[uv.id]?.reason.contains("uv") == true)
        #expect(byID[npm.id]?.status == .removed)
        #expect(events.last == .exited(.skipped))
    }

    @Test("unknown and non-safe IDs are skipped like the CLI does")
    func skipsUnknownAndUnsafe() async throws {
        let keep = try #require(try Fixtures.plan().candidates.first { $0.verdict == .keep })
        let events = try await collect(["ffffffffffffffff", keep.id], dryRun: true)
        let reasons = Set(outcomes(events).map(\.reason))
        #expect(reasons == ["id not in plan", "not safe in the plan (keep)"])
        #expect(outcomes(events).allSatisfy { $0.status == .skipped && $0.freedBytes == 0 })
    }

    @Test("events are paced by the injected delay")
    func pacing() async throws {
        let recorder = SleepRecorder()
        let slow = DemoEngine(fixtures: Fixtures.directory, scanDelay: .zero, eventDelay: .milliseconds(5), sleep: { await recorder.record($0) })
        let ids = try Fixtures.plan().candidates.filter(\.verdict.isSafe).prefix(3).map(\.id)
        _ = try await collect(ids, dryRun: true, engine: slow)
        #expect(await recorder.durations == Array(repeating: .milliseconds(5), count: 3))
    }
}

actor SleepRecorder {
    private(set) var durations: [Duration] = []
    func record(_ d: Duration) { durations.append(d) }
}

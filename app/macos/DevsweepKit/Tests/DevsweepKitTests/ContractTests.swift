import Foundation
import Testing
@testable import DevsweepKit

@Suite("Contract decoding")
struct ContractTests {
    @Test("every plan fixture decodes")
    func everyPlanFixtureDecodes() throws {
        let files = try Fixtures.allFiles(withExtension: "json")
        #expect(files.count >= 5)
        for url in files {
            let plan = try Plan.decode(from: Data(contentsOf: url))
            #expect(plan.schemaVersion == 1, "\(url.lastPathComponent)")
        }
    }

    @Test("every apply fixture decodes into start, candidates, done")
    func everyApplyFixtureDecodes() throws {
        let files = try Fixtures.allFiles(withExtension: "ndjson")
        #expect(files.count == 3)
        for url in files {
            let events = try Fixtures.events(url.lastPathComponent)
            guard case .start = events.first, case .done = events.last else {
                Issue.record("\(url.lastPathComponent) is not framed by start/done")
                continue
            }
            let candidates = events.compactMap { if case .candidate(let o) = $0 { o } else { nil } }
            #expect(candidates.count == events.count - 2)
        }
    }

    @Test("plan fields map to the model")
    func planFields() throws {
        let plan = try Fixtures.plan()
        #expect(plan.roots == ["/Users/demo/Development"])
        #expect(plan.minIdleDays == 3)
        #expect(plan.errors.isEmpty)
        #expect(plan.generatedAt == ISO8601DateFormatter().date(from: "2026-12-14T15:42:07Z"))
        #expect(Set(plan.candidates.map(\.kind)) == Set(CandidateKind.known))
        #expect(Set(plan.candidates.map(\.verdict)) == [.safe, .keep, .needsReview])
        #expect(plan.totals.reclaimableBytes == plan.candidates.filter { $0.verdict == .safe }.reduce(0) { $0 + $1.bytes })
        #expect(plan.totals.bytes(for: .nodeModules) > 0)
    }

    @Test("pnpm runner is decoded only where present")
    func runner() throws {
        let plan = try Fixtures.plan()
        let store = try #require(plan.candidates.first { $0.path.hasSuffix("/store/v10") })
        #expect(store.runner?.version == "10.33.0")
        #expect(store.runner?.corepack == false)
        #expect(store.runner?.storePath == store.path)
        #expect(plan.candidates.first { $0.kind == .worktree }?.runner == nil)
    }

    @Test("permission errors are recognised")
    func permissionErrors() throws {
        let plan = try Fixtures.plan("plan-permission-denied.json")
        #expect(plan.hasPermissionErrors)
        #expect(plan.errors.allSatisfy { $0.kind == .permission })
        #expect(try Fixtures.plan("plan-with-errors.json").hasPermissionErrors == false)
        #expect(try Fixtures.plan("plan-with-errors.json").errors.map(\.kind) == [.notFound, .other])
    }

    @Test("unknown fields and enum values are tolerated, never safe")
    func forwardCompatibility() throws {
        let plan = try Fixtures.plan("future/plan-unknown-fields.json")
        let future = try #require(plan.candidates.first { $0.kind == .unknown("docker_image") })
        #expect(future.verdict == .unknown("quarantine"))
        #expect(future.verdict.isSafe == false)
        #expect(plan.errors.last?.kind == .unknown("timeout"))
    }

    @Test("a newer schema version is refused")
    func newerSchemaIsRefused() throws {
        let data = Data(#"{"schema_version": 2, "generated_at": "2026-12-14T15:42:07Z", "roots": [], "min_idle_days": 3, "candidates": [], "totals": {"reclaimable_bytes": 0, "by_kind": {}}, "errors": []}"#.utf8)
        #expect(throws: ContractError.unsupportedSchemaVersion(2)) { try Plan.decode(from: data) }
    }

    @Test("missing arrays decode as empty")
    func lenientArrays() throws {
        let data = Data(#"{"schema_version": 1, "generated_at": "2026-12-14T15:42:07Z", "roots": [], "min_idle_days": 3, "candidates": [{"id": "a", "kind": "cache", "path": "/x", "bytes": 1, "reason": "r", "verdict": "safe"}], "totals": {"reclaimable_bytes": 1, "by_kind": {}}}"#.utf8)
        let plan = try Plan.decode(from: data)
        #expect(plan.errors.isEmpty)
        #expect(plan.candidates.first?.evidence == [])
    }

    @Test("candidate events decode status, kind and bytes")
    func candidateEvents() throws {
        let events = try Fixtures.events("apply-mixed.ndjson")
        let outcomes = events.compactMap { if case .candidate(let o) = $0 { o } else { nil } }
        #expect(outcomes.map(\.status) == [.removed, .skipped, .skipped, .skipped, .failed])
        let unknownID = try #require(outcomes.first { $0.id == "deadbeefdeadbeef" })
        #expect(unknownID.kind == nil)
        #expect(unknownID.path == "")
        #expect(outcomes[0].freedBytes == 1_799_188_480)
        guard case .done(let summary) = events.last else { Issue.record("no done"); return }
        #expect(summary == ApplySummary(removed: 1, wouldRemove: 0, skipped: 3, failed: 1, freedBytes: 1_799_188_480, dryRun: false))
    }

    @Test("unknown event types decode as unknown instead of failing")
    func unknownEvent() throws {
        let event = try ApplyEvent.decode(line: Data(#"{"event":"heartbeat","at":1}"#.utf8))
        #expect(event == .unknown("heartbeat"))
        let status = try ApplyEvent.decode(line: Data(#"{"event":"candidate","id":"a","path":"/x","kind":"cache","status":"quarantined","reason":"","freed_bytes":0}"#.utf8))
        guard case .candidate(let o) = status else { Issue.record("not a candidate"); return }
        #expect(o.status == .unknown("quarantined"))
    }

    @Test("exit codes map to typed statuses")
    func exitCodes() {
        #expect(ScanExitStatus(code: 0) == .ok)
        #expect(ScanExitStatus(code: 3) == .permissionDenied)
        #expect(ScanExitStatus(code: 1) == .usage)
        #expect(ScanExitStatus(code: 2) == .unexpected(2))
        #expect(ApplyExitStatus(code: 0) == .ok)
        #expect(ApplyExitStatus(code: 1) == .usage)
        #expect(ApplyExitStatus(code: 2) == .skipped)
        #expect(ApplyExitStatus(code: 3) == .permissionDenied)
        #expect(ApplyExitStatus(code: 4) == .failed)
        #expect(ApplyExitStatus(code: 9) == .unexpected(9))
        #expect(ApplyExitStatus(code: 4).isOutcome)
        #expect(ApplyExitStatus(code: 1).isOutcome == false)
    }

    @Test("expected exit status from a summary follows 4 > 3 > 2 precedence")
    func exitFromSummary() {
        #expect(ApplyExitStatus.expected(for: ApplySummary(removed: 1, wouldRemove: 0, skipped: 1, failed: 1, freedBytes: 0, dryRun: false)) == .failed)
        #expect(ApplyExitStatus.expected(for: ApplySummary(removed: 1, wouldRemove: 0, skipped: 1, failed: 0, freedBytes: 0, dryRun: false)) == .skipped)
        #expect(ApplyExitStatus.expected(for: ApplySummary(removed: 0, wouldRemove: 2, skipped: 0, failed: 0, freedBytes: 0, dryRun: true)) == .ok)
    }
}

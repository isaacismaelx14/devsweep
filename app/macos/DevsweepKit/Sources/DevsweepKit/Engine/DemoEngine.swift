import Foundation

/// A fake engine fed by the contract fixtures. It never runs devsweep and never
/// touches the disk beyond reading fixture and plan files. Used for `--demo`,
/// screenshots and UI development.
public struct DemoEngine: CleanupEngine {
    public typealias Sleep = @Sendable (Duration) async throws -> Void

    private let fixtures: URL
    private let planName: String
    private let home: String
    private let scanDelay: Duration
    private let eventDelay: Duration
    private let sleep: Sleep

    public init(
        fixtures: URL,
        planName: String = "plan.json",
        home: String = "/Users/demo",
        scanDelay: Duration = .milliseconds(1_600),
        eventDelay: Duration = .milliseconds(550),
        sleep: @escaping Sleep = { try await Task.sleep(for: $0) }
    ) {
        self.fixtures = fixtures
        self.planName = planName
        self.home = home
        self.scanDelay = scanDelay
        self.eventDelay = eventDelay
        self.sleep = sleep
    }

    public func scan(_ options: ScanOptions) async throws -> ScanReport {
        if scanDelay > .zero { try await sleep(scanDelay) }
        let data = try Data(contentsOf: fixtures.appending(path: planName))
        let plan = try Plan.decode(from: data)
        return ScanReport(plan: plan, rawJSON: data, exitStatus: plan.hasPermissionErrors ? .permissionDenied : .ok)
    }

    public func apply(planURL: URL, ids: [String], dryRun: Bool) -> AsyncThrowingStream<ApplyEvent, any Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    let plan = try Plan.decode(from: Data(contentsOf: planURL))
                    let scripted = dryRun ? [:] : try scriptedFailures()
                    let outcomes = Self.outcomes(for: ids, in: plan, dryRun: dryRun, scripted: scripted, home: home)
                    continuation.yield(.start(total: outcomes.count, dryRun: dryRun))
                    for outcome in outcomes {
                        if eventDelay > .zero { try await sleep(eventDelay) }
                        continuation.yield(.candidate(outcome))
                    }
                    let summary = ApplySummary(
                        removed: outcomes.filter { $0.status == .removed }.count,
                        wouldRemove: outcomes.filter { $0.status == .wouldRemove }.count,
                        skipped: outcomes.filter { $0.status == .skipped }.count,
                        failed: outcomes.filter { $0.status == .failed }.count,
                        freedBytes: outcomes.reduce(0) { $0 + $1.freedBytes },
                        dryRun: dryRun
                    )
                    continuation.yield(.done(summary))
                    continuation.yield(.exited(ApplyExitStatus.expected(for: summary)))
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    /// Skipped and failed outcomes from `apply-mixed.ndjson`, keyed by ID, so a demo
    /// real run shows what partial results look like.
    private func scriptedFailures() throws -> [String: CandidateOutcome] {
        let text = try String(contentsOf: fixtures.appending(path: "apply-mixed.ndjson"), encoding: .utf8)
        var result: [String: CandidateOutcome] = [:]
        for line in text.split(separator: "\n") {
            if case .candidate(let o) = try ApplyEvent.decode(line: Data(line.utf8)), !o.status.isSuccess {
                result[o.id] = o
            }
        }
        return result
    }

    static func outcomes(for ids: [String], in plan: Plan, dryRun: Bool, scripted: [String: CandidateOutcome], home: String) -> [CandidateOutcome] {
        let requested = ids.map { id in (id, plan.candidate(id: id)) }
        // Same order as the CLI: deepest path first.
        let ordered = requested.sorted { a, b in
            let da = a.1?.path.split(separator: "/").count ?? Int.max
            let db = b.1?.path.split(separator: "/").count ?? Int.max
            return da != db ? da > db : (a.1?.path ?? "") < (b.1?.path ?? "")
        }
        return ordered.map { id, candidate in
            guard let c = candidate else {
                return CandidateOutcome(id: id, path: "", kind: nil, status: .skipped, reason: "id not in plan", freedBytes: 0)
            }
            guard c.verdict.isSafe else {
                return CandidateOutcome(id: id, path: c.path, kind: c.kind, status: .skipped, reason: "not safe in the plan (\(c.verdict.rawValue))", freedBytes: 0)
            }
            if let failure = scripted[id] { return failure }
            var reason = c.reason
            if c.kind == .pnpmStore, let runner = c.runner {
                reason = dryRun ? "would run \(runner.exec) store prune from \(home)" : "\(runner.exec) store prune: Removed 1843 packages"
            }
            return CandidateOutcome(id: id, path: c.path, kind: c.kind, status: dryRun ? .wouldRemove : .removed, reason: reason, freedBytes: c.bytes)
        }
    }
}

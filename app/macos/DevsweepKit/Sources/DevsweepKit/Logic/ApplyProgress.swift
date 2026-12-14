import Foundation

/// Reduces an apply event stream into what a progress UI needs.
public struct ApplyProgress: Equatable, Sendable {
    public enum Phase: Equatable, Sendable { case idle, running, finished }

    public private(set) var phase: Phase = .idle
    public private(set) var dryRun = false
    public private(set) var total = 0
    /// Candidate outcomes in arrival order.
    public private(set) var items: [CandidateOutcome] = []
    public private(set) var summary: ApplySummary?
    public private(set) var exitStatus: ApplyExitStatus?

    public init() {}

    public mutating func reduce(_ event: ApplyEvent) {
        switch event {
        case .start(let total, let dryRun):
            phase = .running
            self.total = total
            self.dryRun = dryRun
        case .candidate(let outcome):
            items.append(outcome)
        case .done(let summary):
            self.summary = summary
            dryRun = summary.dryRun
            phase = .finished
        case .exited(let status):
            exitStatus = status
            phase = .finished
        case .unknown:
            break
        }
    }

    public var completed: Int { items.count }

    public var fraction: Double {
        if summary != nil { return 1 }
        guard total > 0 else { return 0 }
        return min(Double(completed) / Double(total), 1)
    }

    public var freedBytes: Int64 { summary?.freedBytes ?? items.reduce(0) { $0 + $1.freedBytes } }

    public var succeeded: [CandidateOutcome] { items.filter(\.status.isSuccess) }
    public var skipped: [CandidateOutcome] { items.filter { $0.status == .skipped } }
    public var failed: [CandidateOutcome] { items.filter { $0.status == .failed } }

    /// IDs a dry run reported as `would_remove`; the only ones a real run should request.
    public var wouldRemoveIDs: [String] { items.filter { $0.status == .wouldRemove }.map(\.id) }

    public func outcome(for id: String) -> CandidateOutcome? { items.first { $0.id == id } }
}

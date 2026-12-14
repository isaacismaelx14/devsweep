import Foundation

/// Candidates of one kind, ready for a sidebar row or a list.
public struct KindGroup: Identifiable, Equatable, Sendable {
    public var kind: CandidateKind
    /// Safe first, then largest first.
    public var candidates: [Candidate]

    public var id: String { kind.rawValue }
    public var count: Int { candidates.count }
    public var safeCount: Int { candidates.filter(\.verdict.isSafe).count }
    public var reclaimableBytes: Int64 { candidates.filter(\.verdict.isSafe).reduce(0) { $0 + $1.bytes } }
}

public struct KindSlice: Identifiable, Equatable, Sendable {
    public var kind: CandidateKind
    public var bytes: Int64
    public var id: String { kind.rawValue }
}

/// Derived, read-only view of a plan: grouping, totals and highlights.
public struct PlanOverview: Equatable, Sendable {
    public var groups: [KindGroup]

    public init(plan: Plan) {
        var buckets: [CandidateKind: [Candidate]] = [:]
        var unknownOrder: [CandidateKind] = []
        for c in plan.candidates {
            if case .unknown = c.kind, buckets[c.kind] == nil { unknownOrder.append(c.kind) }
            buckets[c.kind, default: []].append(c)
        }
        groups = (CandidateKind.known + unknownOrder).map { kind in
            KindGroup(kind: kind, candidates: (buckets[kind] ?? []).sorted(by: PlanOverview.listOrder))
        }
    }

    static func listOrder(_ a: Candidate, _ b: Candidate) -> Bool {
        if a.verdict.isSafe != b.verdict.isSafe { return a.verdict.isSafe }
        if a.bytes != b.bytes { return a.bytes > b.bytes }
        return a.path < b.path
    }

    public func group(for kind: CandidateKind) -> KindGroup? { groups.first { $0.kind == kind } }

    public var reclaimableBytes: Int64 { groups.reduce(0) { $0 + $1.reclaimableBytes } }
    public var safeCount: Int { groups.reduce(0) { $0 + $1.safeCount } }
    public var candidateCount: Int { groups.reduce(0) { $0 + $1.count } }

    /// The largest safe candidates across all kinds.
    public func topSafe(limit: Int) -> [Candidate] {
        Array(groups.flatMap(\.candidates).filter(\.verdict.isSafe).sorted(by: PlanOverview.listOrder).prefix(limit))
    }

    /// Reclaimable bytes per kind, for charts; empty kinds are left out.
    public var slices: [KindSlice] {
        groups.filter { $0.reclaimableBytes > 0 }.map { KindSlice(kind: $0.kind, bytes: $0.reclaimableBytes) }
    }
}

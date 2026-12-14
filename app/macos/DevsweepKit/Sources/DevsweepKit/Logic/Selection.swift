import Foundation

/// Which candidates the user picked for cleaning. Only `safe` candidates are selectable.
public struct Selection: Equatable, Sendable {
    public enum GroupState: Equatable, Sendable { case none, some, all, unavailable }

    public private(set) var ids: Set<String> = []

    public init() {}

    public static func isSelectable(_ candidate: Candidate) -> Bool { candidate.verdict.isSafe }

    public func contains(_ candidate: Candidate) -> Bool { ids.contains(candidate.id) }

    public mutating func toggle(_ candidate: Candidate) {
        set(candidate, selected: !contains(candidate))
    }

    public mutating func set(_ candidate: Candidate, selected: Bool) {
        guard Self.isSelectable(candidate) else { return }
        if selected { ids.insert(candidate.id) } else { ids.remove(candidate.id) }
    }

    public mutating func selectAll(_ candidates: [Candidate]) {
        for c in candidates { set(c, selected: true) }
    }

    public mutating func deselectAll(_ candidates: [Candidate]) {
        for c in candidates { ids.remove(c.id) }
    }

    public mutating func clear() { ids.removeAll() }

    /// Drops IDs that are gone from `plan` or are no longer safe in it.
    public mutating func reconcile(with plan: Plan) {
        let stillSafe = Set(plan.candidates.filter(Self.isSelectable).map(\.id))
        ids.formIntersection(stillSafe)
    }

    /// Selected candidates, in plan order.
    public func candidates(in plan: Plan) -> [Candidate] {
        plan.candidates.filter { ids.contains($0.id) && Self.isSelectable($0) }
    }

    public func bytes(in plan: Plan) -> Int64 { candidates(in: plan).reduce(0) { $0 + $1.bytes } }

    public func state(of candidates: [Candidate]) -> GroupState {
        let selectable = candidates.filter(Self.isSelectable)
        if selectable.isEmpty { return .unavailable }
        let picked = selectable.filter(contains).count
        if picked == 0 { return .none }
        return picked == selectable.count ? .all : .some
    }
}

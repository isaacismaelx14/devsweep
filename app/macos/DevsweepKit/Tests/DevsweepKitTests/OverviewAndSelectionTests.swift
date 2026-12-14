import Foundation
import Testing
@testable import DevsweepKit

@Suite("Plan overview")
struct OverviewTests {
    @Test("groups every known kind in contract order, even when empty")
    func groupsKnownKinds() throws {
        let overview = PlanOverview(plan: try Fixtures.plan())
        #expect(overview.groups.map(\.kind) == CandidateKind.known)
        let empty = PlanOverview(plan: try Fixtures.plan("plan-empty.json"))
        #expect(empty.groups.map(\.kind) == CandidateKind.known)
        #expect(empty.groups.allSatisfy { $0.candidates.isEmpty })
    }

    @Test("unknown kinds get their own group after the known ones")
    func unknownKindGroup() throws {
        let overview = PlanOverview(plan: try Fixtures.plan("future/plan-unknown-fields.json"))
        #expect(overview.groups.last?.kind == .unknown("docker_image"))
        #expect(overview.groups.last?.reclaimableBytes == 0)
    }

    @Test("totals count only safe candidates and agree with the CLI")
    func totals() throws {
        let p = try Fixtures.plan()
        let overview = PlanOverview(plan: p)
        #expect(overview.reclaimableBytes == p.totals.reclaimableBytes)
        for group in overview.groups {
            #expect(group.reclaimableBytes == p.totals.bytes(for: group.kind))
        }
        let worktrees = try #require(overview.group(for: .worktree))
        #expect(worktrees.count == 9)
        #expect(worktrees.safeCount == 5)
    }

    @Test("candidates within a group: safe first, then largest")
    func ordering() {
        let p = plan([
            candidate(id: "a", bytes: 10, verdict: .keep),
            candidate(id: "b", bytes: 5, verdict: .safe),
            candidate(id: "c", bytes: 50, verdict: .safe),
            candidate(id: "d", bytes: 99, verdict: .needsReview),
        ])
        #expect(PlanOverview(plan: p).group(for: .nodeModules)?.candidates.map(\.id) == ["c", "b", "d", "a"])
    }

    @Test("top safe candidates are the largest safe ones")
    func topSafe() throws {
        let overview = PlanOverview(plan: try Fixtures.plan())
        let top = overview.topSafe(limit: 3)
        #expect(top.count == 3)
        #expect(top.allSatisfy { $0.verdict == .safe })
        #expect(top.map(\.bytes) == top.map(\.bytes).sorted(by: >))
    }

    @Test("chart slices are the non-empty safe kinds")
    func slices() throws {
        let overview = PlanOverview(plan: try Fixtures.plan())
        #expect(overview.slices.allSatisfy { $0.bytes > 0 })
        #expect(overview.slices.map(\.kind).contains(.pnpmStore) == false)
        #expect(overview.slices.reduce(0) { $0 + $1.bytes } == overview.reclaimableBytes)
    }
}

@Suite("Selection")
struct SelectionTests {
    @Test("only safe candidates can be selected")
    func onlySafe() {
        var s = Selection()
        s.toggle(candidate(id: "k", verdict: .keep))
        s.toggle(candidate(id: "r", verdict: .needsReview))
        s.toggle(candidate(id: "u", verdict: .unknown("quarantine")))
        #expect(s.ids.isEmpty)
        s.toggle(candidate(id: "s", verdict: .safe))
        #expect(s.ids == ["s"])
        s.toggle(candidate(id: "s", verdict: .safe))
        #expect(s.ids.isEmpty)
    }

    @Test("select all picks only safe candidates")
    func selectAll() {
        var s = Selection()
        s.selectAll([candidate(id: "a"), candidate(id: "b", verdict: .keep), candidate(id: "c")])
        #expect(s.ids == ["a", "c"])
        s.deselectAll([candidate(id: "a")])
        #expect(s.ids == ["c"])
    }

    @Test("bytes and candidates resolve against the plan in plan order")
    func resolve() {
        let p = plan([candidate(id: "a", bytes: 100), candidate(id: "b", bytes: 20), candidate(id: "c", bytes: 3)])
        var s = Selection()
        s.toggle(p.candidates[2])
        s.toggle(p.candidates[0])
        #expect(s.bytes(in: p) == 103)
        #expect(s.candidates(in: p).map(\.id) == ["a", "c"])
    }

    @Test("reconciling with a fresh plan drops vanished or no-longer-safe items")
    func reconcile() {
        var s = Selection()
        s.selectAll([candidate(id: "a"), candidate(id: "b"), candidate(id: "c")])
        s.reconcile(with: plan([candidate(id: "a"), candidate(id: "b", verdict: .keep)]))
        #expect(s.ids == ["a"])
    }

    @Test("selection state of a group")
    func groupState() {
        let group = [candidate(id: "a"), candidate(id: "b"), candidate(id: "k", verdict: .keep)]
        var s = Selection()
        #expect(s.state(of: group) == .none)
        s.toggle(group[0])
        #expect(s.state(of: group) == .some)
        s.toggle(group[1])
        #expect(s.state(of: group) == .all)
        #expect(s.state(of: [candidate(id: "k", verdict: .keep)]) == .unavailable)
    }
}

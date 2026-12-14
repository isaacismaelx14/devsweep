import Foundation
import Testing
@testable import DevsweepKit

@MainActor
@Suite("Sweep store")
struct SweepStoreTests {
    let now = Date(timeIntervalSince1970: 1_900_000_000)

    private func makeStore(_ engine: StubEngine) throws -> (SweepStore, PlanStore) {
        let files = PlanStore(directory: try temporaryDirectory())
        return (SweepStore(engine: engine, planStore: files, now: { [now] in now }), files)
    }

    @Test("a scan publishes the plan, writes the exact bytes for apply, and stamps the time")
    func scan() async throws {
        let engine = StubEngine(scanResult: .success(try report()))
        let (store, files) = try makeStore(engine)
        await store.scan(ScanOptions(roots: ["/r"], minIdleDays: 5))
        #expect(engine.scanCalls == [ScanOptions(roots: ["/r"], minIdleDays: 5)])
        #expect(store.plan == (try Fixtures.plan()))
        #expect(store.overview?.reclaimableBytes == store.plan?.totals.reclaimableBytes)
        #expect(store.lastScan == now)
        #expect(store.scanState == .idle)
        #expect(try Data(contentsOf: files.planURL) == (try Fixtures.data("plan.json")))
        #expect(!store.needsFullDiskAccess)
    }

    @Test("exit 3 keeps the partial plan and asks for Full Disk Access")
    func permission() async throws {
        let engine = StubEngine(scanResult: .success(try report("plan-permission-denied.json", status: .permissionDenied)))
        let (store, _) = try makeStore(engine)
        await store.scan(.default)
        #expect(store.needsFullDiskAccess)
        #expect(store.plan != nil)
    }

    @Test("a failed scan keeps the previous plan and reports the error")
    func failureKeepsPlan() async throws {
        let engine = StubEngine(scanResult: .success(try report()))
        let (store, _) = try makeStore(engine)
        await store.scan(.default)
        engine.scanResult = .failure(.unexpectedExit(code: 9, stderr: "boom"))
        await store.scan(.default)
        #expect(store.plan != nil)
        guard case .failed(let message) = store.scanState else { Issue.record("not failed"); return }
        #expect(message.contains("exit 9"))
    }

    @Test("a cached plan is loaded from disk with its file date")
    func cache() async throws {
        let engine = StubEngine(scanResult: .success(try report()))
        let (store, files) = try makeStore(engine)
        await store.scan(.default)
        let reloaded = SweepStore(engine: engine, planStore: files)
        reloaded.loadCached()
        #expect(reloaded.plan == store.plan)
        #expect(reloaded.lastScan != nil)
    }

    @Test("selection survives a rescan only for still-safe candidates")
    func selectionReconciled() async throws {
        let engine = StubEngine(scanResult: .success(try report()))
        let (store, _) = try makeStore(engine)
        await store.scan(.default)
        let safe = try #require(store.plan?.candidates.first { $0.verdict.isSafe })
        store.selection.toggle(safe)
        store.selection.toggle(candidate(id: "gone"))
        await store.scan(.default)
        #expect(store.selection.ids == [safe.id])
    }

    @Test("after a real clean, removed candidates leave the plan and the selection")
    func didClean() async throws {
        let engine = StubEngine(scanResult: .success(try report()))
        let (store, _) = try makeStore(engine)
        await store.scan(.default)
        let safe = try #require(store.plan?.candidates.first { $0.verdict.isSafe })
        store.selection.toggle(safe)
        var progress = ApplyProgress()
        progress.reduce(.start(total: 1, dryRun: false))
        progress.reduce(outcome(safe, .removed))
        progress.reduce(done(false, removed: 1, freed: safe.bytes))
        store.didClean(progress)
        #expect(store.plan?.candidate(id: safe.id) == nil)
        #expect(store.selection.ids.isEmpty)
        #expect(store.overview?.reclaimableBytes == (try Fixtures.plan()).totals.reclaimableBytes - safe.bytes)
    }

    @Test("a dry-run progress never changes the plan")
    func dryRunDoesNotClean() async throws {
        let engine = StubEngine(scanResult: .success(try report()))
        let (store, _) = try makeStore(engine)
        await store.scan(.default)
        let safe = try #require(store.plan?.candidates.first { $0.verdict.isSafe })
        var progress = ApplyProgress()
        progress.reduce(.start(total: 1, dryRun: true))
        progress.reduce(outcome(safe, .wouldRemove))
        store.didClean(progress)
        #expect(store.plan?.candidate(id: safe.id) != nil)
    }
}

@Suite("Background schedule and notifications")
struct ScheduleTests {
    let now = Date(timeIntervalSince1970: 1_900_000_000)

    @Test("off is never due")
    func off() {
        #expect(!ScanInterval.off.isDue(lastScan: nil, now: now))
    }

    @Test("due when never scanned or after the interval")
    func due() {
        #expect(ScanInterval.daily.isDue(lastScan: nil, now: now))
        #expect(!ScanInterval.daily.isDue(lastScan: now.addingTimeInterval(-3_600), now: now))
        #expect(ScanInterval.daily.isDue(lastScan: now.addingTimeInterval(-86_400), now: now))
        #expect(!ScanInterval.weekly.isDue(lastScan: now.addingTimeInterval(-86_400 * 6), now: now))
        #expect(ScanInterval.weekly.isDue(lastScan: now.addingTimeInterval(-86_400 * 7), now: now))
    }

    @Test("background scans notify only above the threshold")
    func backgroundNotification() throws {
        let overview = PlanOverview(plan: try Fixtures.plan())
        let note = try #require(NotificationText.backgroundScan(overview))
        #expect(note.title == "10.4 GB reclaimable")
        #expect(note.body == "21 safe items across your projects. Review them in Devsweep; nothing is cleaned automatically.")
        #expect(NotificationText.backgroundScan(PlanOverview(plan: try Fixtures.plan("plan-empty.json"))) == nil)
    }

    @Test("clean finished notification summarises the run")
    func cleanNotification() throws {
        var progress = ApplyProgress()
        for e in try Fixtures.events("apply-mixed.ndjson") { progress.reduce(e) }
        let note = NotificationText.cleanFinished(progress)
        #expect(note.title == "Freed 1.8 GB")
        #expect(note.body == "1 cleaned, 3 skipped, 1 failed.")
    }
}

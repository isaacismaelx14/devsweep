import Foundation
import Observation

/// Where the last plan lives. `apply` re-reads the plan from this file, so it holds
/// the scan output byte for byte.
public struct PlanStore: Sendable {
    public let directory: URL

    public init(directory: URL) {
        self.directory = directory
    }

    public var planURL: URL { directory.appending(path: "plan.json") }

    public func save(_ data: Data) throws {
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try data.write(to: planURL, options: .atomic)
    }

    public func load() -> (data: Data, savedAt: Date)? {
        guard let data = try? Data(contentsOf: planURL) else { return nil }
        let date = (try? FileManager.default.attributesOfItem(atPath: planURL.path)[.modificationDate] as? Date) ?? Date()
        return (data, date)
    }
}

/// App state shared by the menu bar panel and the main window.
@MainActor
@Observable
public final class SweepStore {
    public enum ScanState: Equatable, Sendable {
        case idle
        case scanning
        case failed(String)
    }

    public private(set) var plan: Plan?
    public private(set) var overview: PlanOverview?
    public private(set) var lastScan: Date?
    public private(set) var scanState: ScanState = .idle
    public private(set) var needsFullDiskAccess = false
    public var selection = Selection()

    public let engine: any CleanupEngine
    private let planStore: PlanStore
    private let now: () -> Date

    public init(engine: any CleanupEngine, planStore: PlanStore, now: @escaping () -> Date = Date.init) {
        self.engine = engine
        self.planStore = planStore
        self.now = now
    }

    public var planURL: URL { planStore.planURL }
    public var isScanning: Bool { scanState == .scanning }

    public func loadCached() {
        guard let cached = planStore.load(), let plan = try? Plan.decode(from: cached.data) else { return }
        publish(plan)
        lastScan = cached.savedAt
        needsFullDiskAccess = plan.hasPermissionErrors
    }

    public func scan(_ options: ScanOptions) async {
        guard scanState != .scanning else { return }
        scanState = .scanning
        do {
            let report = try await engine.scan(options)
            try planStore.save(report.rawJSON)
            publish(report.plan)
            lastScan = now()
            needsFullDiskAccess = report.exitStatus == .permissionDenied || report.plan.hasPermissionErrors
            scanState = .idle
        } catch is CancellationError {
            scanState = .idle
        } catch {
            scanState = .failed(error.localizedDescription)
        }
    }

    /// Reflects a finished real run in memory: removed candidates disappear at once.
    /// The plan file is left as the CLI wrote it; the next scan replaces it.
    public func didClean(_ progress: ApplyProgress) {
        guard !progress.dryRun, var plan else { return }
        let removed = Set(progress.items.filter { $0.status == .removed }.map(\.id))
        guard !removed.isEmpty else { return }
        plan.candidates.removeAll { removed.contains($0.id) }
        publish(plan)
    }

    public func makeCleanFlow() -> CleanFlowModel? {
        guard let plan else { return nil }
        let picked = selection.candidates(in: plan)
        guard !picked.isEmpty else { return nil }
        return CleanFlowModel(engine: engine, planURL: planURL, candidates: picked)
    }

    private func publish(_ plan: Plan) {
        self.plan = plan
        overview = PlanOverview(plan: plan)
        selection.reconcile(with: plan)
    }
}

import AppKit
import DevsweepKit
import Observation
import ServiceManagement
import SwiftUI

/// How the app was launched. `--demo` or `DEVSWEEP_DEMO=1` swaps the real engine
/// for fixtures; nothing on disk is ever touched in demo mode.
struct LaunchMode {
    let isDemo: Bool
    let demoPlan: String
    /// Demo only: a preset state for screenshots (`--scene overview|worktrees|pnpm|clean|cleaned|panel`).
    let scene: DemoScene?

    static let current: LaunchMode = {
        let env = ProcessInfo.processInfo.environment
        let args = CommandLine.arguments
        let demo = args.contains("--demo") || env["DEVSWEEP_DEMO"] == "1"
        var scene: DemoScene?
        if demo, let i = args.firstIndex(of: "--scene"), i + 1 < args.count {
            scene = DemoScene(rawValue: args[i + 1])
        }
        return LaunchMode(isDemo: demo, demoPlan: env["DEVSWEEP_DEMO_PLAN"] ?? "plan.json", scene: scene)
    }()
}

/// Preset demo states, so screenshots are reproducible without driving the UI.
/// Never available outside demo mode, where the engine is fixtures only.
enum DemoScene: String {
    case overview, worktrees, pnpm, clean, cleaned
    /// Hosts the menu bar panel's view in a plain window, because a MenuBarExtra
    /// cannot be opened programmatically.
    case panel
    /// Opens Settings on top of the overview.
    case settings
}

enum SidebarItem: Hashable {
    case overview
    case kind(CandidateKind)
}

@MainActor
@Observable
final class AppModel {
    let mode: LaunchMode
    let store: SweepStore
    let settings: AppSettings
    let notifier = Notifier()
    let updates: UpdateController

    var sidebar: SidebarItem? = .overview
    var inspectedID: Candidate.ID?
    var showInspector = false
    var cleanFlow: CleanFlowModel?

    private var scheduler: NSBackgroundActivityScheduler?

    init(mode: LaunchMode = .current) {
        self.mode = mode
        settings = AppSettings(isDemo: mode.isDemo)

        let engine: any CleanupEngine
        let planDirectory: URL
        if mode.isDemo {
            Display.home = "/Users/demo"
            // Screenshot aid: `--appearance light|dark` pins the look regardless of the system setting.
            if let i = CommandLine.arguments.firstIndex(of: "--appearance"), i + 1 < CommandLine.arguments.count {
                NSApp.appearance = NSAppearance(named: CommandLine.arguments[i + 1] == "light" ? .aqua : .darkAqua)
            }
            let fixtures = Bundle.main.resourceURL?.appending(path: "Fixtures") ?? URL(fileURLWithPath: "contract/fixtures")
            engine = DemoEngine(fixtures: fixtures, planName: mode.demoPlan)
            planDirectory = FileManager.default.temporaryDirectory.appending(path: "DevsweepDemo-\(ProcessInfo.processInfo.processIdentifier)")
        } else {
            // The helper must stay inside the bundle and be launched by this process:
            // that is how it inherits the app's Full Disk Access grant.
            engine = CLIEngine(executableURL: Bundle.main.bundleURL.appending(path: "Contents/Helpers/devsweep"))
            planDirectory = URL.applicationSupportDirectory.appending(path: "Devsweep")
        }
        store = SweepStore(engine: engine, planStore: PlanStore(directory: planDirectory))
        // Demo mode never reaches the network, so it gets the updater that does nothing.
        updates = UpdateController(updater: mode.isDemo ? NoUpdater() : SparkleUpdater())

        if !mode.isDemo { store.loadCached() }
        if let scene = mode.scene {
            Task { await prepare(scene) }
        } else if store.plan == nil {
            scan()
        }
        rescheduleBackgroundScans()
    }

    private func prepare(_ scene: DemoScene) async {
        precondition(mode.isDemo, "demo scenes run only against the demo engine")
        await store.scan(settings.scanOptions)
        defer { NSApp.activate() }
        guard let plan = store.plan else { return }
        switch scene {
        case .panel:
            break
        case .overview, .settings:
            sidebar = .overview
            if let first = plan.candidates.first(where: { $0.verdict.isSafe && $0.kind == .worktree }) {
                store.selection.toggle(first)
            }
        case .worktrees:
            sidebar = .kind(.worktree)
            let worktrees = plan.candidates.filter { $0.kind == .worktree && $0.verdict.isSafe }
            store.selection.selectAll(Array(worktrees.prefix(3)))
            inspectedID = worktrees.first?.id
            showInspector = true
        case .pnpm:
            sidebar = .kind(.pnpmStore)
            inspectedID = plan.candidates.first { $0.path.hasSuffix("/store/v10") }?.id
            showInspector = true
        case .clean, .cleaned:
            sidebar = .overview
            let picks = plan.candidates.filter {
                $0.verdict.isSafe && ($0.path.hasSuffix("/captions/node_modules") || $0.path.hasSuffix("/cr-1137")
                    || $0.path.hasSuffix("/store/v10") || $0.path.hasSuffix("/v22.13.1") || $0.path.hasSuffix("/.cache/uv")
                    || $0.path.hasSuffix("/.npm/_cacache"))
            }
            store.selection.selectAll(picks)
            beginClean()
            if scene == .cleaned, let flow = cleanFlow {
                await flow.preview()
                // The sheet may have started the preview first; wait for it to land.
                while flow.stage == .ready || flow.stage == .previewing {
                    try? await Task.sleep(for: .milliseconds(100))
                }
                try? await Task.sleep(for: .seconds(1))
                await flow.confirm()
            }
        }
    }

    var inspected: Candidate? {
        guard let inspectedID else { return nil }
        return store.plan?.candidate(id: inspectedID)
    }

    func scan() {
        Task { await store.scan(settings.scanOptions) }
    }

    func beginClean() {
        cleanFlow = store.makeCleanFlow()
    }

    /// Called when the clean sheet closes after a real run.
    func finishClean(_ flow: CleanFlowModel) {
        cleanFlow = nil
        guard flow.stage == .finished else { return }
        store.didClean(flow.run)
        if !NSApp.isActive || NSApp.keyWindow == nil {
            notifier.post(NotificationText.cleanFinished(flow.run))
        }
        // The plan file is stale after a real run; refresh it. Demo plans are fixed.
        if !mode.isDemo { scan() }
    }

    func openFullDiskAccessSettings() {
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles") {
            NSWorkspace.shared.open(url)
        }
    }

    func reveal(_ candidate: Candidate) {
        NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: candidate.path)])
    }

    func copyPath(_ candidate: Candidate) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(candidate.path, forType: .string)
    }

    // MARK: Background scans (scan + notify only, never clean)

    func rescheduleBackgroundScans() {
        scheduler?.invalidate()
        scheduler = nil
        guard !mode.isDemo, let interval = settings.scanInterval.seconds else { return }
        notifier.requestAuthorization()
        let activity = NSBackgroundActivityScheduler(identifier: "dev.isaacmartinez.devsweep.background-scan")
        activity.repeats = true
        activity.interval = min(interval, 3_600 * 6)
        activity.tolerance = 600
        activity.qualityOfService = .utility
        activity.schedule { [weak self] completion in
            Task { @MainActor in
                await self?.backgroundScanIfDue()
                completion(.finished)
            }
        }
        scheduler = activity
    }

    private func backgroundScanIfDue() async {
        guard settings.scanInterval.isDue(lastScan: store.lastScan, now: Date()) else { return }
        await store.scan(settings.scanOptions)
        if let overview = store.overview, let text = NotificationText.backgroundScan(overview) {
            notifier.post(text)
        }
    }
}

/// User preferences. Demo mode uses its own defaults domain and never registers a login item.
@MainActor
@Observable
final class AppSettings {
    private let defaults: UserDefaults
    let isDemo: Bool

    var roots: [String] { didSet { defaults.set(roots, forKey: "roots") } }
    var minIdleDays: Int { didSet { defaults.set(minIdleDays, forKey: "minIdleDays") } }
    var scanInterval: ScanInterval { didSet { defaults.set(scanInterval.rawValue, forKey: "scanInterval") } }
    private(set) var launchAtLogin: Bool
    var launchAtLoginError: String?

    init(isDemo: Bool) {
        self.isDemo = isDemo
        defaults = isDemo ? (UserDefaults(suiteName: "dev.isaacmartinez.devsweep.demo") ?? .standard) : .standard
        roots = defaults.stringArray(forKey: "roots") ?? ["~/Development"]
        minIdleDays = defaults.object(forKey: "minIdleDays") as? Int ?? 3
        scanInterval = ScanInterval(rawValue: defaults.string(forKey: "scanInterval") ?? "") ?? .off
        launchAtLogin = isDemo ? false : SMAppService.mainApp.status == .enabled
    }

    var scanOptions: ScanOptions {
        let home = NSHomeDirectory()
        let expanded = roots.map { $0 == "~" ? home : ($0.hasPrefix("~/") ? home + $0.dropFirst(1) : $0) }
        return ScanOptions(roots: expanded, minIdleDays: minIdleDays)
    }

    func setLaunchAtLogin(_ enabled: Bool) {
        launchAtLoginError = nil
        guard !isDemo else {
            launchAtLogin = enabled
            return
        }
        do {
            if enabled { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
        } catch {
            launchAtLoginError = error.localizedDescription
        }
        launchAtLogin = SMAppService.mainApp.status == .enabled
    }
}

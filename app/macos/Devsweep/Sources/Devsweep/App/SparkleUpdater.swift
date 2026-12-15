import AppKit
import DevsweepKit
import Sparkle

/// The real updater: Sparkle, reading the appcast named by SUFeedURL in Info.plist.
///
/// It does not set SUEnableAutomaticChecks, so Sparkle asks the user for permission
/// before its first scheduled check (on the second launch). Nothing is requested
/// from the network before that, except when the user chooses Check for Updates.
@MainActor
final class SparkleUpdater: NSObject, AppUpdating, @MainActor SPUStandardUserDriverDelegate {
    var onChange: (@MainActor () -> Void)?

    private var controller: SPUStandardUpdaterController?
    private var observations: [NSKeyValueObservation] = []

    var canCheckForUpdates: Bool { controller?.updater.canCheckForUpdates ?? false }

    var automaticallyChecksForUpdates: Bool {
        get { controller?.updater.automaticallyChecksForUpdates ?? false }
        set { controller?.updater.automaticallyChecksForUpdates = newValue }
    }

    override init() {
        super.init()
        // `swift run` has no app bundle, and a build made before the Sparkle key pair
        // exists has no SUPublicEDKey; either way there is nothing to verify updates
        // against, so the updater stays unavailable instead of failing at launch.
        guard Bundle.main.bundleURL.pathExtension == "app",
              let key = Bundle.main.object(forInfoDictionaryKey: "SUPublicEDKey") as? String, !key.isEmpty
        else { return }
        let controller = SPUStandardUpdaterController(startingUpdater: true, updaterDelegate: nil, userDriverDelegate: self)
        self.controller = controller
        let updater = controller.updater
        observations = [
            updater.observe(\.canCheckForUpdates, options: [.new]) { [weak self] _, _ in
                Task { @MainActor in self?.onChange?() }
            },
            updater.observe(\.automaticallyChecksForUpdates, options: [.new]) { [weak self] _, _ in
                Task { @MainActor in self?.onChange?() }
            },
        ]
    }

    func checkForUpdates() {
        // A menu bar app is never frontmost on its own; bring Sparkle's window up.
        NSApp.activate()
        controller?.checkForUpdates(nil)
    }

    // MARK: SPUStandardUserDriverDelegate

    /// Devsweep lives in the menu bar, so a scheduled update has no window to
    /// appear in. Opting in lets Sparkle show it without stealing focus.
    var supportsGentleScheduledUpdateReminders: Bool { true }

    func standardUserDriverWillHandleShowingUpdate(_ handleShowingUpdate: Bool, forUpdate update: SUAppcastItem, state: SPUUserUpdateState) {
        if handleShowingUpdate { NSApp.activate() }
    }
}

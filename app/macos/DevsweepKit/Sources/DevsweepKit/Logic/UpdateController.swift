import Observation

/// What the app needs from an updater. The real one wraps Sparkle in the app
/// target; demo mode and tests use `NoUpdater`, so nothing here touches the network.
@MainActor
public protocol AppUpdating: AnyObject {
    /// False while a check is running, or when updating is not available.
    var canCheckForUpdates: Bool { get }
    var automaticallyChecksForUpdates: Bool { get set }
    /// Called when either property changes on the updater's side.
    var onChange: (@MainActor () -> Void)? { get set }
    func checkForUpdates()
}

/// An updater that never checks. Used by demo mode and by tests.
@MainActor
public final class NoUpdater: AppUpdating {
    public let canCheckForUpdates = false
    public var automaticallyChecksForUpdates = false
    public var onChange: (@MainActor () -> Void)?

    public init() {}

    public func checkForUpdates() {}
}

/// The view-model for update commands and the settings toggle. It mirrors the
/// updater's state and writes the toggle through, without echoing it back.
@MainActor
@Observable
public final class UpdateController {
    public private(set) var canCheck: Bool
    public var automaticChecks: Bool {
        didSet {
            guard automaticChecks != updater.automaticallyChecksForUpdates else { return }
            updater.automaticallyChecksForUpdates = automaticChecks
        }
    }

    @ObservationIgnored private let updater: any AppUpdating

    public init(updater: any AppUpdating) {
        self.updater = updater
        canCheck = updater.canCheckForUpdates
        automaticChecks = updater.automaticallyChecksForUpdates
        updater.onChange = { [weak self] in self?.refresh() }
    }

    public func checkNow() {
        guard updater.canCheckForUpdates else { return }
        updater.checkForUpdates()
    }

    private func refresh() {
        canCheck = updater.canCheckForUpdates
        if automaticChecks != updater.automaticallyChecksForUpdates {
            automaticChecks = updater.automaticallyChecksForUpdates
        }
    }
}

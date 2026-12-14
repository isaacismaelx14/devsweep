import OSLog
import SwiftUI

extension AppModel {
    /// The app has exactly one model. Scenes inject it, and this is the fallback
    /// for any host that does not inherit the scene's environment.
    static let shared = AppModel()
}

private struct InjectedAppModelKey: EnvironmentKey {
    static let defaultValue: AppModel? = nil
}

extension EnvironmentValues {
    fileprivate var injectedAppModel: AppModel? {
        get { self[InjectedAppModelKey.self] }
        set { self[InjectedAppModelKey.self] = newValue }
    }
}

extension View {
    /// The single way to put the model into a view tree: every scene root and
    /// every detached presentation (sheets, panels) goes through this.
    func appEnvironment(_ model: AppModel) -> some View {
        environment(\.injectedAppModel, model)
    }
}

/// Reads the app model from the environment without trapping when a host
/// (toolbar item, table cell, menu bar panel, sheet) did not inherit it.
///
/// `@Environment(AppModel.self)` crashes the whole app in that case. This
/// falls back to `AppModel.shared`, the same instance the scenes inject, and
/// logs the declaration site so a missing injection is still visible.
@MainActor
@propertyWrapper
struct AppModelEnvironment: DynamicProperty {
    @Environment(\.injectedAppModel) private var injected
    private let site: String

    init(file: StaticString = #fileID, line: UInt = #line) {
        site = "\(file):\(line)"
    }

    var wrappedValue: AppModel {
        if let injected { return injected }
        Self.reportMissing(at: site)
        return .shared
    }

    private static var reported: Set<String> = []
    private static let log = Logger(subsystem: "dev.isaacmartinez.devsweep", category: "environment")

    private static func reportMissing(at site: String) {
        guard reported.insert(site).inserted else { return }
        log.fault("AppModel missing from environment at \(site, privacy: .public)")
        FileHandle.standardError.write(Data("devsweep: AppModel missing from environment at \(site)\n".utf8))
    }
}

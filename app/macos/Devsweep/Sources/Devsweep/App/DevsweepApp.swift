import AppKit
import DevsweepKit
import SwiftUI

@main
struct DevsweepApp: App {
    @State private var model = AppModel.shared

    var body: some Scene {
        MenuBarExtra {
            MenuBarPanel()
                .appEnvironment(model)
        } label: {
            MenuBarLabel(isScanning: model.store.isScanning, windowAtLaunch: windowAtLaunch, opensSettings: model.mode.scene == .settings)
        }
        .menuBarExtraStyle(.window)

        Window("Devsweep", id: WindowID.main) {
            MainWindow()
                .appEnvironment(model)
        }
        .defaultSize(width: 1240, height: 780)
        .windowToolbarStyle(.unified)
        .commands {
            CommandGroup(after: .appInfo) {
                Button("Check for Updates…") { model.updates.checkNow() }
                    .disabled(!model.updates.canCheck)
            }
            CommandGroup(after: .newItem) {
                Button("Scan Now") { model.scan() }
                    .keyboardShortcut("r")
                    .disabled(model.store.isScanning)
            }
        }

        // Demo screenshots only: the panel's view in a plain glass window.
        Window("Panel Preview", id: WindowID.panelPreview) {
            MenuBarPanel()
                .appEnvironment(model)
                .glassEffect(.regular, in: .rect(cornerRadius: 22, style: .continuous))
                // A plain window never becomes key; render it the way the real
                // panel looks while open.
                .environment(\.controlActiveState, .key)
        }
        .windowStyle(.plain)
        .windowResizability(.contentSize)
        .defaultLaunchBehavior(.suppressed)
        .commandsRemoved()

        Settings {
            SettingsView()
                .appEnvironment(model)
        }
    }
}

enum WindowID {
    static let main = "main"
    static let panelPreview = "panel-preview"
}

extension DevsweepApp {
    private var windowAtLaunch: String? {
        switch model.mode.scene {
        case nil: nil
        case .panel?: WindowID.panelPreview
        default: WindowID.main
        }
    }
}

private struct MenuBarLabel: View {
    let isScanning: Bool
    let windowAtLaunch: String?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    let opensSettings: Bool

    var body: some View {
        Image(systemName: "wind")
            .symbolEffect(.variableColor.iterative, options: .repeating, isActive: isScanning && !reduceMotion)
            .accessibilityLabel(isScanning ? "Devsweep, scanning" : "Devsweep")
            // The label is the only view alive at launch; demo scenes open the window from here.
            .task {
                if let windowAtLaunch {
                    openWindow(id: windowAtLaunch)
                    if opensSettings { openSettings() }
                    NSApp.activate()
                }
            }
    }
}

import AppKit
import DevsweepKit
import SwiftUI

struct SettingsView: View {
    @AppModelEnvironment private var model
    @State private var selectedRoot: String?

    var body: some View {
        @Bindable var settings = model.settings
        @Bindable var updates = model.updates
        Form {
            Section {
                List(selection: $selectedRoot) {
                    ForEach(settings.roots, id: \.self) { root in
                        Label(root, systemImage: "folder.fill")
                            .tag(root)
                    }
                }
                .frame(minHeight: 90)
                HStack {
                    Button("Add Folder…", systemImage: "plus") { addRoot() }
                        .secondaryActionStyle()
                    Button("Remove", systemImage: "minus") {
                        settings.roots.removeAll { $0 == selectedRoot }
                        selectedRoot = nil
                    }
                    .secondaryActionStyle()
                    .disabled(selectedRoot == nil || settings.roots.count <= 1)
                }
                .controlSize(.small)
                Stepper(value: $settings.minIdleDays, in: 0...90) {
                    LabeledContent("Worktree idle days", value: "\(settings.minIdleDays)")
                }
            } header: {
                Text("Scanning")
            } footer: {
                Text("A worktree must be idle this long before devsweep calls it safe. Scanning only reads.")
            }

            Section {
                Picker("Background scan", selection: $settings.scanInterval) {
                    ForEach(ScanInterval.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.segmented)
                .onChange(of: settings.scanInterval) { model.rescheduleBackgroundScans() }
            } header: {
                Text("Background")
            } footer: {
                Text("Background scans only look and notify you when there is more than \(ByteCount.string(NotificationText.backgroundThreshold)) to reclaim. Cleaning always needs you.")
            }

            Section {
                Toggle("Automatically check for updates", isOn: $updates.automaticChecks)
                    .disabled(!updates.canCheck)
                Button("Check for Updates…") { updates.checkNow() }
                    .secondaryActionStyle()
                    .disabled(!updates.canCheck)
            } header: {
                Text("Updates")
            } footer: {
                Text("Checking asks github.com for a small feed file. Nothing is sent about you or your files, and updates install only when you agree.")
            }

            Section("General") {
                Toggle("Launch at login", isOn: Binding(
                    get: { settings.launchAtLogin },
                    set: { settings.setLaunchAtLogin($0) }
                ))
                if let error = settings.launchAtLoginError {
                    Text(error).font(.caption).foregroundStyle(.red)
                }
                if model.mode.isDemo {
                    LabeledContent("Mode") { DemoBadge() }
                }
            }
        }
        .formStyle(.grouped)
        .frame(width: 460)
        .fixedSize(horizontal: false, vertical: true)
    }

    private func addRoot() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = "Add"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        let path = PathDisplay.abbreviate(url.path)
        if !model.settings.roots.contains(path) { model.settings.roots.append(path) }
    }
}

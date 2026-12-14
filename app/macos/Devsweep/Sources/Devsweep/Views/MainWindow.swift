import AppKit
import DevsweepKit
import SwiftUI

struct MainWindow: View {
    @AppModelEnvironment private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        @Bindable var model = model
        NavigationSplitView {
            Sidebar()
                .navigationSplitViewColumnWidth(min: 210, ideal: 230, max: 300)
        } detail: {
            Group {
                switch model.sidebar ?? .overview {
                case .overview: OverviewView()
                case .kind(let kind): KindDetailView(kind: kind)
                }
            }
            .frame(minWidth: 520, maxWidth: .infinity, maxHeight: .infinity)
        }
        .inspector(isPresented: $model.showInspector) {
            InspectorView()
                .inspectorColumnWidth(min: 280, ideal: 320, max: 420)
        }
        .toolbar { MainToolbar() }
        .navigationTitle(title)
        .navigationSubtitle(subtitle)
        .sheet(item: $model.cleanFlow) { flow in
            CleanSheet(flow: flow) { model.finishClean(flow) }
                .appEnvironment(model)
        }
        .onAppear { NSApp.setActivationPolicy(.regular) }
        .onDisappear { NSApp.setActivationPolicy(.accessory) }
        .animation(reduceMotion ? nil : .sweep, value: model.sidebar)
    }

    private var title: String {
        switch model.sidebar ?? .overview {
        case .overview: "Overview"
        case .kind(let kind): kind.displayName
        }
    }

    private var subtitle: String {
        guard let last = model.store.lastScan else { return model.store.isScanning ? "Scanning…" : "" }
        return model.store.isScanning ? "Scanning…" : "Scanned \(RelativeTime.string(from: last))"
    }
}

// MARK: Toolbar

private struct MainToolbar: ToolbarContent {
    @AppModelEnvironment private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some ToolbarContent {
        let store = model.store
        ToolbarItem(placement: .navigation) {
            Button {
                model.scan()
            } label: {
                Label("Scan", systemImage: "arrow.clockwise")
                    .symbolEffect(.rotate, options: .repeating, isActive: store.isScanning && !reduceMotion)
            }
            .disabled(store.isScanning)
            .help("Scan again (⌘R)")
        }
        if model.mode.isDemo {
            ToolbarItem(placement: .navigation) { DemoBadge() }
                .sharedBackgroundVisibility(.hidden)
        }
        ToolbarItem(placement: .primaryAction) {
            SelectionSummary()
        }
        .sharedBackgroundVisibility(.hidden)
        ToolbarItem(placement: .primaryAction) {
            Button {
                model.beginClean()
            } label: {
                Label("Clean Selected…", systemImage: "sparkles")
                    .labelStyle(.titleAndIcon)
            }
            .primaryActionStyle()
            .disabled(model.store.selection.ids.isEmpty || store.isScanning)
            .keyboardShortcut(.return, modifiers: .command)
            .help("Review and clean the selected items (⌘↩)")
        }
        ToolbarSpacer(.fixed, placement: .primaryAction)
        ToolbarItem(placement: .primaryAction) {
            Button {
                model.showInspector.toggle()
            } label: {
                Label("Inspector", systemImage: "sidebar.trailing")
            }
            .help("Show or hide the inspector")
        }
    }
}

private struct SelectionSummary: View {
    @AppModelEnvironment private var model

    var body: some View {
        let store = model.store
        let count = store.selection.ids.count
        let bytes = store.plan.map { store.selection.bytes(in: $0) } ?? 0
        VStack(alignment: .trailing, spacing: 0) {
            Text(count == 0 ? "Nothing selected" : "\(count) selected")
                .font(.caption)
                .foregroundStyle(.secondary)
            Text(ByteCount.string(bytes))
                .font(.headline.monospacedDigit())
                .contentTransition(.numericText(value: Double(bytes)))
                .animation(.sweep, value: bytes)
        }
        .padding(.horizontal, 6)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(count == 0 ? "Nothing selected" : "\(count) selected, \(ByteCount.string(bytes))")
    }
}

// MARK: Sidebar

private struct Sidebar: View {
    @AppModelEnvironment private var model

    var body: some View {
        @Bindable var model = model
        List(selection: $model.sidebar) {
            Label("Overview", systemImage: "square.grid.2x2.fill")
                .tag(SidebarItem.overview)
            if let overview = model.store.overview {
                Section("Kinds") {
                    ForEach(overview.groups) { group in
                        SidebarKindRow(group: group)
                            .tag(SidebarItem.kind(group.kind))
                    }
                }
                if !(model.store.plan?.errors.isEmpty ?? true) {
                    Section("Scan") {
                        Label("\(model.store.plan?.errors.count ?? 0) unreadable paths", systemImage: "exclamationmark.triangle")
                            .foregroundStyle(.secondary)
                            .font(.callout)
                            .help(model.store.plan?.errors.map { "\($0.kind.rawValue): \($0.path)" }.joined(separator: "\n") ?? "")
                    }
                }
            }
        }
        .listStyle(.sidebar)
    }
}

private struct SidebarKindRow: View {
    let group: KindGroup

    var body: some View {
        Label {
            VStack(alignment: .leading, spacing: 1) {
                Text(group.kind.displayName)
                Text(group.reclaimableBytes > 0 ? ByteCount.string(group.reclaimableBytes) : "\(group.count) found")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
        } icon: {
            Image(systemName: group.kind.symbol)
                .foregroundStyle(group.kind.color)
        }
        .badge(group.safeCount)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(group.kind.displayName), \(group.safeCount) safe of \(group.count), \(ByteCount.string(group.reclaimableBytes)) reclaimable")
    }
}

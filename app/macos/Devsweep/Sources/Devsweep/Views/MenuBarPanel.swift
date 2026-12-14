import AppKit
import DevsweepKit
import SwiftUI

struct MenuBarPanel: View {
    @AppModelEnvironment private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var store: SweepStore { model.store }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            header
            if let overview = store.overview {
                hero(overview)
                if store.needsFullDiskAccess {
                    PermissionCard(compact: true)
                }
                topCandidates(overview)
            } else {
                emptyState
            }
            if case .failed(let message) = store.scanState {
                Label(message, systemImage: "exclamationmark.octagon.fill")
                    .font(.caption)
                    .foregroundStyle(.red)
                    .lineLimit(3)
            }
            actions
            footer
        }
        .padding(16)
        .frame(width: 360)
        .animation(reduceMotion ? nil : .sweep, value: store.isScanning)
        .animation(reduceMotion ? nil : .sweep, value: store.overview)
    }

    // MARK: Sections

    private var header: some View {
        HStack(spacing: 10) {
            Image(systemName: "wind")
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(.white)
                .frame(width: 28, height: 28)
                .background(LinearGradient(colors: [.indigo, .teal], startPoint: .topLeading, endPoint: .bottomTrailing), in: .rect(cornerRadius: 8, style: .continuous))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 0) {
                HStack(spacing: 6) {
                    Text("Devsweep").font(.headline)
                    if model.mode.isDemo { DemoBadge() }
                }
                statusLine
            }
            Spacer()
            Button {
                openSettings()
                NSApp.activate()
            } label: {
                Image(systemName: "gearshape")
            }
            .secondaryActionStyle()
            .buttonBorderShape(.circle)
            .controlSize(.small)
            .help("Settings")
            .accessibilityLabel("Settings")
        }
    }

    @ViewBuilder
    private var statusLine: some View {
        TimelineView(.periodic(from: .now, by: 30)) { context in
            Group {
                if store.isScanning {
                    Text("Scanning \(model.settings.roots.joined(separator: ", "))…")
                } else if let last = store.lastScan {
                    Text("Scanned \(RelativeTime.string(from: last, now: context.date))")
                } else {
                    Text("Not scanned yet")
                }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
            .lineLimit(1)
            .contentTransition(.opacity)
        }
    }

    private func hero(_ overview: PlanOverview) -> some View {
        HStack(alignment: .center, spacing: 16) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Reclaimable")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.secondary)
                HeroBytes(bytes: overview.reclaimableBytes, size: 44)
                Text("\(overview.safeCount) safe of \(overview.candidateCount) found")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .contentTransition(.numericText())
            }
            Spacer(minLength: 0)
            KindDonut(slices: overview.slices, lineWidthRatio: 0.6)
                .frame(width: 96, height: 96)
                .opacity(store.isScanning ? 0.4 : 1)
        }
        .padding(14)
        .background(.fill.quinary, in: .rect(cornerRadius: 18, style: .continuous))
        .overlay(alignment: .bottom) {
            if store.isScanning {
                ProgressView().progressViewStyle(.linear).padding(.horizontal, 14).padding(.bottom, 6)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(ByteCount.string(overview.reclaimableBytes)) reclaimable, \(overview.safeCount) safe items")
    }

    private func topCandidates(_ overview: PlanOverview) -> some View {
        let top = overview.topSafe(limit: 4)
        return VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("Largest safe items").font(.subheadline.weight(.semibold))
                Spacer()
            }
            if top.isEmpty {
                Text("Nothing is safe to clean right now.")
                    .font(.callout).foregroundStyle(.secondary)
            }
            ForEach(top) { c in
                Button {
                    showInWindow(c)
                } label: {
                    HStack(spacing: 10) {
                        KindIcon(kind: c.kind, size: 26)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(c.title).font(.callout.weight(.medium)).lineLimit(1)
                            Text(Display.path((c.path as NSString).deletingLastPathComponent))
                                .font(.caption).foregroundStyle(.secondary)
                                .lineLimit(1).truncationMode(.middle)
                        }
                        Spacer(minLength: 6)
                        Text(ByteCount.string(c.bytes))
                            .font(.callout.weight(.semibold)).monospacedDigit()
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(PanelRowStyle())
                .accessibilityLabel("\(c.title), \(c.kind.displayName), \(ByteCount.string(c.bytes))")
                .accessibilityHint("Shows it in the Devsweep window")
            }
        }
    }

    private var emptyState: some View {
        VStack(spacing: 10) {
            Image(systemName: store.isScanning ? "magnifyingglass" : "wind")
                .font(.system(size: 38, weight: .medium))
                .foregroundStyle(.tint)
                .symbolEffect(.pulse, options: .repeating, isActive: store.isScanning && !reduceMotion)
            Text(store.isScanning ? "Looking for developer junk…" : "Scan to find reclaimable space")
                .font(.headline)
            Text("Worktrees, node_modules, tool caches, pnpm stores and old Node versions.")
                .font(.caption).foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
        .background(.fill.quinary, in: .rect(cornerRadius: 18, style: .continuous))
    }

    private var actions: some View {
        GlassEffectContainer(spacing: 10) {
            HStack(spacing: 10) {
                Button {
                    model.scan()
                } label: {
                    Label(store.isScanning ? "Scanning" : "Scan", systemImage: "arrow.clockwise")
                        .symbolEffect(.rotate, options: .repeating, isActive: store.isScanning && !reduceMotion)
                        .frame(maxWidth: .infinity)
                }
                .secondaryActionStyle()
                .disabled(store.isScanning)

                Button {
                    openMain()
                } label: {
                    Label("Review & Clean…", systemImage: "sparkles")
                        .frame(maxWidth: .infinity)
                }
                .panelPrimaryActionStyle()
                .disabled(store.overview == nil)
            }
            .controlSize(.large)
        }
    }

    private var footer: some View {
        HStack {
            Button("Open Devsweep", systemImage: "macwindow") { openMain() }
            Spacer()
            Button("Quit", systemImage: "power") { NSApp.terminate(nil) }
                .keyboardShortcut("q")
        }
        .buttonStyle(.borderless)
        .font(.callout)
        .foregroundStyle(.secondary)
    }

    // MARK: Navigation

    private func openMain() {
        openWindow(id: WindowID.main)
        NSApp.activate()
        dismiss()
    }

    private func showInWindow(_ candidate: Candidate) {
        model.sidebar = .kind(candidate.kind)
        model.inspectedID = candidate.id
        model.showInspector = true
        openMain()
    }
}

/// Hover/press highlight for list rows inside the panel.
private struct PanelRowStyle: ButtonStyle {
    @State private var hovering = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(.fill.opacity(configuration.isPressed ? 0.9 : (hovering ? 0.5 : 0)))
            )
            .onHover { hovering = $0 }
            .animation(.easeOut(duration: 0.12), value: hovering)
    }
}

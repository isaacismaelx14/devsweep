import DevsweepKit
import SwiftUI

struct OverviewView: View {
    @AppModelEnvironment private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if model.store.needsFullDiskAccess {
                    PermissionCard()
                        .transition(.move(edge: .top).combined(with: .opacity))
                }
                if let overview = model.store.overview {
                    HeroCard(overview: overview)
                    KindGrid(overview: overview)
                    LargestList(overview: overview)
                } else {
                    ContentUnavailableView {
                        Label(model.store.isScanning ? "Scanning…" : "No scan yet", systemImage: "wind")
                            .symbolEffect(.variableColor.iterative, options: .repeating, isActive: model.store.isScanning && !reduceMotion)
                    } description: {
                        Text("Devsweep looks for stale worktrees, node_modules, tool caches, pnpm stores and unused Node versions. Scanning never changes anything.")
                    } actions: {
                        Button("Scan Now") { model.scan() }.primaryActionStyle().disabled(model.store.isScanning)
                    }
                    .frame(minHeight: 400)
                }
            }
            .padding(24)
            .frame(maxWidth: 980)
            .frame(maxWidth: .infinity)
        }
        .animation(reduceMotion ? nil : .sweep, value: model.store.needsFullDiskAccess)
    }
}

private struct HeroCard: View {
    let overview: PlanOverview
    @AppModelEnvironment private var model

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: 32) {
                summary
                Spacer(minLength: 0)
                chart
            }
            VStack(alignment: .leading, spacing: 24) {
                summary
                chart
            }
        }
        .padding(24)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.background.secondary, in: .rect(cornerRadius: 24, style: .continuous))
    }

    private var summary: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Reclaimable now")
                .font(.title3.weight(.medium))
                .foregroundStyle(.secondary)
            HeroBytes(bytes: overview.reclaimableBytes, size: 64)
                .fixedSize()
            Text("\(overview.safeCount) items are safe to clean. \(overview.candidateCount - overview.safeCount) more are kept or need your review.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .frame(maxWidth: 320, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
            GlassEffectContainer(spacing: 10) {
                HStack(spacing: 10) {
                    Button {
                        if let plan = model.store.plan {
                            model.store.selection.selectAll(plan.candidates)
                        }
                    } label: {
                        Label("Select All Safe", systemImage: "checkmark.circle")
                    }
                    .secondaryActionStyle()
                    Button {
                        model.beginClean()
                    } label: {
                        Label("Review & Clean…", systemImage: "sparkles")
                    }
                    .primaryActionStyle()
                    .disabled(model.store.selection.ids.isEmpty)
                }
                .controlSize(.large)
                .fixedSize()
            }
            .padding(.top, 6)
        }
    }

    private var chart: some View {
        HStack(spacing: 24) {
            KindDonut(slices: overview.slices)
                .frame(width: 150, height: 150)
            VStack(alignment: .leading, spacing: 8) {
                ForEach(overview.slices) { slice in
                    KindLegendRow(kind: slice.kind, bytes: slice.bytes)
                }
            }
            .frame(width: 176)
        }
        .fixedSize()
    }
}

private struct KindGrid: View {
    let overview: PlanOverview
    @AppModelEnvironment private var model

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 170), spacing: 14)], spacing: 14) {
            ForEach(overview.groups) { group in
                Button {
                    model.sidebar = .kind(group.kind)
                } label: {
                    KindCard(group: group)
                }
                .buttonStyle(CardButtonStyle())
                .accessibilityLabel("\(group.kind.displayName): \(group.safeCount) safe of \(group.count), \(ByteCount.string(group.reclaimableBytes))")
            }
        }
    }
}

private struct KindCard: View {
    let group: KindGroup

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                KindIcon(kind: group.kind, size: 34)
                Spacer()
                Image(systemName: "chevron.right")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.tertiary)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(group.kind.displayName).font(.headline)
                Text(sizeText)
                    .font(.system(.title2, design: .rounded).weight(.semibold))
                    .monospacedDigit()
                Text(caption).font(.caption).foregroundStyle(.secondary)
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// pnpm stores report 0 bytes because what a prune frees is unknown, not zero.
    private var sizeText: String {
        if group.kind == .pnpmStore, group.safeCount > 0, group.reclaimableBytes == 0 { return "Prunable" }
        return ByteCount.string(group.reclaimableBytes)
    }

    private var caption: String {
        if group.count == 0 { return "None found" }
        if group.kind == .pnpmStore, group.safeCount > 0 { return "\(group.safeCount) stores · reclaim unknown" }
        return "\(group.safeCount) safe of \(group.count)"
    }
}

private struct CardButtonStyle: ButtonStyle {
    @State private var hovering = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(.background.secondary, in: .rect(cornerRadius: 18, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: 18, style: .continuous)
                    .strokeBorder(.separator.opacity(hovering ? 1 : 0.5), lineWidth: 1)
            }
            .scaleEffect(configuration.isPressed && !reduceMotion ? 0.97 : 1)
            .animation(.spring(duration: 0.2, bounce: 0), value: configuration.isPressed)
            .onHover { hovering = $0 }
    }
}

private struct LargestList: View {
    let overview: PlanOverview
    @AppModelEnvironment private var model

    var body: some View {
        let top = overview.topSafe(limit: 6)
        if !top.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                Text("Largest safe items").font(.title3.weight(.semibold))
                VStack(spacing: 0) {
                    ForEach(Array(top.enumerated()), id: \.element.id) { index, c in
                        if index > 0 { Divider().padding(.leading, 52) }
                        LargestRow(candidate: c)
                    }
                }
                .background(.background.secondary, in: .rect(cornerRadius: 18, style: .continuous))
            }
        }
    }
}

private struct LargestRow: View {
    let candidate: Candidate
    @AppModelEnvironment private var model

    var body: some View {
        let selected = model.store.selection.contains(candidate)
        HStack(spacing: 12) {
            Toggle(isOn: Binding(
                get: { selected },
                set: { model.store.selection.set(candidate, selected: $0) }
            )) { EmptyView() }
                .toggleStyle(.checkbox)
                .labelsHidden()
                .accessibilityLabel("Select \(candidate.title)")
            KindIcon(kind: candidate.kind, size: 28)
            VStack(alignment: .leading, spacing: 1) {
                Text(candidate.title).font(.body.weight(.medium))
                Text(Display.path(candidate.path))
                    .font(.caption).foregroundStyle(.secondary)
                    .lineLimit(1).truncationMode(.middle)
            }
            Spacer()
            if let idle = candidate.idleText {
                Text(idle).font(.caption).foregroundStyle(.secondary)
            }
            Text(ByteCount.string(candidate.bytes))
                .font(.body.weight(.semibold)).monospacedDigit()
                .frame(minWidth: 70, alignment: .trailing)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .contentShape(.rect)
        .onTapGesture {
            model.sidebar = .kind(candidate.kind)
            model.inspectedID = candidate.id
            model.showInspector = true
        }
    }
}

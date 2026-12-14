import DevsweepKit
import SwiftUI

struct KindDetailView: View {
    let kind: CandidateKind
    @AppModelEnvironment private var model

    var body: some View {
        @Bindable var model = model
        let group = model.store.overview?.group(for: kind)
        let candidates = group?.candidates ?? []
        VStack(spacing: 0) {
            header(group)
            Table(candidates, selection: $model.inspectedID) {
                TableColumn("") { c in
                    SelectCell(candidate: c)
                }
                .width(28)
                TableColumn("Name") { c in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(c.title).font(.body.weight(.medium)).lineLimit(1)
                        Text(Display.path(c.path))
                            .font(.caption).foregroundStyle(.secondary)
                            .lineLimit(1).truncationMode(.middle)
                    }
                    .padding(.vertical, 3)
                    .help(c.path)
                }
                .width(min: 220, ideal: 340)
                TableColumn("Verdict") { c in
                    VerdictPill(verdict: c.verdict)
                }
                .width(min: 80, ideal: 92, max: 120)
                TableColumn("Activity") { c in
                    Text(c.idleText ?? "—").foregroundStyle(.secondary)
                }
                .width(min: 80, ideal: 100, max: 140)
                TableColumn("Size") { c in
                    Text(c.sizeText)
                        .monospacedDigit()
                        .foregroundStyle(c.verdict.isSafe ? .primary : .secondary)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                }
                .width(min: 70, ideal: 86, max: 110)
            }
            .tableStyle(.inset)
            .alternatingRowBackgrounds(.disabled)
            .overlay {
                if candidates.isEmpty {
                    ContentUnavailableView("Nothing found", systemImage: kind.symbol, description: Text("The last scan found no \(kind.displayName.lowercased())."))
                }
            }
            .onChange(of: model.inspectedID) { _, id in
                if id != nil { model.showInspector = true }
            }
        }
    }

    @ViewBuilder
    private func header(_ group: KindGroup?) -> some View {
        let state = model.store.selection.state(of: group?.candidates ?? [])
        HStack(spacing: 14) {
            KindIcon(kind: kind, size: 44)
            VStack(alignment: .leading, spacing: 2) {
                Text(kind.displayName).font(.title2.weight(.semibold))
                Text(summary(group)).font(.callout).foregroundStyle(.secondary)
            }
            Spacer()
            if state != .unavailable, let group {
                Button {
                    if state == .all {
                        model.store.selection.deselectAll(group.candidates)
                    } else {
                        model.store.selection.selectAll(group.candidates)
                    }
                } label: {
                    Label(state == .all ? "Deselect All" : "Select All Safe", systemImage: state == .all ? "minus.circle" : "checkmark.circle")
                }
                .secondaryActionStyle()
            }
        }
        .padding(.horizontal, 24)
        .padding(.top, 18)
        .padding(.bottom, 12)
    }

    private func summary(_ group: KindGroup?) -> String {
        guard let group, group.count > 0 else { return "None found" }
        let size = kind == .pnpmStore ? "reclaim unknown until pruned" : "\(ByteCount.string(group.reclaimableBytes)) reclaimable"
        return "\(group.safeCount) safe of \(group.count) · \(size)"
    }
}

/// Checkbox only for safe candidates; nothing else is ever selectable.
private struct SelectCell: View {
    let candidate: Candidate
    @AppModelEnvironment private var model

    var body: some View {
        if Selection.isSelectable(candidate) {
            Toggle(isOn: Binding(
                get: { model.store.selection.contains(candidate) },
                set: { model.store.selection.set(candidate, selected: $0) }
            )) { EmptyView() }
                .toggleStyle(.checkbox)
                .labelsHidden()
                .accessibilityLabel("Select \(candidate.title)")
        } else {
            Color.clear.frame(width: 14, height: 14).accessibilityHidden(true)
        }
    }
}

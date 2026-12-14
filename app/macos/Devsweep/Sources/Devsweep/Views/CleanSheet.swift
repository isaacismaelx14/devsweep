import DevsweepKit
import SwiftUI

/// Dry run first, then an explicit human confirmation, then live progress.
struct CleanSheet: View {
    let flow: CleanFlowModel
    let onClose: () -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var previewTask: Task<Void, Never>?

    var body: some View {
        VStack(spacing: 0) {
            header
                .padding(.horizontal, 24)
                .padding(.top, 22)
                .padding(.bottom, 14)
            Divider()
            content
                .frame(maxHeight: .infinity)
            Divider()
            footer
                .padding(.horizontal, 24)
                .padding(.vertical, 14)
        }
        .frame(width: 620, height: 600)
        .interactiveDismissDisabled(flow.stage == .cleaning || flow.stage == .previewing)
        .animation(reduceMotion ? nil : .sweep, value: flow.stage)
        .task {
            if flow.stage == .ready {
                let task = Task { await flow.preview() }
                previewTask = task
                await task.value
            }
        }
    }

    // MARK: Header

    @ViewBuilder
    private var header: some View {
        HStack(alignment: .center, spacing: 16) {
            switch flow.stage {
            case .ready, .previewing:
                ProgressRing(fraction: flow.preview.fraction, symbol: "magnifyingglass", tint: .secondary)
                titleBlock("Checking what would happen…", "A dry run re-verifies every item. Nothing is changed yet.")
            case .review:
                ProgressRing(fraction: 1, symbol: "checklist", tint: .accentColor)
                titleBlock(
                    flow.canConfirm ? "Ready to clean \(ByteCount.string(flow.confirmBytes))" : "Nothing can be cleaned",
                    flow.canConfirm
                        ? "\(flow.preview.wouldRemoveIDs.count) of \(flow.candidates.count) items passed the dry run. Review what will run, then confirm."
                        : "Every item was skipped by the dry run. See the reasons below."
                )
            case .cleaning:
                ProgressRing(fraction: flow.run.fraction, symbol: "sparkles", tint: .accentColor)
                VStack(alignment: .leading, spacing: 4) {
                    Text("Cleaning…").font(.title2.weight(.semibold))
                    HStack(spacing: 4) {
                        Text("Freed")
                        Text(ByteCount.string(flow.run.freedBytes))
                            .monospacedDigit()
                            .contentTransition(.numericText(value: Double(flow.run.freedBytes)))
                        Text("· \(flow.run.completed) of \(flow.run.total)")
                    }
                    .font(.callout)
                    .foregroundStyle(.secondary)
                }
            case .finished:
                ProgressRing(fraction: 1, symbol: flow.run.failed.isEmpty ? "checkmark" : "exclamationmark", tint: flow.run.failed.isEmpty ? .green : .orange)
                titleBlock("Freed \(ByteCount.string(flow.run.freedBytes))", finishedSubtitle)
            case .failed(let message):
                ProgressRing(fraction: 1, symbol: "xmark", tint: .red)
                titleBlock("devsweep could not finish", message)
            }
            Spacer(minLength: 0)
        }
    }

    private func titleBlock(_ title: String, _ subtitle: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).font(.title2.weight(.semibold))
                .contentTransition(.opacity)
            Text(subtitle).font(.callout).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
    }

    private var finishedSubtitle: String {
        var parts = ["\(flow.run.succeeded.count) cleaned"]
        if !flow.run.skipped.isEmpty { parts.append("\(flow.run.skipped.count) skipped") }
        if !flow.run.failed.isEmpty { parts.append("\(flow.run.failed.count) failed") }
        return parts.joined(separator: " · ") + ". Space freed is the planned size; APFS clones can make it smaller."
    }

    // MARK: Content

    private var showsRun: Bool { flow.stage == .cleaning || flow.stage == .finished }

    private var content: some View {
        ScrollView {
            Group {
                if showsRun {
                    LazyVStack(spacing: 8) {
                        ForEach(runRows) { row in
                            RunRow(candidate: row.candidate, outcome: flow.runOutcome(for: row.id), active: row.isActive)
                        }
                    }
                } else {
                    LazyVStack(spacing: 8) {
                        ForEach(flow.candidates) { c in
                            PlanRow(candidate: c, outcome: flow.previewOutcome(for: c), previewing: flow.stage == .previewing || flow.stage == .ready)
                        }
                    }
                }
            }
            // Dry-run and real-run rows share candidate IDs; separate identities stop
            // the lazy stack from reusing dry-run rows for the real run.
            .id(showsRun)
            .padding(.horizontal, 24)
            .padding(.vertical, 16)
        }
    }

    private struct RunRowModel: Identifiable {
        var id: String
        var candidate: Candidate?
        var isActive: Bool
    }

    /// The real run only covers what the dry run would remove, in arrival order, with
    /// the not-yet-reported items after it.
    private var runRows: [RunRowModel] {
        let ids = flow.preview.wouldRemoveIDs
        let done = flow.run.items.map(\.id)
        let pending = ids.filter { !done.contains($0) }
        let firstPending = flow.stage == .cleaning ? pending.first : nil
        return (done + pending).map { id in
            RunRowModel(id: id, candidate: flow.candidates.first { $0.id == id }, isActive: id == firstPending)
        }
    }

    // MARK: Footer

    @ViewBuilder
    private var footer: some View {
        HStack(spacing: 12) {
            switch flow.stage {
            case .ready, .previewing:
                Label("Dry run · nothing changes", systemImage: "eye")
                    .font(.callout).foregroundStyle(.secondary)
                Spacer()
                Button("Cancel") {
                    previewTask?.cancel()
                    onClose()
                }
                .keyboardShortcut(.cancelAction)
            case .review:
                Label("Worktrees go through git, so branches are kept. Each item is re-checked right before it is removed.", systemImage: "checkmark.shield")
                    .font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer()
                GlassEffectContainer(spacing: 10) {
                    HStack(spacing: 10) {
                        Button("Cancel") { onClose() }
                            .secondaryActionStyle()
                            .keyboardShortcut(.cancelAction)
                        Button {
                            Task { await flow.confirm() }
                        } label: {
                            Label("Clean \(ByteCount.string(flow.confirmBytes))", systemImage: "sparkles")
                        }
                        .primaryActionStyle(tint: .red)
                        .disabled(!flow.canConfirm)
                        .keyboardShortcut(.defaultAction)
                    }
                    .controlSize(.large)
                }
            case .cleaning:
                Label("Cleaning can't be interrupted safely; it finishes in a moment.", systemImage: "hourglass")
                    .font(.callout).foregroundStyle(.secondary)
                Spacer()
            case .finished, .failed:
                Spacer()
                Button("Done") { onClose() }
                    .primaryActionStyle()
                    .controlSize(.large)
                    .keyboardShortcut(.defaultAction)
            }
        }
    }
}

// MARK: Rows

private struct PlanRow: View {
    let candidate: Candidate
    let outcome: CandidateOutcome?
    let previewing: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 12) {
                KindIcon(kind: candidate.kind, size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(candidate.title).font(.body.weight(.medium))
                    Text(actionText)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                        .truncationMode(.middle)
                }
                Spacer(minLength: 8)
                Text(candidate.sizeText).monospacedDigit().foregroundStyle(.secondary)
                status
                    .frame(width: 22)
            }
            if !candidate.warnings.isEmpty, outcome?.status != .skipped {
                WarningBox(lines: candidate.warnings)
                    .padding(.leading, 42)
            }
            if let outcome, outcome.status == .skipped || outcome.status == .failed {
                Text("Will be skipped: \(outcome.reason)")
                    .font(.caption)
                    .foregroundStyle(.orange)
                    .padding(.leading, 42)
            }
        }
        .padding(12)
        .background(.fill.quinary, in: .rect(cornerRadius: 14, style: .continuous))
        .opacity(outcome?.status == .skipped ? 0.65 : 1)
        .accessibilityElement(children: .combine)
    }

    /// The dry run's own wording is authoritative when it names a command.
    private var actionText: String {
        if let reason = outcome?.reason, reason.hasPrefix("would run ") {
            return Display.text(String(reason.dropFirst("would run ".count)))
        }
        return candidate.plannedAction
    }

    @ViewBuilder
    private var status: some View {
        if let outcome {
            switch outcome.status {
            case .wouldRemove:
                Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                    .accessibilityLabel("Passed the dry run")
            default:
                Image(systemName: "minus.circle.fill").foregroundStyle(.orange)
                    .accessibilityLabel("Will be skipped")
            }
        } else if previewing {
            ProgressView().controlSize(.small)
        }
    }
}

private struct RunRow: View {
    let candidate: Candidate?
    let outcome: CandidateOutcome?
    let active: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: 12) {
            if let candidate { KindIcon(kind: candidate.kind, size: 30) }
            VStack(alignment: .leading, spacing: 2) {
                Text(candidate?.title ?? outcome?.id ?? "").font(.body.weight(.medium))
                Text(detail)
                    .font(.caption)
                    .foregroundStyle(outcome?.status == .failed ? .red : .secondary)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            if let outcome, outcome.freedBytes > 0 {
                Text(ByteCount.string(outcome.freedBytes)).monospacedDigit().foregroundStyle(.secondary)
            }
            statusIcon.frame(width: 22)
        }
        .padding(12)
        .background(.fill.quinary, in: .rect(cornerRadius: 14, style: .continuous))
        .opacity(outcome == nil && !active ? 0.5 : 1)
        .accessibilityElement(children: .combine)
    }

    private var detail: String {
        guard let outcome else { return active ? "Working…" : "Waiting" }
        switch outcome.status {
        case .removed: return "Cleaned"
        case .skipped: return "Skipped: \(outcome.reason)"
        case .failed: return "Failed: \(Display.text(outcome.reason))"
        default: return outcome.reason
        }
    }

    @ViewBuilder
    private var statusIcon: some View {
        switch outcome?.status {
        case .removed?:
            Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                .transition(.scale.combined(with: .opacity))
                .symbolEffect(.bounce, value: reduceMotion ? 0 : 1)
                .accessibilityLabel("Cleaned")
        case .skipped?:
            Image(systemName: "minus.circle.fill").foregroundStyle(.orange).accessibilityLabel("Skipped")
        case .failed?:
            Image(systemName: "xmark.circle.fill").foregroundStyle(.red).accessibilityLabel("Failed")
        case nil where active:
            ProgressView().controlSize(.small)
        default:
            Image(systemName: "circle.dotted").foregroundStyle(.tertiary).accessibilityLabel("Waiting")
        }
    }
}

// MARK: Progress ring

struct ProgressRing: View {
    let fraction: Double
    let symbol: String
    var tint: Color = .accentColor
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ZStack {
            Circle().stroke(.quaternary, lineWidth: 6)
            Circle()
                .trim(from: 0, to: max(fraction, 0.001))
                .stroke(tint, style: StrokeStyle(lineWidth: 6, lineCap: .round))
                .rotationEffect(.degrees(-90))
            Image(systemName: symbol)
                .font(.system(size: 22, weight: .semibold))
                .foregroundStyle(tint)
                .contentTransition(.symbolEffect(.replace))
        }
        .frame(width: 58, height: 58)
        .animation(reduceMotion ? nil : .spring(duration: 0.5, bounce: 0), value: fraction)
        .accessibilityElement()
        .accessibilityLabel("Progress")
        .accessibilityValue("\(Int(fraction * 100)) percent")
    }
}

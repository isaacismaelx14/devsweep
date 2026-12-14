import DevsweepKit
import SwiftUI

struct InspectorView: View {
    @AppModelEnvironment private var model

    var body: some View {
        if let c = model.inspected {
            CandidateInspector(candidate: c)
                .id(c.id)
                .transition(.opacity)
        } else {
            ContentUnavailableView("No selection", systemImage: "sidebar.trailing", description: Text("Select an item to see why devsweep decided what it did."))
        }
    }
}

private struct CandidateInspector: View {
    let candidate: Candidate
    @AppModelEnvironment private var model
    @State private var copied = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                header
                actions
                section("Why") {
                    Text(candidate.reason.prefix(1).uppercased() + candidate.reason.dropFirst())
                        .font(.body)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !candidate.warnings.isEmpty {
                    WarningBox(lines: candidate.warnings)
                }
                if candidate.verdict.isSafe {
                    section("Cleaning runs") {
                        Text(candidate.plannedAction)
                            .font(.system(.callout, design: .monospaced))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(.fill.tertiary, in: .rect(cornerRadius: 8, style: .continuous))
                            .textSelection(.enabled)
                    }
                }
                section("Evidence") {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(Array(candidate.evidence.enumerated()), id: \.offset) { _, line in
                            EvidenceRow(line: line)
                        }
                        if candidate.evidence.isEmpty {
                            Text("No evidence recorded.").foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .padding(18)
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top) {
                KindIcon(kind: candidate.kind, size: 40)
                Spacer()
                VerdictPill(verdict: candidate.verdict)
            }
            Text(candidate.title)
                .font(.title2.weight(.semibold))
                .lineLimit(2)
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(candidate.sizeText)
                    .font(.system(.title3, design: .rounded).weight(.semibold))
                    .monospacedDigit()
                if let idle = candidate.idleText {
                    Text("· \(idle)").foregroundStyle(.secondary)
                }
            }
            Text(Display.path(candidate.path))
                .font(.system(.caption, design: .monospaced))
                .foregroundStyle(.secondary)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var actions: some View {
        GlassEffectContainer(spacing: 8) {
            HStack(spacing: 8) {
                Button("Reveal in Finder", systemImage: "folder") { model.reveal(candidate) }
                    .secondaryActionStyle()
                Button(copied ? "Copied" : "Copy Path", systemImage: copied ? "checkmark" : "doc.on.doc") {
                    model.copyPath(candidate)
                    copied = true
                    Task {
                        try? await Task.sleep(for: .seconds(1.5))
                        copied = false
                    }
                }
                .secondaryActionStyle()
                .contentTransition(.symbolEffect(.replace))
            }
            .controlSize(.small)
        }
    }

    private func section(_ title: String, @ViewBuilder content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(.secondary)
            content()
        }
    }
}

private struct EvidenceRow: View {
    let line: String

    private var symbol: (name: String, color: Color) {
        let l = line.lowercased()
        if l.hasPrefix("warning:") { return ("exclamationmark.triangle.fill", .orange) }
        if l.hasPrefix("in use") || l.hasPrefix("running:") || l.hasPrefix("active:") || l.hasPrefix("pinned") || l.hasPrefix("referenced") || l.hasPrefix("hosts") { return ("lock.fill", .secondary) }
        if l.contains("uncommitted") || l.contains("does not exist") { return ("exclamationmark.circle.fill", .orange) }
        if l.hasPrefix("no running process") || l.hasPrefix("working tree clean") || l.hasPrefix("regenerable") || l.contains("regenerated on demand") { return ("checkmark.circle.fill", .green) }
        return ("circle.fill", .secondary.opacity(0.5))
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: symbol.name)
                .font(.system(size: symbol.name == "circle.fill" ? 5 : 11))
                .foregroundStyle(symbol.color)
                .frame(width: 14)
                .accessibilityHidden(true)
            Text(Display.text(line))
                .font(.callout)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
    }
}

struct WarningBox: View {
    let lines: [String]

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(lines, id: \.self) { line in
                Label {
                    Text(line)
                        .fixedSize(horizontal: false, vertical: true)
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                }
                .font(.callout)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.orange.opacity(0.12), in: .rect(cornerRadius: 12, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Warning: " + lines.joined(separator: ". "))
    }
}

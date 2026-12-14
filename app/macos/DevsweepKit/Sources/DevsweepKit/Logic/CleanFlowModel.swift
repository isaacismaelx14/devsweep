import Foundation
import Observation

/// The two-step clean: a dry run first, then (only after a human confirms) the real
/// run, limited to the IDs the dry run said it would remove.
@MainActor
@Observable
public final class CleanFlowModel: Identifiable {
    public enum Stage: Equatable, Sendable {
        case ready
        case previewing
        case review
        case cleaning
        case finished
        case failed(String)
    }

    public let id = UUID()
    public let candidates: [Candidate]
    public private(set) var stage: Stage = .ready
    public private(set) var preview = ApplyProgress()
    public private(set) var run = ApplyProgress()

    private let engine: any CleanupEngine
    private let planURL: URL

    public init(engine: any CleanupEngine, planURL: URL, candidates: [Candidate]) {
        self.engine = engine
        self.planURL = planURL
        self.candidates = candidates.filter(Selection.isSelectable)
    }

    public var plannedBytes: Int64 { candidates.reduce(0) { $0 + $1.bytes } }

    public var canConfirm: Bool { stage == .review && !preview.wouldRemoveIDs.isEmpty }

    /// Bytes the real run is expected to free: what the dry run would remove.
    public var confirmBytes: Int64 { preview.succeeded.reduce(0) { $0 + $1.freedBytes } }

    public func previewOutcome(for candidate: Candidate) -> CandidateOutcome? { preview.outcome(for: candidate.id) }

    public func runOutcome(for id: String) -> CandidateOutcome? { run.outcome(for: id) }

    /// Dry run. Changes nothing on disk.
    public func preview() async {
        guard stage == .ready || isFailed, !candidates.isEmpty else { return }
        stage = .previewing
        preview = ApplyProgress()
        do {
            for try await event in engine.apply(planURL: planURL, ids: candidates.map(\.id), dryRun: true) {
                preview.reduce(event)
            }
            stage = .review
        } catch is CancellationError {
            stage = .ready
        } catch {
            stage = .failed(error.localizedDescription)
        }
    }

    /// The real run. Only valid after a completed preview, and only once.
    public func confirm() async {
        guard canConfirm else { return }
        let ids = preview.wouldRemoveIDs
        stage = .cleaning
        run = ApplyProgress()
        do {
            for try await event in engine.apply(planURL: planURL, ids: ids, dryRun: false) {
                run.reduce(event)
            }
            stage = .finished
        } catch {
            stage = .failed(error.localizedDescription)
        }
    }

    private var isFailed: Bool {
        if case .failed = stage { return true }
        return false
    }
}

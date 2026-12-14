import Foundation
@testable import DevsweepKit

/// Records every call and replays scripted results. Never runs anything.
final class StubEngine: CleanupEngine, @unchecked Sendable {
    struct ApplyCall: Equatable {
        var planURL: URL
        var ids: [String]
        var dryRun: Bool
    }

    private let lock = NSLock()
    private var _applyCalls: [ApplyCall] = []
    private var _scanCalls: [ScanOptions] = []

    var scanResult: Result<ScanReport, EngineError>
    var dryRunEvents: [ApplyEvent]
    var realEvents: [ApplyEvent]
    var applyError: EngineError?

    init(
        scanResult: Result<ScanReport, EngineError> = .failure(.launchFailed("no scan scripted")),
        dryRunEvents: [ApplyEvent] = [],
        realEvents: [ApplyEvent] = [],
        applyError: EngineError? = nil
    ) {
        self.scanResult = scanResult
        self.dryRunEvents = dryRunEvents
        self.realEvents = realEvents
        self.applyError = applyError
    }

    var applyCalls: [ApplyCall] { lock.withLock { _applyCalls } }
    var scanCalls: [ScanOptions] { lock.withLock { _scanCalls } }

    func scan(_ options: ScanOptions) async throws -> ScanReport {
        lock.withLock { _scanCalls.append(options) }
        return try scanResult.get()
    }

    func apply(planURL: URL, ids: [String], dryRun: Bool) -> AsyncThrowingStream<ApplyEvent, any Error> {
        lock.withLock { _applyCalls.append(ApplyCall(planURL: planURL, ids: ids, dryRun: dryRun)) }
        let events = dryRun ? dryRunEvents : realEvents
        let error = applyError
        return AsyncThrowingStream { continuation in
            for e in events { continuation.yield(e) }
            if let error { continuation.finish(throwing: error) } else { continuation.finish() }
        }
    }
}

func report(_ name: String = "plan.json", status: ScanExitStatus = .ok) throws -> ScanReport {
    ScanReport(plan: try Fixtures.plan(name), rawJSON: try Fixtures.data(name), exitStatus: status)
}

func outcome(_ c: Candidate, _ status: ApplyStatus, reason: String = "ok") -> ApplyEvent {
    .candidate(CandidateOutcome(id: c.id, path: c.path, kind: c.kind, status: status, reason: reason, freedBytes: status.isSuccess ? c.bytes : 0))
}

func done(_ dryRun: Bool, removed: Int = 0, wouldRemove: Int = 0, skipped: Int = 0, failed: Int = 0, freed: Int64 = 0) -> ApplyEvent {
    .done(ApplySummary(removed: removed, wouldRemove: wouldRemove, skipped: skipped, failed: failed, freedBytes: freed, dryRun: dryRun))
}

func temporaryDirectory() throws -> URL {
    let url = FileManager.default.temporaryDirectory.appending(path: "devsweep-tests-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
    return url
}

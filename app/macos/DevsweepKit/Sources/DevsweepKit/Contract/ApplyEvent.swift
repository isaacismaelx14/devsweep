import Foundation

/// One element of the `apply` stream.
///
/// `start`, `candidate` and `done` are the NDJSON events of the contract.
/// `exited` is synthetic: engines emit it once after the process ends, so callers
/// learn the typed exit status without parsing anything else.
public enum ApplyEvent: Equatable, Sendable {
    case start(total: Int, dryRun: Bool)
    case candidate(CandidateOutcome)
    case done(ApplySummary)
    /// An event type this client does not know; ignored per the versioning rule.
    case unknown(String)
    case exited(ApplyExitStatus)

    public static func decode(line: Data) throws -> ApplyEvent {
        let decoder = JSONDecoder()
        let head = try decoder.decode(Head.self, from: line)
        switch head.event {
        case "start":
            let e = try decoder.decode(StartEvent.self, from: line)
            return .start(total: e.total, dryRun: e.dryRun)
        case "candidate":
            return .candidate(try decoder.decode(CandidateOutcome.self, from: line))
        case "done":
            return .done(try decoder.decode(ApplySummary.self, from: line))
        default:
            return .unknown(head.event)
        }
    }

    private struct Head: Decodable { let event: String }

    private struct StartEvent: Decodable {
        let total: Int
        let dryRun: Bool
        enum CodingKeys: String, CodingKey { case total, dryRun = "dry_run" }
    }
}

public struct CandidateOutcome: Decodable, Equatable, Sendable, Identifiable {
    public var id: String
    public var path: String
    /// `nil` when the ID was not in the plan (the CLI sends an empty kind).
    public var kind: CandidateKind?
    public var status: ApplyStatus
    public var reason: String
    public var freedBytes: Int64

    public init(id: String, path: String, kind: CandidateKind?, status: ApplyStatus, reason: String, freedBytes: Int64) {
        self.id = id
        self.path = path
        self.kind = kind
        self.status = status
        self.reason = reason
        self.freedBytes = freedBytes
    }

    enum CodingKeys: String, CodingKey {
        case id, path, kind, status, reason
        case freedBytes = "freed_bytes"
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? ""
        let rawKind = try c.decodeIfPresent(String.self, forKey: .kind) ?? ""
        kind = rawKind.isEmpty ? nil : CandidateKind(rawValue: rawKind)
        status = try c.decode(ApplyStatus.self, forKey: .status)
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        freedBytes = try c.decodeIfPresent(Int64.self, forKey: .freedBytes) ?? 0
    }
}

public struct ApplySummary: Decodable, Equatable, Sendable {
    public var removed: Int
    public var wouldRemove: Int
    public var skipped: Int
    public var failed: Int
    public var freedBytes: Int64
    public var dryRun: Bool

    public init(removed: Int, wouldRemove: Int, skipped: Int, failed: Int, freedBytes: Int64, dryRun: Bool) {
        self.removed = removed
        self.wouldRemove = wouldRemove
        self.skipped = skipped
        self.failed = failed
        self.freedBytes = freedBytes
        self.dryRun = dryRun
    }

    enum CodingKeys: String, CodingKey {
        case removed, skipped, failed
        case wouldRemove = "would_remove"
        case freedBytes = "freed_bytes"
        case dryRun = "dry_run"
    }
}

/// `devsweep scan` exit codes.
public enum ScanExitStatus: Equatable, Sendable {
    case ok
    /// Exit 3: some paths were denied by the OS. The plan is still complete for the rest.
    case permissionDenied
    case usage
    case unexpected(Int32)

    public init(code: Int32) {
        switch code {
        case 0: self = .ok
        case 1: self = .usage
        case 3: self = .permissionDenied
        default: self = .unexpected(code)
        }
    }
}

/// `devsweep apply` exit codes.
public enum ApplyExitStatus: Equatable, Sendable {
    case ok, usage, skipped, permissionDenied, failed
    case unexpected(Int32)

    public init(code: Int32) {
        switch code {
        case 0: self = .ok
        case 1: self = .usage
        case 2: self = .skipped
        case 3: self = .permissionDenied
        case 4: self = .failed
        default: self = .unexpected(code)
        }
    }

    /// True when the process ran to completion and printed a full event stream.
    public var isOutcome: Bool {
        switch self {
        case .ok, .skipped, .permissionDenied, .failed: true
        case .usage, .unexpected: false
        }
    }

    /// The status the CLI reports for a summary (4 beats 3 beats 2). Permission
    /// denials are not visible in a summary, so they surface as `.skipped`.
    public static func expected(for summary: ApplySummary) -> ApplyExitStatus {
        if summary.failed > 0 { return .failed }
        if summary.skipped > 0 { return .skipped }
        return .ok
    }
}

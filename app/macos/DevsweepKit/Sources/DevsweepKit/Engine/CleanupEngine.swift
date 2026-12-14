import Foundation

/// The port every UI talks to. Adapters: `CLIEngine` (the real devsweep binary)
/// and `DemoEngine` (fixtures, never touches the disk).
public protocol CleanupEngine: Sendable {
    /// Read-only scan.
    func scan(_ options: ScanOptions) async throws -> ScanReport

    /// Runs `apply` for explicit candidate IDs of the plan stored at `planURL`.
    /// `dryRun: true` changes nothing. The stream ends with `.exited(status)` for
    /// exit codes 0, 2, 3 and 4, and throws `EngineError` otherwise. Cancelling the
    /// consuming task (or dropping the stream) terminates the work.
    func apply(planURL: URL, ids: [String], dryRun: Bool) -> AsyncThrowingStream<ApplyEvent, any Error>
}

public struct ScanOptions: Equatable, Sendable, Codable {
    public var roots: [String]
    public var minIdleDays: Int

    public init(roots: [String], minIdleDays: Int) {
        self.roots = roots
        self.minIdleDays = minIdleDays
    }

    /// The CLI's own defaults (~/Development, 3 days).
    public static let `default` = ScanOptions(roots: [], minIdleDays: 3)
}

public struct ScanReport: Equatable, Sendable {
    public var plan: Plan
    /// The document exactly as the engine printed it. `apply` must be given these
    /// bytes, not a re-encoding, so nothing the client does not understand is lost.
    public var rawJSON: Data
    public var exitStatus: ScanExitStatus

    public init(plan: Plan, rawJSON: Data, exitStatus: ScanExitStatus) {
        self.plan = plan
        self.rawJSON = rawJSON
        self.exitStatus = exitStatus
    }
}

public enum EngineError: Error, Equatable, Sendable, LocalizedError {
    /// Exit code 1: the CLI rejected the request. Carries stderr.
    case usage(String)
    case launchFailed(String)
    case invalidOutput(String)
    case unexpectedExit(code: Int32, stderr: String)
    case invalidRequest(String)

    public var errorDescription: String? {
        switch self {
        case .usage(let message): "devsweep rejected the request: \(message)"
        case .launchFailed(let message): "Could not start devsweep: \(message)"
        case .invalidOutput(let message): "devsweep printed something unexpected: \(message)"
        case .unexpectedExit(let code, let stderr): "devsweep stopped unexpectedly (exit \(code)). \(stderr)"
        case .invalidRequest(let message): message
        }
    }
}

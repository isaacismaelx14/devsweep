import Foundation

/// Runs the bundled `devsweep` binary as a child of this process. In the app the
/// binary lives at `Contents/Helpers/devsweep` and inherits the app's Full Disk Access.
public struct CLIEngine: CleanupEngine {
    public let executableURL: URL

    public init(executableURL: URL) {
        self.executableURL = executableURL
    }

    // MARK: Arguments

    public static func scanArguments(_ options: ScanOptions) -> [String] {
        ["scan", "--json", "--min-idle-days", String(options.minIdleDays)]
            + options.roots.flatMap { ["--root", $0] }
    }

    /// Always explicit IDs (never `--all-safe`), and `--yes` only for a real run.
    public static func applyArguments(planURL: URL, ids: [String], dryRun: Bool) throws -> [String] {
        guard !ids.isEmpty else { throw EngineError.invalidRequest("No candidates to apply.") }
        if let bad = ids.first(where: { $0.isEmpty || $0.hasPrefix("-") }) {
            throw EngineError.invalidRequest("Refusing candidate ID \"\(bad)\".")
        }
        return ["apply", "--plan", planURL.path, "--json"] + (dryRun ? [] : ["--yes"]) + ids
    }

    // MARK: CleanupEngine

    public func scan(_ options: ScanOptions) async throws -> ScanReport {
        let child = try ChildProcess(executableURL: executableURL, arguments: Self.scanArguments(options))
        return try await withTaskCancellationHandler {
            let stdout = Task.detached { child.stdout.fileHandleForReading.readDataToEndOfFile() }
            let code = await child.waitForExit()
            let output = await stdout.value
            try Task.checkCancellation()
            let status = ScanExitStatus(code: code)
            switch status {
            case .ok, .permissionDenied:
                do {
                    return ScanReport(plan: try Plan.decode(from: output), rawJSON: output, exitStatus: status)
                } catch let error as ContractError {
                    throw error
                } catch {
                    throw EngineError.invalidOutput(String(describing: error))
                }
            case .usage:
                throw EngineError.usage(await child.stderrText())
            case .unexpected(let code):
                throw EngineError.unexpectedExit(code: code, stderr: await child.stderrText())
            }
        } onCancel: {
            child.terminate()
        }
    }

    public func apply(planURL: URL, ids: [String], dryRun: Bool) -> AsyncThrowingStream<ApplyEvent, any Error> {
        AsyncThrowingStream { continuation in
            let child: ChildProcess
            do {
                let args = try Self.applyArguments(planURL: planURL, ids: ids, dryRun: dryRun)
                child = try ChildProcess(executableURL: executableURL, arguments: args)
            } catch {
                continuation.finish(throwing: error)
                return
            }
            let reader = Task {
                do {
                    // Lines are decoded as the CLI flushes them, so progress is live.
                    for try await line in child.stdout.fileHandleForReading.bytes.lines {
                        guard !line.isEmpty else { continue }
                        continuation.yield(try ApplyEvent.decode(line: Data(line.utf8)))
                    }
                    let code = await child.waitForExit()
                    try Task.checkCancellation()
                    let status = ApplyExitStatus(code: code)
                    switch status {
                    case .usage:
                        continuation.finish(throwing: EngineError.usage(await child.stderrText()))
                    case .unexpected(let code):
                        continuation.finish(throwing: EngineError.unexpectedExit(code: code, stderr: await child.stderrText()))
                    default:
                        continuation.yield(.exited(status))
                        continuation.finish()
                    }
                } catch is DecodingError {
                    child.terminate()
                    continuation.finish(throwing: EngineError.invalidOutput("unreadable apply event"))
                } catch {
                    child.terminate()
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in
                reader.cancel()
                child.terminate()
            }
        }
    }
}

/// A launched child process with captured stdout/stderr.
final class ChildProcess: @unchecked Sendable {
    let process = Process()
    let stdout = Pipe()
    private let stderr = Pipe()
    private let exitCode: Task<Int32, Never>
    private let stderrData: Task<Data, Never>

    init(executableURL: URL, arguments: [String]) throws {
        process.executableURL = executableURL
        process.arguments = arguments
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = stdout
        process.standardError = stderr

        let (stream, continuation) = AsyncStream<Int32>.makeStream()
        process.terminationHandler = { p in
            continuation.yield(p.terminationStatus)
            continuation.finish()
        }
        exitCode = Task {
            for await code in stream { return code }
            return -1
        }
        do {
            try process.run()
        } catch {
            exitCode.cancel()
            throw EngineError.launchFailed(error.localizedDescription)
        }
        let errHandle = stderr.fileHandleForReading
        stderrData = Task.detached { errHandle.readDataToEndOfFile() }
    }

    func waitForExit() async -> Int32 { await exitCode.value }

    func stderrText() async -> String {
        String(decoding: await stderrData.value, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func terminate() {
        if process.isRunning { process.terminate() }
    }
}

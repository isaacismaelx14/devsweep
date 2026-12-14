import Foundation
import Testing
@testable import DevsweepKit

/// Builds a throwaway executable standing in for the devsweep binary. The real CLI
/// is never run from tests.
private struct FakeCLI {
    let directory: URL
    let executable: URL
    let argsFile: URL

    init(script body: String) throws {
        directory = FileManager.default.temporaryDirectory.appending(path: "devsweep-fake-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        executable = directory.appending(path: "devsweep")
        argsFile = directory.appending(path: "args")
        let script = """
        #!/bin/sh
        printf '%s\\n' "$@" > '\(argsFile.path)'
        \(body)
        """
        try script.write(to: executable, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: executable.path)
    }

    var receivedArguments: [String] {
        get throws { try String(contentsOf: argsFile, encoding: .utf8).split(separator: "\n").map(String.init) }
    }

    func fixture(_ name: String) -> String { "'" + Fixtures.directory.appending(path: name).path + "'" }
}

@Suite("CLI engine")
struct CLIEngineTests {
    @Test("scan arguments")
    func scanArguments() {
        let args = CLIEngine.scanArguments(ScanOptions(roots: ["/Users/demo/Development", "/Users/demo/work"], minIdleDays: 7))
        #expect(args == ["scan", "--json", "--min-idle-days", "7", "--root", "/Users/demo/Development", "--root", "/Users/demo/work"])
    }

    @Test("a dry run never passes --yes")
    func dryRunArguments() throws {
        let args = try CLIEngine.applyArguments(planURL: URL(fileURLWithPath: "/tmp/p.json"), ids: ["a1", "b2"], dryRun: true)
        #expect(args == ["apply", "--plan", "/tmp/p.json", "--json", "a1", "b2"])
        #expect(!args.contains("--yes"))
    }

    @Test("a real run passes --yes and explicit IDs, never --all-safe")
    func realArguments() throws {
        let args = try CLIEngine.applyArguments(planURL: URL(fileURLWithPath: "/tmp/p.json"), ids: ["a1"], dryRun: false)
        #expect(args == ["apply", "--plan", "/tmp/p.json", "--json", "--yes", "a1"])
        #expect(!args.contains("--all-safe"))
    }

    @Test("IDs that look like flags or are empty are refused")
    func refusesFlagLikeIDs() {
        #expect(throws: EngineError.self) { try CLIEngine.applyArguments(planURL: URL(fileURLWithPath: "/p"), ids: ["--all-safe"], dryRun: true) }
        #expect(throws: EngineError.self) { try CLIEngine.applyArguments(planURL: URL(fileURLWithPath: "/p"), ids: [], dryRun: true) }
        #expect(throws: EngineError.self) { try CLIEngine.applyArguments(planURL: URL(fileURLWithPath: "/p"), ids: [""], dryRun: true) }
    }

    @Test("scan decodes stdout and keeps the raw document")
    func scanDecodes() async throws {
        let fake = try FakeCLI(script: "cat \(FakeCLI.fixturePath("plan.json"))")
        let report = try await CLIEngine(executableURL: fake.executable).scan(ScanOptions(roots: ["/r"], minIdleDays: 3))
        #expect(report.exitStatus == .ok)
        #expect(report.plan == (try Fixtures.plan()))
        #expect(report.rawJSON == (try Fixtures.data("plan.json")))
        #expect(try fake.receivedArguments == ["scan", "--json", "--min-idle-days", "3", "--root", "/r"])
    }

    @Test("scan exit 3 still returns the partial plan")
    func scanPermission() async throws {
        let fake = try FakeCLI(script: "cat \(FakeCLI.fixturePath("plan-permission-denied.json")); exit 3")
        let report = try await CLIEngine(executableURL: fake.executable).scan(.default)
        #expect(report.exitStatus == .permissionDenied)
        #expect(report.plan.hasPermissionErrors)
    }

    @Test("scan exit 1 throws a usage error carrying stderr")
    func scanUsage() async throws {
        let fake = try FakeCLI(script: "echo 'devsweep: bad flag' >&2; exit 1")
        await #expect(throws: EngineError.usage("devsweep: bad flag")) {
            try await CLIEngine(executableURL: fake.executable).scan(.default)
        }
    }

    @Test("scan with unreadable output throws invalidOutput")
    func scanGarbage() async throws {
        let fake = try FakeCLI(script: "echo 'not json'")
        await #expect(throws: EngineError.self) { try await CLIEngine(executableURL: fake.executable).scan(.default) }
    }

    @Test("a missing binary throws launchFailed")
    func missingBinary() async {
        await #expect(throws: EngineError.self) {
            try await CLIEngine(executableURL: URL(fileURLWithPath: "/nonexistent/devsweep")).scan(.default)
        }
    }

    @Test("apply streams every event, then the exit status")
    func applyStreams() async throws {
        let fake = try FakeCLI(script: "cat \(FakeCLI.fixturePath("apply-mixed.ndjson")); exit 4")
        var events: [ApplyEvent] = []
        for try await e in CLIEngine(executableURL: fake.executable).apply(planURL: URL(fileURLWithPath: "/tmp/p.json"), ids: ["abc"], dryRun: false) {
            events.append(e)
        }
        #expect(Array(events.dropLast()) == (try Fixtures.events("apply-mixed.ndjson")))
        #expect(events.last == .exited(.failed))
        #expect(try fake.receivedArguments == ["apply", "--plan", "/tmp/p.json", "--json", "--yes", "abc"])
    }

    @Test("apply exit 1 finishes the stream with a usage error")
    func applyUsage() async throws {
        let fake = try FakeCLI(script: "echo 'unsupported plan schema_version 2' >&2; exit 1")
        await #expect(throws: EngineError.usage("unsupported plan schema_version 2")) {
            for try await _ in CLIEngine(executableURL: fake.executable).apply(planURL: URL(fileURLWithPath: "/p"), ids: ["a"], dryRun: true) {}
        }
    }

    @Test("events arrive while the process is still running, and cancelling terminates it")
    func incrementalAndCancellable() async throws {
        let pidFile = FileManager.default.temporaryDirectory.appending(path: "devsweep-pid-\(UUID().uuidString)")
        let fake = try FakeCLI(script: """
        echo $$ > '\(pidFile.path)'
        echo '{"event":"start","total":2,"dry_run":true}'
        sleep 30
        echo '{"event":"done","removed":0,"would_remove":0,"skipped":0,"failed":0,"freed_bytes":0,"dry_run":true}'
        """)
        let clock = ContinuousClock()
        let began = clock.now
        let stream = CLIEngine(executableURL: fake.executable).apply(planURL: URL(fileURLWithPath: "/p"), ids: ["a"], dryRun: true)
        let received = EventBox()
        let consumer = Task {
            for try await e in stream { await received.add(e) }
        }
        var first: ApplyEvent?
        for _ in 0..<100 where first == nil {
            try await Task.sleep(for: .milliseconds(50))
            first = await received.events.first
        }
        #expect(first == .start(total: 2, dryRun: true))
        #expect(clock.now - began < .seconds(10))

        // Cancelling the consumer must terminate the child.
        consumer.cancel()
        let pid = try #require(Int32(String(contentsOf: pidFile, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)))
        var alive = true
        for _ in 0..<50 where alive {
            try await Task.sleep(for: .milliseconds(100))
            alive = kill(pid, 0) == 0
        }
        #expect(!alive, "child process \(pid) still running after cancellation")
    }
}

extension FakeCLI {
    static func fixturePath(_ name: String) -> String { "'" + Fixtures.directory.appending(path: name).path + "'" }
}

actor EventBox {
    private(set) var events: [ApplyEvent] = []
    func add(_ e: ApplyEvent) { events.append(e) }
}

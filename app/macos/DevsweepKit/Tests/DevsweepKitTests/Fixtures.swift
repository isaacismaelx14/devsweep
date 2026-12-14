import Foundation
@testable import DevsweepKit

/// The shared golden files in `<repo>/contract/fixtures`.
enum Fixtures {
    static let directory: URL = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent() // DevsweepKitTests
        .deletingLastPathComponent() // Tests
        .deletingLastPathComponent() // DevsweepKit
        .deletingLastPathComponent() // macos
        .deletingLastPathComponent() // app
        .deletingLastPathComponent() // repo root
        .appending(path: "contract/fixtures")

    static func data(_ name: String) throws -> Data {
        try Data(contentsOf: directory.appending(path: name))
    }

    static func plan(_ name: String = "plan.json") throws -> Plan {
        try Plan.decode(from: data(name))
    }

    static func events(_ name: String) throws -> [ApplyEvent] {
        let text = try String(decoding: data(name), as: UTF8.self)
        return try text.split(separator: "\n").map { try ApplyEvent.decode(line: Data($0.utf8)) }
    }

    static func allFiles(withExtension ext: String) throws -> [URL] {
        let enumerator = FileManager.default.enumerator(at: directory, includingPropertiesForKeys: nil)
        var urls: [URL] = []
        while let url = enumerator?.nextObject() as? URL {
            if url.pathExtension == ext { urls.append(url) }
        }
        return urls.sorted { $0.path < $1.path }
    }
}

func candidate(
    id: String = "0000000000000000",
    kind: CandidateKind = .nodeModules,
    path: String = "/Users/demo/Development/app/node_modules",
    bytes: Int64 = 1_000,
    reason: String = "owner idle 4 days, not in use",
    verdict: Verdict = .safe,
    evidence: [String] = [],
    runner: Runner? = nil
) -> Candidate {
    Candidate(id: id, kind: kind, path: path, bytes: bytes, reason: reason, verdict: verdict, evidence: evidence, runner: runner)
}

func plan(_ candidates: [Candidate], errors: [ScanError] = []) -> Plan {
    Plan(
        schemaVersion: 1,
        generatedAt: Date(timeIntervalSince1970: 1_800_000_000),
        roots: ["/Users/demo/Development"],
        minIdleDays: 3,
        candidates: candidates,
        totals: Totals(reclaimableBytes: candidates.filter { $0.verdict == .safe }.reduce(0) { $0 + $1.bytes }, byKind: [:]),
        errors: errors
    )
}

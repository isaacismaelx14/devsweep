import Foundation

public enum ContractError: Error, Equatable, Sendable {
    case unsupportedSchemaVersion(Int)
}

/// The document printed by `devsweep scan --json` (see contract/README.md).
public struct Plan: Codable, Equatable, Sendable {
    /// The highest plan schema this client understands.
    public static let supportedSchemaVersion = 1

    public var schemaVersion: Int
    public var generatedAt: Date
    public var roots: [String]
    public var minIdleDays: Int
    public var candidates: [Candidate]
    public var totals: Totals
    public var errors: [ScanError]

    public init(schemaVersion: Int, generatedAt: Date, roots: [String], minIdleDays: Int, candidates: [Candidate], totals: Totals, errors: [ScanError]) {
        self.schemaVersion = schemaVersion
        self.generatedAt = generatedAt
        self.roots = roots
        self.minIdleDays = minIdleDays
        self.candidates = candidates
        self.totals = totals
        self.errors = errors
    }

    enum CodingKeys: String, CodingKey {
        case schemaVersion = "schema_version"
        case generatedAt = "generated_at"
        case roots
        case minIdleDays = "min_idle_days"
        case candidates, totals, errors
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        schemaVersion = try c.decode(Int.self, forKey: .schemaVersion)
        guard schemaVersion <= Plan.supportedSchemaVersion else {
            throw ContractError.unsupportedSchemaVersion(schemaVersion)
        }
        generatedAt = try c.decode(Date.self, forKey: .generatedAt)
        roots = try c.decodeIfPresent([String].self, forKey: .roots) ?? []
        minIdleDays = try c.decodeIfPresent(Int.self, forKey: .minIdleDays) ?? 0
        candidates = try c.decodeIfPresent([Candidate].self, forKey: .candidates) ?? []
        totals = try c.decodeIfPresent(Totals.self, forKey: .totals) ?? Totals(reclaimableBytes: 0, byKind: [:])
        errors = try c.decodeIfPresent([ScanError].self, forKey: .errors) ?? []
    }

    public static func decode(from data: Data) throws -> Plan {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return try decoder.decode(Plan.self, from: data)
    }

    public var hasPermissionErrors: Bool { errors.contains { $0.kind == .permission } }

    public func candidate(id: String) -> Candidate? { candidates.first { $0.id == id } }
}

public struct Candidate: Codable, Equatable, Hashable, Identifiable, Sendable {
    public var id: String
    public var kind: CandidateKind
    public var path: String
    public var bytes: Int64
    public var reason: String
    public var verdict: Verdict
    public var evidence: [String]
    public var runner: Runner?

    public init(id: String, kind: CandidateKind, path: String, bytes: Int64, reason: String, verdict: Verdict, evidence: [String], runner: Runner? = nil) {
        self.id = id
        self.kind = kind
        self.path = path
        self.bytes = bytes
        self.reason = reason
        self.verdict = verdict
        self.evidence = evidence
        self.runner = runner
    }

    enum CodingKeys: String, CodingKey {
        case id, kind, path, bytes, reason, verdict, evidence, runner
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.decode(CandidateKind.self, forKey: .kind)
        path = try c.decode(String.self, forKey: .path)
        bytes = try c.decodeIfPresent(Int64.self, forKey: .bytes) ?? 0
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        verdict = try c.decode(Verdict.self, forKey: .verdict)
        evidence = try c.decodeIfPresent([String].self, forKey: .evidence) ?? []
        runner = try c.decodeIfPresent(Runner.self, forKey: .runner)
    }
}

/// The pnpm that would prune a safe `pnpm_store` candidate.
public struct Runner: Codable, Equatable, Hashable, Sendable {
    public var exec: String
    public var version: String
    public var corepack: Bool
    public var active: Bool
    public var storePath: String

    public init(exec: String, version: String, corepack: Bool, active: Bool, storePath: String) {
        self.exec = exec
        self.version = version
        self.corepack = corepack
        self.active = active
        self.storePath = storePath
    }

    enum CodingKeys: String, CodingKey {
        case exec, version, corepack, active
        case storePath = "store_path"
    }
}

public struct Totals: Codable, Equatable, Sendable {
    public var reclaimableBytes: Int64
    /// Keyed by the raw kind string so kinds this client does not know survive decoding.
    public var byKind: [String: Int64]

    public init(reclaimableBytes: Int64, byKind: [String: Int64]) {
        self.reclaimableBytes = reclaimableBytes
        self.byKind = byKind
    }

    enum CodingKeys: String, CodingKey {
        case reclaimableBytes = "reclaimable_bytes"
        case byKind = "by_kind"
    }

    public func bytes(for kind: CandidateKind) -> Int64 { byKind[kind.rawValue] ?? 0 }
}

public struct ScanError: Codable, Equatable, Hashable, Sendable {
    public var path: String
    public var kind: ScanErrorKind
    public var message: String

    public init(path: String, kind: ScanErrorKind, message: String) {
        self.path = path
        self.kind = kind
        self.message = message
    }
}

import Foundation

/// A string enum from the contract that must survive values a newer CLI adds.
/// Unknown values decode into an explicit `.unknown(String)` case instead of failing,
/// as required by the contract's versioning rule (additive changes keep schema_version).
public protocol OpenEnum: RawRepresentable, Codable, Hashable, Sendable where RawValue == String {
    init(rawValue: String)
}

extension OpenEnum {
    public init(from decoder: any Decoder) throws {
        self.init(rawValue: try decoder.singleValueContainer().decode(String.self))
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

public enum CandidateKind: OpenEnum, Identifiable {
    case worktree, nodeModules, cache, pnpmStore, nvmNode
    case unknown(String)

    /// Every kind this client knows, in the CLI's stable order.
    public static let known: [CandidateKind] = [.worktree, .nodeModules, .cache, .pnpmStore, .nvmNode]

    public init(rawValue: String) {
        switch rawValue {
        case "worktree": self = .worktree
        case "node_modules": self = .nodeModules
        case "cache": self = .cache
        case "pnpm_store": self = .pnpmStore
        case "nvm_node": self = .nvmNode
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .worktree: "worktree"
        case .nodeModules: "node_modules"
        case .cache: "cache"
        case .pnpmStore: "pnpm_store"
        case .nvmNode: "nvm_node"
        case .unknown(let raw): raw
        }
    }

    public var id: String { rawValue }
}

public enum Verdict: OpenEnum {
    case safe, keep, needsReview
    case unknown(String)

    public init(rawValue: String) {
        switch rawValue {
        case "safe": self = .safe
        case "keep": self = .keep
        case "needs_review": self = .needsReview
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .safe: "safe"
        case .keep: "keep"
        case .needsReview: "needs_review"
        case .unknown(let raw): raw
        }
    }

    /// Only the literal `safe` verdict may ever be applied.
    public var isSafe: Bool { self == .safe }
}

public enum ScanErrorKind: OpenEnum {
    case permission, notFound, other
    case unknown(String)

    public init(rawValue: String) {
        switch rawValue {
        case "permission": self = .permission
        case "not_found": self = .notFound
        case "other": self = .other
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .permission: "permission"
        case .notFound: "not_found"
        case .other: "other"
        case .unknown(let raw): raw
        }
    }
}

public enum ApplyStatus: OpenEnum {
    case wouldRemove, removed, skipped, failed
    case unknown(String)

    public init(rawValue: String) {
        switch rawValue {
        case "would_remove": self = .wouldRemove
        case "removed": self = .removed
        case "skipped": self = .skipped
        case "failed": self = .failed
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .wouldRemove: "would_remove"
        case .removed: "removed"
        case .skipped: "skipped"
        case .failed: "failed"
        case .unknown(let raw): raw
        }
    }

    /// True for the statuses that mean the candidate was (or would be) reclaimed.
    public var isSuccess: Bool { self == .removed || self == .wouldRemove }
}

import Foundation

/// Byte sizes in decimal units (1 kB = 1000 B), as Finder and the CLI show them.
public enum ByteCount {
    public struct Parts: Equatable, Sendable {
        public var value: String
        public var unit: String
        /// The numeric value shown, for `.numericText(value:)` transitions.
        public var number: Double
    }

    private static let units = ["kB", "MB", "GB", "TB", "PB"]

    public static func parts(_ bytes: Int64) -> Parts {
        guard bytes >= 1000 else { return Parts(value: "\(max(bytes, 0))", unit: "B", number: Double(max(bytes, 0))) }
        var value = Double(bytes)
        var index = -1
        while value >= 1000, index < units.count - 1 {
            value /= 1000
            index += 1
        }
        var rounded = value >= 100 ? value.rounded() : (value * 10).rounded() / 10
        if rounded >= 1000, index < units.count - 1 {
            rounded = (rounded / 1000 * 10).rounded() / 10
            index += 1
        }
        let text = rounded >= 100 ? String(Int(rounded)) : String(format: "%.1f", rounded)
        return Parts(value: text, unit: units[index], number: rounded)
    }

    public static func string(_ bytes: Int64) -> String {
        let p = parts(bytes)
        return "\(p.value) \(p.unit)"
    }
}

public enum PathDisplay {
    /// Replaces the home directory prefix with `~`.
    public static func abbreviate(_ path: String, home: String = NSHomeDirectory()) -> String {
        let home = home.hasSuffix("/") ? String(home.dropLast()) : home
        guard !home.isEmpty else { return path }
        if path == home { return "~" }
        if path.hasPrefix(home + "/") { return "~" + path.dropFirst(home.count) }
        return path
    }
}

public enum RelativeTime {
    public static func string(from date: Date, now: Date = Date()) -> String {
        let seconds = now.timeIntervalSince(date)
        switch seconds {
        case ..<60: return "just now"
        case ..<3_600: return "\(Int(seconds / 60)) min ago"
        case ..<86_400: return "\(Int(seconds / 3_600)) h ago"
        default: return "\(Int(seconds / 86_400)) d ago"
        }
    }
}

extension CandidateKind {
    public var displayName: String {
        switch self {
        case .worktree: "Worktrees"
        case .nodeModules: "node_modules"
        case .cache: "Tool caches"
        case .pnpmStore: "pnpm stores"
        case .nvmNode: "Node versions"
        case .unknown(let raw): raw
        }
    }
}

extension Candidate {
    private var lastComponent: String { (path as NSString).lastPathComponent }

    private enum KnownCache: CaseIterable {
        case npm, uv, bun, homebrew, derivedData

        var suffix: String {
            switch self {
            case .npm: "/.npm/_cacache"
            case .uv: "/.cache/uv"
            case .bun: "/.bun/install/cache"
            case .homebrew: "/Library/Caches/Homebrew"
            case .derivedData: "/Library/Developer/Xcode/DerivedData"
            }
        }

        var title: String {
            switch self {
            case .npm: "npm cache"
            case .uv: "uv cache"
            case .bun: "bun cache"
            case .homebrew: "Homebrew cache"
            case .derivedData: "Xcode DerivedData"
            }
        }
    }

    private var knownCache: KnownCache? { KnownCache.allCases.first { path.hasSuffix($0.suffix) } }

    /// A short, human name for lists.
    public var title: String {
        switch kind {
        case .worktree: return lastComponent
        case .nodeModules: return ((path as NSString).deletingLastPathComponent as NSString).lastPathComponent
        case .nvmNode: return "Node \(lastComponent)"
        case .pnpmStore: return "pnpm store \(lastComponent)"
        case .cache:
            if let known = knownCache { return known.title }
            return reason.replacingOccurrences(of: " cache", with: "")
        case .unknown: return lastComponent
        }
    }

    /// Days since last activity, parsed from the CLI's own wording.
    public var idleDays: Int? {
        if let days = Self.firstInt(in: reason, pattern: #"idle (\d+) days?"#) { return days }
        for line in evidence {
            if let days = Self.firstInt(in: line, pattern: #"idle (\d+) days?"#) ?? Self.firstInt(in: line, pattern: #"\((\d+) days? ago"#) {
                return days
            }
        }
        return nil
    }

    public var idleText: String? {
        guard let days = idleDays else { return nil }
        switch days {
        case 0: return "Active today"
        case 1: return "Idle 1 day"
        default: return "Idle \(days) days"
        }
    }

    /// Evidence lines the CLI marks with `warning:`; to be highlighted before acting.
    public var warnings: [String] {
        evidence.compactMap { line in
            guard line.hasPrefix("warning:") else { return nil }
            return line.dropFirst("warning:".count).trimmingCharacters(in: .whitespaces)
        }
    }

    /// Display-only description of what `apply` does for this kind. The CLI decides;
    /// the dry run's reason is the authoritative wording.
    public var plannedAction: String {
        switch kind {
        case .worktree: return "git worktree remove (branch kept)"
        case .nodeModules: return "Delete node_modules"
        case .nvmNode: return "nvm uninstall \(lastComponent)"
        case .pnpmStore:
            if let runner { return "pnpm store prune (pnpm \(runner.version))" }
            return "pnpm store prune"
        case .cache:
            switch knownCache {
            case .npm: return "npm cache clean --force"
            case .uv: return "uv cache prune"
            case .homebrew: return "brew cleanup -s --prune=all"
            case .bun, .derivedData, nil: return "Empty the cache folder"
            }
        case .unknown: return "Handled by devsweep"
        }
    }

    private static func firstInt(in text: String, pattern: String) -> Int? {
        guard let regex = try? NSRegularExpression(pattern: pattern),
              let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
              let range = Range(match.range(at: 1), in: text) else { return nil }
        return Int(text[range])
    }
}

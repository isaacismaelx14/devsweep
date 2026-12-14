import Foundation

/// Periodic background scans. They only scan and notify; they never clean.
public enum ScanInterval: String, CaseIterable, Codable, Identifiable, Sendable {
    case off, daily, weekly

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .off: "Off"
        case .daily: "Daily"
        case .weekly: "Weekly"
        }
    }

    public var seconds: TimeInterval? {
        switch self {
        case .off: nil
        case .daily: 86_400
        case .weekly: 86_400 * 7
        }
    }

    public func isDue(lastScan: Date?, now: Date) -> Bool {
        guard let seconds else { return false }
        guard let lastScan else { return true }
        return now.timeIntervalSince(lastScan) >= seconds
    }
}

public struct NotificationText: Equatable, Sendable {
    public var title: String
    public var body: String

    /// Below this a background scan stays silent.
    public static let backgroundThreshold: Int64 = 1_000_000_000

    public static func backgroundScan(_ overview: PlanOverview) -> NotificationText? {
        guard overview.reclaimableBytes >= backgroundThreshold else { return nil }
        let items = overview.safeCount == 1 ? "1 safe item" : "\(overview.safeCount) safe items"
        return NotificationText(
            title: "\(ByteCount.string(overview.reclaimableBytes)) reclaimable",
            body: "\(items) across your projects. Review them in Devsweep; nothing is cleaned automatically."
        )
    }

    public static func cleanFinished(_ progress: ApplyProgress) -> NotificationText {
        var parts = ["\(progress.succeeded.count) cleaned"]
        if !progress.skipped.isEmpty { parts.append("\(progress.skipped.count) skipped") }
        if !progress.failed.isEmpty { parts.append("\(progress.failed.count) failed") }
        return NotificationText(title: "Freed \(ByteCount.string(progress.freedBytes))", body: parts.joined(separator: ", ") + ".")
    }
}

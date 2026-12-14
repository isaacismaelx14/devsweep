import Foundation
import Testing
@testable import DevsweepKit

@Suite("Formatting")
struct FormattingTests {
    @Test("bytes use decimal units like Finder", arguments: [
        (Int64(0), "0 B"),
        (Int64(999), "999 B"),
        (Int64(86_016), "86.0 kB"),
        (Int64(6_040_743_936), "6.0 GB"),
        (Int64(1_799_188_480), "1.8 GB"),
        (Int64(480_833_536), "481 MB"),
        (Int64(17_846_013_952), "17.8 GB"),
        (Int64(99_950_000), "100 MB"),
        (Int64(2_000_000_000_000), "2.0 TB"),
    ])
    func bytes(value: Int64, expected: String) {
        #expect(ByteCount.string(value) == expected)
    }

    @Test("bytes split into value and unit for the hero number")
    func parts() {
        let parts = ByteCount.parts(17_846_013_952)
        #expect(parts.value == "17.8")
        #expect(parts.unit == "GB")
        #expect(parts.number == 17.8)
    }

    @Test("paths under home are abbreviated with a tilde")
    func abbreviate() {
        #expect(PathDisplay.abbreviate("/Users/demo/Development/x", home: "/Users/demo") == "~/Development/x")
        #expect(PathDisplay.abbreviate("/Users/demo", home: "/Users/demo") == "~")
        #expect(PathDisplay.abbreviate("/Users/demolition/x", home: "/Users/demo") == "/Users/demolition/x")
        #expect(PathDisplay.abbreviate("/opt/x", home: "/Users/demo/") == "/opt/x")
    }

    @Test("candidate titles are short and specific")
    func titles() {
        #expect(candidate(kind: .worktree, path: "/Users/demo/Development/work/api-worktrees/cr-1137").title == "cr-1137")
        #expect(candidate(kind: .nodeModules, path: "/Users/demo/Development/work/api-worktrees/captions/node_modules").title == "captions")
        #expect(candidate(kind: .nvmNode, path: "/Users/demo/.nvm/versions/node/v22.13.1").title == "Node v22.13.1")
        #expect(candidate(kind: .pnpmStore, path: "/Users/demo/Library/pnpm/store/v10").title == "pnpm store v10")
        #expect(candidate(kind: .cache, path: "/Users/demo/.npm/_cacache").title == "npm cache")
        #expect(candidate(kind: .cache, path: "/Users/demo/.cache/uv").title == "uv cache")
        #expect(candidate(kind: .cache, path: "/Users/demo/.bun/install/cache").title == "bun cache")
        #expect(candidate(kind: .cache, path: "/Users/demo/Library/Caches/Homebrew").title == "Homebrew cache")
        #expect(candidate(kind: .cache, path: "/Users/demo/Library/Developer/Xcode/DerivedData").title == "Xcode DerivedData")
        #expect(candidate(kind: .cache, path: "/Users/demo/.cache/zig", reason: "zig cache").title == "zig")
    }

    @Test("idle days come from the reason, then the evidence")
    func idle() {
        #expect(candidate(reason: "clean, unlocked, unused, idle 25 days").idleDays == 25)
        #expect(candidate(reason: "owner idle 1 day, not in use").idleDays == 1)
        #expect(candidate(reason: "unused", evidence: ["bin/node last accessed 2026-11-26 (18 days ago; weak signal)"]).idleDays == 18)
        #expect(candidate(reason: "bun cache", evidence: ["bun cache; regenerated on demand"]).idleDays == nil)
    }

    @Test("idle text reads naturally")
    func idleText() {
        #expect(candidate(reason: "idle 0 days").idleText == "Active today")
        #expect(candidate(reason: "idle 1 days").idleText == "Idle 1 day")
        #expect(candidate(reason: "idle 25 days").idleText == "Idle 25 days")
        #expect(candidate(reason: "cache").idleText == nil)
    }

    @Test("warnings are the evidence lines marked warning:")
    func warnings() {
        let c = candidate(evidence: ["runner: pnpm", "warning: pnpm 10 prune may empty this store", "fine"])
        #expect(c.warnings == ["pnpm 10 prune may empty this store"])
    }

    @Test("planned actions describe what apply will run")
    func actions() {
        #expect(candidate(kind: .worktree, path: "/d/wt").plannedAction == "git worktree remove (branch kept)")
        #expect(candidate(kind: .nodeModules).plannedAction == "Delete node_modules")
        #expect(candidate(kind: .nvmNode, path: "/Users/demo/.nvm/versions/node/v22.13.1").plannedAction == "nvm uninstall v22.13.1")
        let runner = Runner(exec: "/x/pnpm", version: "10.33.0", corepack: false, active: false, storePath: "/s")
        #expect(candidate(kind: .pnpmStore, runner: runner).plannedAction == "pnpm store prune (pnpm 10.33.0)")
        #expect(candidate(kind: .cache, path: "/Users/demo/.npm/_cacache").plannedAction == "npm cache clean --force")
        #expect(candidate(kind: .cache, path: "/Users/demo/.cache/uv").plannedAction == "uv cache prune")
        #expect(candidate(kind: .cache, path: "/Users/demo/Library/Caches/Homebrew").plannedAction == "brew cleanup -s --prune=all")
        #expect(candidate(kind: .cache, path: "/Users/demo/.bun/install/cache").plannedAction == "Empty the cache folder")
        #expect(candidate(kind: .unknown("docker_image")).plannedAction == "Handled by devsweep")
    }

    @Test("relative times are short")
    func relative() {
        let now = Date(timeIntervalSince1970: 1_000_000)
        #expect(RelativeTime.string(from: now.addingTimeInterval(-20), now: now) == "just now")
        #expect(RelativeTime.string(from: now.addingTimeInterval(-60 * 5), now: now) == "5 min ago")
        #expect(RelativeTime.string(from: now.addingTimeInterval(-3_600 * 3), now: now) == "3 h ago")
        #expect(RelativeTime.string(from: now.addingTimeInterval(-86_400 * 2), now: now) == "2 d ago")
        #expect(RelativeTime.string(from: now.addingTimeInterval(30), now: now) == "just now")
    }

    @Test("kinds have display names")
    func kindNames() {
        #expect(CandidateKind.known.map(\.displayName) == ["Worktrees", "node_modules", "Tool caches", "pnpm stores", "Node versions"])
        #expect(CandidateKind.unknown("docker_image").displayName == "docker_image")
    }
}

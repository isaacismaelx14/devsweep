import Testing
@testable import DevsweepKit

@MainActor
private final class FakeUpdater: AppUpdating {
    var canCheckForUpdates: Bool
    var automaticallyChecksForUpdates: Bool {
        didSet { writes += 1 }
    }
    var onChange: (@MainActor () -> Void)?
    private(set) var checks = 0
    private(set) var writes = 0

    init(canCheck: Bool = true, automatic: Bool = false) {
        canCheckForUpdates = canCheck
        automaticallyChecksForUpdates = automatic
    }

    func checkForUpdates() { checks += 1 }
}

@MainActor
@Suite("Update controller")
struct UpdateControllerTests {
    @Test("starts from the updater's state")
    func initialState() {
        let controller = UpdateController(updater: FakeUpdater(canCheck: true, automatic: true))
        #expect(controller.canCheck)
        #expect(controller.automaticChecks)
    }

    @Test("checking calls the updater once")
    func check() {
        let updater = FakeUpdater()
        UpdateController(updater: updater).checkNow()
        #expect(updater.checks == 1)
    }

    @Test("checking does nothing while the updater cannot check")
    func checkWhileBusy() {
        let updater = FakeUpdater(canCheck: false)
        UpdateController(updater: updater).checkNow()
        #expect(updater.checks == 0)
    }

    @Test("the toggle writes through to the updater")
    func toggleWritesThrough() {
        let updater = FakeUpdater(automatic: false)
        let controller = UpdateController(updater: updater)
        controller.automaticChecks = true
        #expect(updater.automaticallyChecksForUpdates)
    }

    @Test("a change reported by the updater is mirrored without writing back")
    func mirrorsWithoutLooping() {
        let updater = FakeUpdater(canCheck: true, automatic: false)
        let controller = UpdateController(updater: updater)
        updater.canCheckForUpdates = false
        updater.automaticallyChecksForUpdates = true
        let writesBefore = updater.writes
        updater.onChange?()
        #expect(!controller.canCheck)
        #expect(controller.automaticChecks)
        #expect(updater.writes == writesBefore)
    }

    @Test("the disabled updater, used by demo mode and tests, never checks and never enables itself")
    func noUpdater() {
        let controller = UpdateController(updater: NoUpdater())
        #expect(!controller.canCheck)
        controller.checkNow()
        controller.automaticChecks = true
        #expect(controller.automaticChecks == true)
        #expect(!controller.canCheck)
    }
}

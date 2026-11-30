import XCTest
@testable import BowtieKit

/// Mirrors web idleModel.test.ts / recoveryModel.test.ts.
final class IdleWatchTests: XCTestCase {
    private let t0 = Date(timeIntervalSince1970: 1_700_000_000)

    func testPlayingAsksAfterFourHoursThenStops() {
        XCTAssertNil(IdleWatch.remaining(now: t0 + 4 * 3600 - 1, lastActivity: t0, pausedSince: nil))
        XCTAssertEqual(IdleWatch.remaining(now: t0 + 4 * 3600, lastActivity: t0, pausedSince: nil), 60)
        XCTAssertEqual(IdleWatch.remaining(now: t0 + 4 * 3600 + 90, lastActivity: t0, pausedSince: nil), 0)
    }

    func testPausedAsksAfterFifteenMinutesAndInputAfterThePauseCounts() {
        XCTAssertEqual(IdleWatch.remaining(now: t0 + 1 + 900, lastActivity: t0, pausedSince: t0 + 1), 60)
        XCTAssertNil(IdleWatch.remaining(now: t0 + 910, lastActivity: t0 + 20, pausedSince: t0))
    }

    func testPromptText() {
        XCTAssertEqual(IdleWatch.promptText(remaining: 41.2), "Stopping in 42 s to free the tuner.")
    }

    func testRecoveryAllowsTwoRestartsAndRefillsAfterAQuietMinute() {
        var budget = RecoveryBudget()
        XCTAssertTrue(budget.allowRestart(now: t0))
        XCTAssertTrue(budget.allowRestart(now: t0 + 1))
        XCTAssertFalse(budget.allowRestart(now: t0 + 2))
        XCTAssertTrue(budget.allowRestart(now: t0 + 2 + RecoveryBudget.resetAfter))
        budget.reset()
        XCTAssertTrue(budget.allowRestart(now: t0))
    }
}

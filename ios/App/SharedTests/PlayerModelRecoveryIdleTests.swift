import XCTest
import BowtieKit
@testable import Bowtie

/// Automatic recovery, letting go of the tuner on errors, and "Still watching?".
@MainActor
final class PlayerModelRecoveryIdleTests: XCTestCase {
    private final class Counter: @unchecked Sendable {
        private let lock = NSLock()
        private var value = 0
        func next() -> Int {
            lock.lock()
            defer { lock.unlock() }
            value += 1
            return value
        }
    }

    private final class FakeNow {
        var date = Date(timeIntervalSince1970: 1_700_000_000)
    }

    private var store: InMemorySessionStore!
    private var clock: ManualClock!
    private var fakeNow: FakeNow!

    override func setUp() {
        super.setUp()
        StubURLProtocol.reset()
        store = InMemorySessionStore()
        clock = ManualClock()
        fakeNow = FakeNow()
        let creates = Counter()
        StubURLProtocol.handler = { request in
            if request.httpMethod == "POST", request.url?.path == "/api/v1/sessions" {
                let n = creates.next()
                return (200, SharedFixtures.createdSessionJSON(
                    viewerId: "viewer-\(n)",
                    playlistUrl: "/api/v1/stream/viewer-\(n)/index.m3u8?token=abc"
                ), [:])
            }
            return (204, Data(), [:])
        }
    }

    override func tearDown() {
        StubURLProtocol.reset()
        super.tearDown()
    }

    private func makeModel() -> PlayerModel {
        let fakeNow = fakeNow!
        return PlayerModel(
            client: BowtieClient(
                server: SharedFixtures.baseURL,
                store: store,
                urlSession: SharedFixtures.makeStubSession()
            ),
            caps: SharedFixtures.sampleCaps,
            debounce: .milliseconds(400),
            clock: clock,
            heartbeatInterval: .zero,
            now: { fakeNow.date }
        )
    }

    private func waitUntil(timeout: Duration = .seconds(5), _ condition: @escaping () -> Bool) async {
        let deadline = ContinuousClock.now.advanced(by: timeout)
        while !condition() && ContinuousClock.now < deadline {
            try? await Task.sleep(for: .milliseconds(5))
        }
    }

    /// Run `work` (which starts a session) through the debounce.
    private func throughDebounce(_ model: PlayerModel, _ work: @escaping @MainActor () async -> Void) async {
        let task = Task { await work() }
        await waitUntil { model.state == .starting && self.clock.pendingWaiterCount > 0 }
        clock.advance(by: .milliseconds(400))
        await task.value
    }

    private func viewerId(_ model: PlayerModel) -> String? {
        if case .playing(let s) = model.state { return s.viewerId }
        return nil
    }

    private func deleted(_ viewerId: String) -> Bool {
        sessionDeleteRequests().contains { $0.url?.path == "/api/v1/sessions/\(viewerId)" }
    }

    func testPlaybackFailureOpensANewSessionTwiceThenFailsAndFreesTheTuner() async {
        let model = makeModel()
        await throughDebounce(model) { await model.play(channel: SharedFixtures.sampleChannel) }
        XCTAssertEqual(viewerId(model), "viewer-1")

        await throughDebounce(model) { await model.playbackFailed() }
        XCTAssertEqual(viewerId(model), "viewer-2")
        XCTAssertFalse(model.isReconnecting)
        XCTAssertTrue(deleted("viewer-1"))

        await throughDebounce(model) { await model.playbackFailed() }
        XCTAssertEqual(viewerId(model), "viewer-3")

        await model.playbackFailed()
        XCTAssertEqual(model.state, .failed(PlayerModel.stallFailedMessage))
        XCTAssertFalse(model.stoppedForIdle)
        await waitUntil { self.deleted("viewer-3") }
        XCTAssertTrue(deleted("viewer-3"))

        // Try again starts over with a fresh budget.
        await throughDebounce(model) { await model.retry() }
        await throughDebounce(model) { await model.playbackFailed() }
        XCTAssertEqual(viewerId(model), "viewer-5")
        await model.stop()
    }

    func testReconnectingTextWhileTheNewSessionStarts() async {
        let model = makeModel()
        await throughDebounce(model) { await model.play(channel: SharedFixtures.sampleChannel) }
        let task = Task { await model.playbackFailed() }
        await waitUntil { model.state == .starting }
        XCTAssertTrue(model.isReconnecting)
        XCTAssertEqual(model.startingText, "Reconnecting…")
        await waitUntil { self.clock.pendingWaiterCount > 0 }
        clock.advance(by: .milliseconds(400))
        await task.value
        XCTAssertFalse(model.isReconnecting)
        await model.stop()
    }

    func testPausedFifteenMinutesAsksThenStopsAndFreesTheTuner() async {
        let model = makeModel()
        await throughDebounce(model) { await model.play(channel: SharedFixtures.sampleChannel) }
        model.setPaused(true)

        fakeNow.date += IdleWatch.pausedPromptAfter - 1
        model.tickIdle()
        XCTAssertNil(model.idlePromptRemaining)

        fakeNow.date += 1
        model.tickIdle()
        XCTAssertEqual(model.idlePromptRemaining, 60)

        // A stray tap doesn't answer it.
        model.noteActivity()
        fakeNow.date += 60
        model.tickIdle()
        XCTAssertEqual(model.state, .failed(IdleWatch.stoppedMessage))
        XCTAssertTrue(model.stoppedForIdle)
        XCTAssertNil(model.idlePromptRemaining)
        await waitUntil { self.deleted("viewer-1") }
        XCTAssertTrue(deleted("viewer-1"))

        // Resume opens a new session.
        await throughDebounce(model) { await model.retry() }
        XCTAssertEqual(viewerId(model), "viewer-2")
        XCTAssertFalse(model.stoppedForIdle)
        await model.stop()
    }

    func testKeepWatchingAndInputStartTheClockOver() async {
        let model = makeModel()
        await throughDebounce(model) { await model.play(channel: SharedFixtures.sampleChannel) }

        fakeNow.date += 3 * 3600
        model.noteActivity()
        fakeNow.date += 3 * 3600
        model.tickIdle()
        XCTAssertNil(model.idlePromptRemaining)

        fakeNow.date += 3600
        model.tickIdle()
        XCTAssertNotNil(model.idlePromptRemaining)
        model.keepWatching()
        XCTAssertNil(model.idlePromptRemaining)
        fakeNow.date += 300
        model.tickIdle()
        XCTAssertEqual(viewerId(model), "viewer-1")
        await model.stop()
    }
}

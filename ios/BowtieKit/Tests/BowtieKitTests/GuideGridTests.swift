import XCTest
@testable import BowtieKit

final class GuideGridTests: XCTestCase {
    private let utc = TimeZone(identifier: "UTC")!
    private let channel = Channel(id: 5, guideNumber: "5.1", name: "KSTP", logoUrl: "")
    private let now = TestFixtures.iso("2026-11-30T15:36:46Z")

    // 15:00–16:00 News, 16:00–16:30 Quiz, 16:30–18:00 Movie
    private let news = TestFixtures.program(start: "2026-11-30T15:00:00Z", stop: "2026-11-30T16:00:00Z", title: "News")
    private let quiz = TestFixtures.program(start: "2026-11-30T16:00:00Z", stop: "2026-11-30T16:30:00Z", title: "Quiz")
    private let movie = TestFixtures.program(start: "2026-11-30T16:30:00Z", stop: "2026-11-30T18:00:00Z", title: "Movie")
    private var row: [GuideProgram] { [news, quiz, movie] }

    private func program(
        _ p: GuideProgram,
        title: String? = nil,
        subtitle: String? = nil,
        description: String? = nil,
        recording: RecordingMark? = nil,
        locked: Bool? = nil,
        isNew: Bool? = nil
    ) -> GuideProgram {
        GuideProgram(
            start: p.start,
            stop: p.stop,
            title: title ?? p.title,
            subtitle: subtitle ?? p.subtitle,
            description: description ?? p.description,
            category: p.category,
            recording: recording,
            locked: locked,
            isNew: isNew
        )
    }

    func testSlotStartFloorsToTheHalfHour() {
        XCTAssertEqual(GuideGrid.slotStart(now), TestFixtures.iso("2026-11-30T15:30:00Z"))
        XCTAssertEqual(GuideGrid.slotStart(TestFixtures.iso("2026-11-30T15:30:00Z")), TestFixtures.iso("2026-11-30T15:30:00Z"))
        XCTAssertLessThanOrEqual(GuideGrid.window, 24 * 60 * 60)
    }

    func testPhase() {
        XCTAssertEqual(GuideGrid.phase(of: news, at: now), .now)
        XCTAssertEqual(GuideGrid.phase(of: quiz, at: now), .future)
        XCTAssertEqual(GuideGrid.phase(of: news, at: quiz.start), .past)
        XCTAssertEqual(GuideGrid.phase(of: quiz, at: quiz.start), .now)
    }

    func testCellsClipToTheView() {
        let cells = GuideGrid.cells(row, viewStart: TestFixtures.iso("2026-11-30T15:30:00Z"))
        XCTAssertEqual(cells.map(\.program.title), ["News", "Quiz", "Movie"])
        XCTAssertEqual(cells.map(\.offsetMinutes), [0, 30, 60])
        XCTAssertEqual(cells.map(\.widthMinutes), [30, 30, 60])
        XCTAssertTrue(cells[0].startsBefore)
        XCTAssertFalse(cells[1].startsBefore)
        XCTAssertTrue(cells[2].endsAfter)
    }

    func testSlotMarks() {
        let marks = GuideGrid.slotMarks(viewStart: TestFixtures.iso("2026-11-30T15:30:00Z"))
        XCTAssertEqual(marks.count, 4)
        XCTAssertEqual(marks.last, TestFixtures.iso("2026-11-30T17:00:00Z"))
    }

    func testPageRight() {
        let end = TestFixtures.iso("2026-11-30T21:30:00Z")
        let stay = GuideGrid.pageRight(programs: row, current: movie, viewStart: TestFixtures.iso("2026-11-30T15:30:00Z"), windowEnd: end)
        XCTAssertEqual(stay?.viewStart, TestFixtures.iso("2026-11-30T16:00:00Z"))
        XCTAssertEqual(stay?.focusStart, movie.start)
        let next = GuideGrid.pageRight(programs: row, current: quiz, viewStart: TestFixtures.iso("2026-11-30T14:30:00Z"), windowEnd: end)
        XCTAssertEqual(next?.focusStart, movie.start)
        XCTAssertNil(GuideGrid.pageRight(programs: row, current: movie, viewStart: TestFixtures.iso("2026-11-30T19:30:00Z"), windowEnd: end))
    }

    func testPageLeft() {
        let start = TestFixtures.iso("2026-11-30T15:30:00Z")
        let back = GuideGrid.pageLeft(programs: row, current: quiz, viewStart: TestFixtures.iso("2026-11-30T16:00:00Z"), windowStart: start)
        XCTAssertEqual(back?.viewStart, start)
        XCTAssertEqual(back?.focusStart, news.start)
        let stay = GuideGrid.pageLeft(programs: row, current: movie, viewStart: TestFixtures.iso("2026-11-30T17:00:00Z"), windowStart: start)
        XCTAssertEqual(stay?.focusStart, movie.start)
        XCTAssertNil(GuideGrid.pageLeft(programs: row, current: news, viewStart: start, windowStart: start))
    }

    func testBlockTitleAndMarks() {
        XCTAssertEqual(GuideGrid.blockTitle(news), "News")
        XCTAssertEqual(GuideGrid.blockTitle(program(news, isNew: true)), "News · New")
        XCTAssertEqual(GuideGrid.blockTitle(program(news, locked: true)), "Blocked")
        XCTAssertEqual(GuideGrid.blockTitle(program(news, title: "")), "No information")
        XCTAssertTrue(GuideGrid.isMarked(program(news, recording: RecordingMark(id: 1, state: "scheduled"))))
        XCTAssertFalse(GuideGrid.isMarked(program(news, recording: RecordingMark(id: 1, state: "failed"))))
    }

    func testOptionsOnAir() {
        let o = GuideGrid.options(
            channel: channel,
            program: program(news, subtitle: "Evening", description: "Headlines."),
            at: now,
            timeZone: utc
        )
        XCTAssertEqual(o.actions, [.watch, .record, .series])
        XCTAssertEqual(o.title, "News")
        XCTAssertEqual(o.lines, ["5.1 KSTP · Today 3:00 PM–4:00 PM", "Evening", "Headlines."])
    }

    func testOptionsTomorrow() {
        let late = TestFixtures.program(start: "2026-12-01T01:00:00Z", stop: "2026-12-01T02:00:00Z", title: "Late")
        let o = GuideGrid.options(channel: channel, program: late, at: now, timeZone: utc)
        XCTAssertEqual(o.actions, [.record, .series])
        XCTAssertEqual(o.lines.first, "5.1 KSTP · Tomorrow 1:00 AM–2:00 AM")
    }

    func testOptionsMarkedBusyEndedBlocked() {
        let marked = GuideGrid.options(channel: channel, program: program(news, recording: RecordingMark(id: 1, state: "recording")), at: now, timeZone: utc)
        XCTAssertEqual(marked.actions, [.watch, .series])
        XCTAssertTrue(marked.lines.contains("Recording now"))

        let busyChannel = Channel(id: 5, guideNumber: "5.1", name: "KSTP", logoUrl: "", watchable: false)
        let busy = GuideGrid.options(channel: busyChannel, program: news, at: now, timeZone: utc)
        XCTAssertEqual(busy.actions, [.record, .series])
        XCTAssertTrue(busy.lines.contains("All tuners are busy right now."))

        let ended = GuideGrid.options(channel: channel, program: news, at: TestFixtures.iso("2026-11-30T16:10:00Z"), timeZone: utc)
        XCTAssertEqual(ended.actions, [])
        XCTAssertTrue(ended.lines.contains("This program has ended."))

        let blocked = GuideGrid.options(channel: channel, program: program(news, description: "secret", locked: true), at: now, timeZone: utc)
        XCTAssertEqual(blocked.title, "Blocked by parental controls")
        XCTAssertEqual(blocked.actions, [.record, .series])
        XCTAssertFalse(blocked.lines.contains("secret"))
    }

    func testRowsPutFavoritesFirst() {
        let guide = [
            GuideChannel(channelId: 5, guideNumber: "5.1", name: "KSTP", logoUrl: "", favorite: false, programs: [quiz, news]),
            GuideChannel(channelId: 11, guideNumber: "11.1", name: "KARE", logoUrl: "", favorite: true, programs: []),
            GuideChannel(channelId: 9, guideNumber: "9.1", name: "KMSP", logoUrl: "", favorite: true, programs: [], watchable: false),
        ]
        let rows = GuideGrid.rows(guide)
        XCTAssertEqual(rows.map(\.id), [9, 11, 5])
        XCTAssertFalse(rows[0].channel.isWatchable)
        XCTAssertEqual(rows[2].programs.map(\.title), ["News", "Quiz"])
    }
}

@MainActor
final class GuideGridModelTests: XCTestCase {
    override func setUp() {
        super.setUp()
        StubURLProtocol.reset()
    }

    override func tearDown() {
        StubURLProtocol.reset()
        super.tearDown()
    }

    func testLoadsTwelveHoursFromTheHalfHour() async throws {
        let guideData = TestFixtures.guideJSON([
            (channelId: 1, number: "4.1", name: "WABC", programs: [
                (start: "2024-06-15T20:00:00Z", stop: "2024-06-15T21:00:00Z", title: "News"),
            ]),
        ])
        StubURLProtocol.handler = { request in
            if request.url?.path == "/api/v1/guide" {
                return (200, guideData, [:])
            }
            return (500, Data(), [:])
        }
        let client = BowtieClient(server: TestFixtures.baseURL, store: InMemorySessionStore(), urlSession: TestFixtures.makeStubSession())
        await client.setAccessTokenForTesting("access-1")
        let model = GuideGridModel(client: client, now: { TestFixtures.iso("2024-06-15T20:40:00Z") })

        await model.load()

        guard case .loaded(let rows, let start, let end) = model.state else {
            return XCTFail("expected loaded, got \(model.state)")
        }
        XCTAssertEqual(rows.map(\.id), [1])
        XCTAssertEqual(start, TestFixtures.iso("2024-06-15T20:30:00Z"))
        XCTAssertEqual(end, TestFixtures.iso("2024-06-16T08:30:00Z"))
        let query = StubURLProtocol.recorded.last { $0.url?.path == "/api/v1/guide" }?.url?.query ?? ""
        XCTAssertTrue(query.contains("2024-06-15T20:30:00"), query)
    }

    func testFailedLoadKeepsAShownGrid() async throws {
        let fail = FailSwitch()
        let guideData = TestFixtures.guideJSON([(channelId: 1, number: "4.1", name: "WABC", programs: [])])
        StubURLProtocol.handler = { _ in fail.on ? (500, Data(), [:]) : (200, guideData, [:]) }
        let client = BowtieClient(server: TestFixtures.baseURL, store: InMemorySessionStore(), urlSession: TestFixtures.makeStubSession())
        await client.setAccessTokenForTesting("access-1")
        let model = GuideGridModel(client: client)
        await model.load()
        fail.on = true
        await model.load()
        if case .loaded = model.state {} else { XCTFail("a failed reload should keep the grid") }
    }
}

private final class FailSwitch: @unchecked Sendable {
    var on = false
}

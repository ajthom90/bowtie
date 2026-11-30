import Foundation
import Observation

/// Pure helpers for the grid guide (channels down, time across): the window
/// to load, which program blocks a time span shows and where, how Left/Right
/// page the span at its edges, and what Select on a program offers.
/// Mirrors Roku `bowtie.guideGrid` and Android `GuideGrid`.
public enum GuideGrid {
    /// The grid moves and labels time in half-hour slots.
    public static let slot: TimeInterval = 30 * 60
    /// Guide loaded per request (the server allows up to 24 hours).
    public static let window: TimeInterval = 12 * 60 * 60
    /// Time shown across the screen at once.
    public static let view: TimeInterval = 2 * 60 * 60

    /// Start of the half-hour slot holding `date`.
    public static func slotStart(_ date: Date) -> Date {
        let s = date.timeIntervalSince1970
        return Date(timeIntervalSince1970: (s / slot).rounded(.down) * slot)
    }

    public enum Phase: Equatable, Sendable { case past, now, future }

    /// Ended, on air (start inclusive, stop exclusive), or later.
    public static func phase(of program: GuideProgram, at date: Date) -> Phase {
        if program.stop <= date { return .past }
        if program.start <= date { return .now }
        return .future
    }

    /// One program block inside a view, in minutes from the view's left edge
    /// after clipping to the view.
    public struct Cell: Equatable, Sendable {
        public let program: GuideProgram
        public let offsetMinutes: Double
        public let widthMinutes: Double
        /// The program started before the view (its left edge is cut).
        public let startsBefore: Bool
        /// The program runs past the view (its right edge is cut).
        public let endsAfter: Bool
    }

    /// The blocks of `programs` overlapping `[viewStart, viewStart + span)`, in time order.
    public static func cells(_ programs: [GuideProgram], viewStart: Date, span: TimeInterval = view) -> [Cell] {
        let viewEnd = viewStart.addingTimeInterval(span)
        return programs
            .filter { $0.stop > viewStart && $0.start < viewEnd && $0.stop > $0.start }
            .sorted { $0.start < $1.start }
            .map { p in
                let from = max(p.start, viewStart)
                let to = min(p.stop, viewEnd)
                return Cell(
                    program: p,
                    offsetMinutes: from.timeIntervalSince(viewStart) / 60,
                    widthMinutes: to.timeIntervalSince(from) / 60,
                    startsBefore: p.start < viewStart,
                    endsAfter: p.stop > viewEnd
                )
            }
    }

    /// The half-hour marks across a view, for the time bar.
    public static func slotMarks(viewStart: Date, span: TimeInterval = view) -> [Date] {
        (0..<Int(span / slot)).map { viewStart.addingTimeInterval(Double($0) * slot) }
    }

    /// After a page: where the view starts and which program (by start) keeps focus.
    public struct Page: Equatable, Sendable {
        public let viewStart: Date
        public let focusStart: Date
    }

    /// Right on the last block of a row: the view moves a slot later (not past
    /// the loaded window). Focus stays on `current` while more of it comes into
    /// view, else moves to the program after it. Nil at the window's end.
    public static func pageRight(
        programs: [GuideProgram],
        current: GuideProgram,
        viewStart: Date,
        windowEnd: Date,
        span: TimeInterval = view
    ) -> Page? {
        let last = windowEnd.addingTimeInterval(-span)
        guard viewStart < last else { return nil }
        let viewEnd = viewStart.addingTimeInterval(span)
        let moved = min(viewStart.addingTimeInterval(slot), last)
        let focus: GuideProgram
        if current.stop > viewEnd {
            focus = current
        } else {
            focus = programs.filter { $0.start >= current.stop }.min { $0.start < $1.start } ?? current
        }
        return Page(viewStart: moved, focusStart: focus.start)
    }

    /// Left on the first block of a row: the view moves a slot earlier (not
    /// before `windowStart`). Focus stays on `current` while more of it comes
    /// into view, else moves to the program before it. Nil at the start.
    public static func pageLeft(
        programs: [GuideProgram],
        current: GuideProgram,
        viewStart: Date,
        windowStart: Date
    ) -> Page? {
        guard viewStart > windowStart else { return nil }
        let moved = max(viewStart.addingTimeInterval(-slot), windowStart)
        let focus: GuideProgram
        if current.start < viewStart {
            focus = current
        } else {
            focus = programs.filter { $0.stop <= current.start }.max { $0.start < $1.start } ?? current
        }
        return Page(viewStart: moved, focusStart: focus.start)
    }

    private static let markedStates: Set<String> = ["scheduled", "waiting", "recording", "converting", "ready"]

    /// True while the program has a recording that will happen, is happening or happened.
    public static func isMarked(_ program: GuideProgram) -> Bool {
        guard let state = program.recording?.state else { return false }
        return markedStates.contains(state)
    }

    /// "Recording scheduled", "Recording now", … for a marked program.
    public static func markText(_ program: GuideProgram) -> String? {
        switch program.recording?.state {
        case "scheduled": return "Recording scheduled"
        case "waiting": return "Waiting for a tuner"
        case "recording": return "Recording now"
        case "converting", "ready": return "Recorded"
        default: return nil
        }
    }

    /// A block's text: the title, with "· New" for a first airing.
    public static func blockTitle(_ program: GuideProgram) -> String {
        var t = program.isLocked ? "Blocked" : (program.title.isEmpty ? "No information" : program.title)
        if program.isNew == true { t += " · New" }
        return t
    }

    public enum Action: String, Equatable, Sendable {
        case watch = "Watch Now"
        case record = "Record"
        case series = "Record Series"
    }

    public struct Options: Equatable, Sendable {
        public let title: String
        public let lines: [String]
        public let actions: [Action]
    }

    /// Select on a program: the dialog's title, its lines and what it offers.
    public static func options(
        channel: Channel,
        program: GuideProgram,
        at date: Date,
        timeZone: TimeZone = .current
    ) -> Options {
        let ph = phase(of: program, at: date)
        let title = program.isLocked
            ? "Blocked by parental controls"
            : (program.title.isEmpty ? "No information" : program.title)
        var lines = ["\(channel.guideNumber) \(channel.name) · \(whenText(program, at: date, timeZone: timeZone))"]
        if !program.isLocked, !program.subtitle.isEmpty { lines.append(program.subtitle) }
        if let mark = markText(program) { lines.append(mark) }
        if !program.isLocked, !program.description.isEmpty {
            let d = program.description
            lines.append(d.count > 240 ? String(d.prefix(239)) + "…" : d)
        }
        var actions: [Action] = []
        if ph == .now, !program.isLocked {
            if channel.isWatchable {
                actions.append(.watch)
            } else {
                lines.append("All tuners are busy right now.")
            }
        }
        if ph == .past {
            lines.append("This program has ended.")
        } else {
            if !isMarked(program) { actions.append(.record) }
            actions.append(.series)
        }
        return Options(title: title, lines: lines, actions: actions)
    }

    /// "Today 7:00 PM–8:00 PM", "Tomorrow …", else "Wed Oct 7 …".
    public static func whenText(_ program: GuideProgram, at date: Date, timeZone: TimeZone = .current) -> String {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = timeZone
        let day: String
        if cal.isDate(program.start, inSameDayAs: date) {
            day = "Today"
        } else if let tomorrow = cal.date(byAdding: .day, value: 1, to: date),
                  cal.isDate(program.start, inSameDayAs: tomorrow) {
            day = "Tomorrow"
        } else {
            day = formatter("EEE MMM d", timeZone).string(from: program.start)
        }
        return "\(day) \(clock(program.start, timeZone: timeZone))–\(clock(program.stop, timeZone: timeZone))"
    }

    /// A time bar label: "7:30 PM".
    public static func clock(_ date: Date, timeZone: TimeZone = .current) -> String {
        formatter("h:mm a", timeZone).string(from: date)
    }

    private static func formatter(_ format: String, _ timeZone: TimeZone) -> DateFormatter {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = timeZone
        f.dateFormat = format
        return f
    }

    /// Guide rows: favorites first (guide-number order), then the server's order.
    public static func rows(_ guide: [GuideChannel]) -> [GuideGridModel.Row] {
        let rows = guide.map { gc in
            GuideGridModel.Row(
                channel: Channel(
                    id: gc.channelId,
                    guideNumber: gc.guideNumber,
                    name: gc.name,
                    logoUrl: gc.logoUrl,
                    favorite: gc.favorite,
                    watchable: gc.watchable
                ),
                programs: gc.programs.sorted { $0.start < $1.start }
            )
        }
        let favorites = rows.filter { $0.channel.isFavorite }
            .sorted { $0.channel.guideNumber.localizedStandardCompare($1.channel.guideNumber) == .orderedAscending }
        return favorites + rows.filter { !$0.channel.isFavorite }
    }
}

/// The grid guide's data: `GuideGrid.window` of guide from the current half
/// hour (one `GET /guide`). Recording goes through the app's `RecordFlow`,
/// which reloads this after scheduling.
@Observable
@MainActor
public final class GuideGridModel {
    public struct Row: Equatable, Identifiable, Sendable {
        public let channel: Channel
        public let programs: [GuideProgram]
        public var id: Int64 { channel.id }

        public init(channel: Channel, programs: [GuideProgram]) {
            self.channel = channel
            self.programs = programs
        }
    }

    public enum LoadState: Equatable {
        case loading
        /// Rows, and the loaded span `[windowStart, windowEnd)`.
        case loaded([Row], windowStart: Date, windowEnd: Date)
        case failed(String)
        case empty
    }

    public private(set) var state: LoadState = .loading

    private let client: BowtieClient
    private let now: () -> Date

    public init(client: BowtieClient, now: @escaping () -> Date = Date.init) {
        self.client = client
        self.now = now
    }

    /// Loads the guide. With a grid already shown, a failed reload keeps it.
    public func load() async {
        let shown: Bool
        if case .loaded = state { shown = true } else { shown = false }
        if !shown { state = .loading }
        let start = GuideGrid.slotStart(now())
        let end = start.addingTimeInterval(GuideGrid.window)
        do {
            let guide = try await client.guide(start: start, stop: end)
            let rows = GuideGrid.rows(guide)
            state = rows.isEmpty ? .empty : .loaded(rows, windowStart: start, windowEnd: end)
        } catch {
            if !shown { state = .failed(ViewerErrorCopy.message(for: error)) }
        }
    }
}

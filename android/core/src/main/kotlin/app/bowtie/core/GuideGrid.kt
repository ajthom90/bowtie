package app.bowtie.core

import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

/**
 * Pure helpers for the grid guide (channels down, time across): the window
 * to load, which program blocks a time span shows and where, how Left/Right
 * page the span at its edges, and what OK on a program offers.
 * Mirrors Roku `bowtie.guideGrid` (roku/source/lib/GuideGrid.bs).
 */
object GuideGrid {

    /** The grid moves and labels time in half-hour slots. */
    val SLOT: Duration = Duration.ofMinutes(30)

    /** Guide loaded per request (the server allows up to 24 hours). */
    val WINDOW: Duration = Duration.ofHours(12)

    /** Time shown across the screen at once. */
    val VIEW: Duration = Duration.ofHours(2)

    /** Start of the half-hour slot holding [at]. */
    fun slotStart(at: Instant): Instant {
        val s = at.epochSecond
        return Instant.ofEpochSecond(s - Math.floorMod(s, SLOT.seconds))
    }

    enum class Phase { PAST, NOW, FUTURE }

    /** Ended, on air (start inclusive, stop exclusive), or later. */
    fun phase(program: GuideProgram, at: Instant): Phase = when {
        !program.stop.isAfter(at) -> Phase.PAST
        !program.start.isAfter(at) -> Phase.NOW
        else -> Phase.FUTURE
    }

    /**
     * One program block inside a view: [offsetMinutes] from the view's left
     * edge and [widthMinutes] wide, both after clipping to the view.
     */
    data class Cell(
        val program: GuideProgram,
        val offsetMinutes: Long,
        val widthMinutes: Long,
        /** The program started before the view (its left edge is cut). */
        val startsBefore: Boolean,
        /** The program runs past the view (its right edge is cut). */
        val endsAfter: Boolean,
    )

    /** The blocks of [programs] that overlap [viewStart, viewStart + view), in time order. */
    fun cells(programs: List<GuideProgram>, viewStart: Instant, view: Duration = VIEW): List<Cell> {
        val viewEnd = viewStart.plus(view)
        return programs
            .filter { it.stop.isAfter(viewStart) && it.start.isBefore(viewEnd) && it.stop.isAfter(it.start) }
            .sortedBy { it.start }
            .map { p ->
                val from = if (p.start.isBefore(viewStart)) viewStart else p.start
                val to = if (p.stop.isAfter(viewEnd)) viewEnd else p.stop
                Cell(
                    program = p,
                    offsetMinutes = Duration.between(viewStart, from).toMinutes(),
                    widthMinutes = Duration.between(from, to).toMinutes(),
                    startsBefore = p.start.isBefore(viewStart),
                    endsAfter = p.stop.isAfter(viewEnd),
                )
            }
            .filter { it.widthMinutes > 0 }
    }

    /** The half-hour marks across a view, for the time bar. */
    fun slotMarks(viewStart: Instant, view: Duration = VIEW): List<Instant> =
        (0 until (view.toMinutes() / SLOT.toMinutes())).map { viewStart.plus(SLOT.multipliedBy(it)) }

    /** After a page: where the view starts and which program (by start) keeps focus. */
    data class Page(val viewStart: Instant, val focusStart: Instant)

    /**
     * Right on the last block of a row: move the view a slot later (not past
     * the loaded window). Focus stays on [current] while more of it comes into
     * view, else moves to the program after it. Null at the window's end.
     */
    fun pageRight(
        programs: List<GuideProgram>,
        current: GuideProgram,
        viewStart: Instant,
        windowEnd: Instant,
        view: Duration = VIEW,
    ): Page? {
        val last = windowEnd.minus(view)
        if (!viewStart.isBefore(last)) return null
        val viewEnd = viewStart.plus(view)
        val moved = viewStart.plus(SLOT).let { if (it.isAfter(last)) last else it }
        val focus = if (current.stop.isAfter(viewEnd)) {
            current
        } else {
            programs.filter { !it.start.isBefore(current.stop) }.minByOrNull { it.start } ?: current
        }
        return Page(moved, focus.start)
    }

    /**
     * Left on the first block of a row: move the view a slot earlier (not
     * before [windowStart]). Focus stays on [current] while more of it comes
     * into view, else moves to the program before it. Null at the start.
     */
    fun pageLeft(
        programs: List<GuideProgram>,
        current: GuideProgram,
        viewStart: Instant,
        windowStart: Instant,
    ): Page? {
        if (!viewStart.isAfter(windowStart)) return null
        val moved = viewStart.minus(SLOT).let { if (it.isBefore(windowStart)) windowStart else it }
        val focus = if (current.start.isBefore(viewStart)) {
            current
        } else {
            programs.filter { !it.stop.isAfter(current.start) }.maxByOrNull { it.start } ?: current
        }
        return Page(moved, focus.start)
    }

    /** True while the program has a recording that will happen, is happening or happened. */
    fun isMarked(program: GuideProgram): Boolean =
        program.recording?.state?.let { it in MARKED_STATES } == true

    private val MARKED_STATES = setOf("scheduled", "waiting", "recording", "converting", "ready")

    /** "Recording scheduled", "Recording now", … for a marked program; null otherwise. */
    fun markText(program: GuideProgram): String? = when (program.recording?.state) {
        "scheduled" -> "Recording scheduled"
        "waiting" -> "Waiting for a tuner"
        "recording" -> "Recording now"
        "converting", "ready" -> "Recorded"
        else -> null
    }

    /** A block's text: the title, ● while marked, "· New" for a first airing. */
    fun blockTitle(program: GuideProgram): String {
        var t = if (program.locked) "Blocked" else program.title.ifEmpty { "No information" }
        if (program.isNew == true) t = "$t · New"
        if (isMarked(program)) t = "● $t"
        return t
    }

    enum class Action(val label: String) {
        WATCH("Watch now"),
        RECORD("Record"),
        SERIES("Record series"),
    }

    data class Options(val title: String, val lines: List<String>, val actions: List<Action>)

    /** OK on a program: the panel's title, its lines and what it offers. */
    fun options(
        channel: Channel,
        program: GuideProgram,
        at: Instant,
        zone: ZoneId = ZoneId.systemDefault(),
    ): Options {
        val ph = phase(program, at)
        val title = if (program.locked) "Blocked by parental controls" else program.title.ifEmpty { "No information" }
        val lines = mutableListOf("${channel.guideNumber} ${channel.name} · ${whenText(program, at, zone)}")
        if (!program.locked && program.subtitle.isNotEmpty()) lines += program.subtitle
        markText(program)?.let { lines += it }
        if (!program.locked && program.description.isNotEmpty()) {
            val d = program.description
            lines += if (d.length > 240) d.take(239) + "…" else d
        }
        val actions = mutableListOf<Action>()
        if (ph == Phase.NOW && !program.locked) {
            if (channel.watchable) {
                actions += Action.WATCH
            } else {
                lines += "All tuners are busy right now."
            }
        }
        if (ph == Phase.PAST) {
            lines += "This program has ended."
        } else {
            if (!isMarked(program)) actions += Action.RECORD
            actions += Action.SERIES
        }
        return Options(title, lines, actions)
    }

    private val CLOCK = DateTimeFormatter.ofPattern("h:mm a", Locale.US)
    private val DAY = DateTimeFormatter.ofPattern("EEE MMM d", Locale.US)

    /** "Today 7:00 PM–8:00 PM", "Tomorrow …", else "Wed Oct 7 …". */
    fun whenText(program: GuideProgram, at: Instant, zone: ZoneId = ZoneId.systemDefault()): String {
        val start = program.start.atZone(zone)
        val today = at.atZone(zone).toLocalDate()
        val day = when (start.toLocalDate()) {
            today -> "Today"
            today.plusDays(1) -> "Tomorrow"
            else -> start.format(DAY)
        }
        return "$day ${start.format(CLOCK)}–${program.stop.atZone(zone).format(CLOCK)}"
    }

    /** A time bar label: "7:30 PM". */
    fun clock(at: Instant, zone: ZoneId = ZoneId.systemDefault()): String = at.atZone(zone).format(CLOCK)
}

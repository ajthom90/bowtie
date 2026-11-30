package app.bowtie.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneOffset

class GuideGridTest {

    private fun t(s: String) = Instant.parse(s)

    private fun prog(
        start: String,
        stop: String,
        title: String = "Show",
        recording: GuideRecordingMark? = null,
        locked: Boolean = false,
        isNew: Boolean? = null,
        description: String = "",
        subtitle: String = "",
    ) = GuideProgram(
        start = t(start),
        stop = t(stop),
        title = title,
        subtitle = subtitle,
        description = description,
        category = "",
        recording = recording,
        isNew = isNew,
        locked = locked,
    )

    private val channel = Channel(id = 5, guideNumber = "5.1", name = "KSTP", logoUrl = "")
    private val now = t("2026-11-30T15:36:46Z")

    // 15:00–16:00, 16:00–16:30, 16:30–18:00
    private val row = listOf(
        prog("2026-11-30T15:00:00Z", "2026-11-30T16:00:00Z", "News"),
        prog("2026-11-30T16:00:00Z", "2026-11-30T16:30:00Z", "Quiz"),
        prog("2026-11-30T16:30:00Z", "2026-11-30T18:00:00Z", "Movie"),
    )

    @Test
    fun slotStart_floorsToTheHalfHour() {
        assertEquals(t("2026-11-30T15:30:00Z"), GuideGrid.slotStart(now))
        assertEquals(t("2026-11-30T15:30:00Z"), GuideGrid.slotStart(t("2026-11-30T15:30:00Z")))
        assertTrue(GuideGrid.WINDOW.toHours() in 1..24)
    }

    @Test
    fun phase_pastNowFuture() {
        assertEquals(GuideGrid.Phase.NOW, GuideGrid.phase(row[0], now))
        assertEquals(GuideGrid.Phase.FUTURE, GuideGrid.phase(row[1], now))
        assertEquals(GuideGrid.Phase.PAST, GuideGrid.phase(row[0], t("2026-11-30T16:00:00Z")))
        assertEquals(GuideGrid.Phase.NOW, GuideGrid.phase(row[1], t("2026-11-30T16:00:00Z")))
    }

    @Test
    fun cells_clipToTheView() {
        val cells = GuideGrid.cells(row, t("2026-11-30T15:30:00Z"))
        assertEquals(listOf("News", "Quiz", "Movie"), cells.map { it.program.title })
        assertEquals(listOf(0L, 30L, 60L), cells.map { it.offsetMinutes })
        assertEquals(listOf(30L, 30L, 60L), cells.map { it.widthMinutes })
        assertTrue(cells[0].startsBefore)
        assertFalse(cells[1].startsBefore)
        assertTrue(cells[2].endsAfter)
        assertFalse(cells[1].endsAfter)
    }

    @Test
    fun cells_dropWhatIsOutsideAndSortByStart() {
        val cells = GuideGrid.cells(row.reversed(), t("2026-11-30T16:00:00Z"), view = java.time.Duration.ofMinutes(30))
        assertEquals(listOf("Quiz"), cells.map { it.program.title })
    }

    @Test
    fun slotMarks_everyHalfHourAcrossTheView() {
        val marks = GuideGrid.slotMarks(t("2026-11-30T15:30:00Z"))
        assertEquals(4, marks.size)
        assertEquals(t("2026-11-30T17:00:00Z"), marks.last())
    }

    @Test
    fun pageRight_revealsMoreOfALongProgram_elseMovesToTheNext() {
        val end = t("2026-11-30T21:30:00Z")
        // View 15:30–17:30: Movie runs past it, so focus stays on Movie.
        val stay = GuideGrid.pageRight(row, row[2], t("2026-11-30T15:30:00Z"), end)!!
        assertEquals(t("2026-11-30T16:00:00Z"), stay.viewStart)
        assertEquals(row[2].start, stay.focusStart)
        // View 14:30–16:30 ending with Quiz: the next program gets focus.
        val next = GuideGrid.pageRight(row, row[1], t("2026-11-30T14:30:00Z"), end)!!
        assertEquals(row[2].start, next.focusStart)
    }

    @Test
    fun pageRight_stopsAtTheWindowEnd() {
        assertNull(GuideGrid.pageRight(row, row[2], t("2026-11-30T19:30:00Z"), t("2026-11-30T21:30:00Z")))
    }

    @Test
    fun pageLeft_revealsTheStartOrMovesBack_andStopsAtTheWindowStart() {
        val windowStart = t("2026-11-30T15:30:00Z")
        val back = GuideGrid.pageLeft(row, row[1], t("2026-11-30T16:00:00Z"), windowStart)!!
        assertEquals(windowStart, back.viewStart)
        assertEquals(row[0].start, back.focusStart)
        val stay = GuideGrid.pageLeft(row, row[2], t("2026-11-30T17:00:00Z"), windowStart)!!
        assertEquals(row[2].start, stay.focusStart)
        assertNull(GuideGrid.pageLeft(row, row[0], windowStart, windowStart))
    }

    @Test
    fun blockTitle_marksNewAndBlocked() {
        assertEquals("News", GuideGrid.blockTitle(row[0]))
        assertEquals("News · New", GuideGrid.blockTitle(row[0].copy(isNew = true)))
        assertEquals("● News", GuideGrid.blockTitle(row[0].copy(recording = GuideRecordingMark(1, "scheduled"))))
        assertEquals("News", GuideGrid.blockTitle(row[0].copy(recording = GuideRecordingMark(1, "failed"))))
        assertEquals("Blocked", GuideGrid.blockTitle(row[0].copy(locked = true)))
        assertEquals("No information", GuideGrid.blockTitle(row[0].copy(title = "")))
    }

    private val utc = ZoneOffset.UTC

    @Test
    fun options_onAir() {
        val o = GuideGrid.options(channel, row[0].copy(subtitle = "Evening", description = "Headlines."), now, utc)
        assertEquals(listOf(GuideGrid.Action.WATCH, GuideGrid.Action.RECORD, GuideGrid.Action.SERIES), o.actions)
        assertEquals("News", o.title)
        assertEquals(listOf("5.1 KSTP · Today 3:00 PM–4:00 PM", "Evening", "Headlines."), o.lines)
    }

    @Test
    fun options_laterAndTomorrow() {
        val o = GuideGrid.options(channel, prog("2026-12-01T01:00:00Z", "2026-12-01T02:00:00Z"), now, utc)
        assertEquals(listOf(GuideGrid.Action.RECORD, GuideGrid.Action.SERIES), o.actions)
        assertEquals("5.1 KSTP · Tomorrow 1:00 AM–2:00 AM", o.lines.first())
    }

    @Test
    fun options_marked_busy_ended_blocked() {
        val marked = GuideGrid.options(channel, row[0].copy(recording = GuideRecordingMark(1, "recording")), now, utc)
        assertEquals(listOf(GuideGrid.Action.WATCH, GuideGrid.Action.SERIES), marked.actions)
        assertTrue("Recording now" in marked.lines)

        val busy = GuideGrid.options(channel.copy(watchable = false), row[0], now, utc)
        assertEquals(listOf(GuideGrid.Action.RECORD, GuideGrid.Action.SERIES), busy.actions)
        assertTrue("All tuners are busy right now." in busy.lines)

        val ended = GuideGrid.options(channel, row[0], t("2026-11-30T16:10:00Z"), utc)
        assertTrue(ended.actions.isEmpty())
        assertTrue("This program has ended." in ended.lines)

        val blocked = GuideGrid.options(channel, row[0].copy(locked = true, description = "secret"), now, utc)
        assertEquals("Blocked by parental controls", blocked.title)
        assertEquals(listOf(GuideGrid.Action.RECORD, GuideGrid.Action.SERIES), blocked.actions)
        assertFalse("secret" in blocked.lines)
    }
}

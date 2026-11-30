package app.bowtie.core.vm

import androidx.lifecycle.ViewModel
import app.bowtie.core.BowtieClient
import app.bowtie.core.BowtieError
import app.bowtie.core.Channel
import app.bowtie.core.GuideChannel
import app.bowtie.core.GuideGrid
import app.bowtie.core.GuideProgram
import app.bowtie.core.GuideRecordingMark
import app.bowtie.core.RecordingLogic
import app.bowtie.core.ViewerErrors
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import java.time.Instant

/**
 * The grid guide: [GuideGrid.WINDOW] of guide from the current half hour
 * (one `GET /guide`), rows favorites first, and recording from any program.
 * Mirrors Roku GuideScene.
 */
class GuideGridViewModel(
    private val client: BowtieClient,
    private val now: () -> Instant = { Instant.now() },
) : ViewModel() {

    data class Row(val channel: Channel, val programs: List<GuideProgram>)

    sealed class LoadState {
        data object Loading : LoadState()
        data class Loaded(
            val rows: List<Row>,
            /** The loaded span: [windowStart, windowEnd). */
            val windowStart: Instant,
            val windowEnd: Instant,
        ) : LoadState()
        data class Failed(val message: String) : LoadState()
        data object Empty : LoadState()
    }

    private val _state = MutableStateFlow<LoadState>(LoadState.Loading)
    val state: StateFlow<LoadState> = _state.asStateFlow()

    /**
     * Loads the guide. [showLoading] false keeps the current grid on screen
     * (and keeps it when the reload fails).
     */
    suspend fun refresh(showLoading: Boolean = true) {
        if (showLoading || _state.value !is LoadState.Loaded) _state.value = LoadState.Loading
        val start = GuideGrid.slotStart(now())
        val end = start.plus(GuideGrid.WINDOW)
        try {
            val guide = client.guide(start = start, stop = end)
            val rows = rows(guide)
            _state.value = if (rows.isEmpty()) LoadState.Empty else LoadState.Loaded(rows, start, end)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (showLoading || _state.value !is LoadState.Loaded) {
                _state.value = LoadState.Failed(ViewerErrors.message(e))
            }
        }
    }

    /**
     * Record: schedules [program] on [channelId] by its exact start, then
     * marks it in the grid.
     */
    suspend fun record(
        channelId: Long,
        program: GuideProgram,
        force: Boolean = false,
    ): ChannelListViewModel.ScheduleResult {
        val created = try {
            client.scheduleRecording(channelId, program.start, force)
        } catch (e: CancellationException) {
            throw e
        } catch (e: BowtieError.RecordingConflict) {
            return ChannelListViewModel.ScheduleResult.Conflict(e)
        } catch (e: Exception) {
            return ChannelListViewModel.ScheduleResult.Failed(RecordingLogic.scheduleErrorMessage(e))
        }
        val mark = GuideRecordingMark(id = created.recording.id, state = created.recording.state)
        _state.update { s ->
            if (s !is LoadState.Loaded) return@update s
            s.copy(
                rows = s.rows.map { row ->
                    if (row.channel.id != channelId) return@map row
                    row.copy(programs = row.programs.map { if (it.start == program.start) it.copy(recording = mark) else it })
                },
            )
        }
        return ChannelListViewModel.ScheduleResult.Scheduled(created.recording, created.warnings.firstOrNull()?.message)
    }

    /** Record series, then a quiet reload so every scheduled airing is marked. */
    suspend fun recordSeries(channelId: Long, program: GuideProgram): SeriesResult {
        val result = createSeriesRule(client, channelId, program.start)
        if (result is SeriesResult.Scheduled) refresh(showLoading = false)
        return result
    }

    companion object {
        /** Guide rows as grid rows: favorites first (guide-number order), then server order. */
        fun rows(guide: List<GuideChannel>): List<Row> {
            val rows = guide.map { gc ->
                Row(
                    channel = Channel(
                        id = gc.channelId,
                        guideNumber = gc.guideNumber,
                        name = gc.name,
                        logoUrl = gc.logoUrl,
                        favorite = gc.favorite,
                        watchable = gc.watchable,
                    ),
                    programs = gc.programs.sortedBy { it.start },
                )
            }
            val (favorites, others) = rows.partition { it.channel.favorite == true }
            return favorites.sortedWith(compareBy(ChannelListViewModel.GuideNumberOrder) { it.channel.guideNumber }) + others
        }
    }
}

package app.bowtie.tv.ui

import android.view.KeyEvent
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.tv.material3.Button
import androidx.tv.material3.ClickableSurfaceDefaults
import androidx.tv.material3.Surface
import androidx.tv.material3.Text
import app.bowtie.core.Channel
import app.bowtie.core.GuideGrid
import app.bowtie.core.GuideProgram
import app.bowtie.core.RecordingLogic
import app.bowtie.core.vm.ChannelListViewModel
import app.bowtie.core.vm.GuideGridViewModel
import app.bowtie.core.vm.SeriesResult
import app.bowtie.tv.BowtieColors
import app.bowtie.tv.BowtieDimens
import app.bowtie.tv.BowtieType
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

private val CHANNEL_COLUMN = 200.dp
private val ROW_HEIGHT = 72.dp

/** A program block by channel and start (stable across reloads and paging). */
private data class CellKey(val channelId: Long, val start: Instant)

/**
 * Grid guide for Android TV / Fire TV: channels down, [GuideGrid.VIEW] of
 * time across, from the current half hour. Up/Down move between channels,
 * Left/Right between programs, and past the edge of the view the view moves
 * by half an hour ([GuideGrid.pageLeft] / [GuideGrid.pageRight]). OK on a
 * program opens Watch now (on air), Record and Record series. Back leaves.
 */
@Composable
fun TvGuideScreen(
    viewModel: GuideGridViewModel,
    onWatch: (Channel) -> Unit,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val state by viewModel.state.collectAsStateWithLifecycle()
    var panel by remember { mutableStateOf<Panel?>(null) }
    var notice by remember { mutableStateOf<String?>(null) }
    var refocus by remember { mutableStateOf<CellKey?>(null) }
    var focused by remember { mutableStateOf<CellKey?>(null) }
    val scope = rememberCoroutineScope()

    BackHandler(onBack = onBack)

    // Every show: a quiet reload when a grid is already there (back from the
    // player), else the spinner.
    LaunchedEffect(viewModel) {
        viewModel.refresh(showLoading = viewModel.state.value !is GuideGridViewModel.LoadState.Loaded)
    }

    LaunchedEffect(notice) {
        if (notice == null) return@LaunchedEffect
        delay(5_000)
        notice = null
    }

    fun record(channelId: Long, program: GuideProgram, force: Boolean) {
        scope.launch {
            when (val result = viewModel.record(channelId, program, force)) {
                is ChannelListViewModel.ScheduleResult.Scheduled -> {
                    val line = "Set to record: ${program.title}"
                    notice = result.warning?.let { "$line. $it" } ?: line
                }
                is ChannelListViewModel.ScheduleResult.Conflict -> {
                    panel = Panel(
                        title = "Not enough tuners",
                        body = RecordingLogic.conflictMessage(result.error),
                        choices = listOf(
                            "Don't record" to { panel = null },
                            "Record anyway" to {
                                panel = null
                                record(channelId, program, force = true)
                            },
                        ),
                    )
                }
                is ChannelListViewModel.ScheduleResult.Failed -> notice = result.message
            }
        }
    }

    fun recordSeries(channelId: Long, program: GuideProgram) {
        scope.launch {
            notice = when (val result = viewModel.recordSeries(channelId, program)) {
                is SeriesResult.Scheduled -> "${program.title}: ${result.message}"
                is SeriesResult.Failed -> result.message
            }
        }
    }

    fun openProgram(row: GuideGridViewModel.Row, program: GuideProgram) {
        val o = GuideGrid.options(row.channel, program, Instant.now())
        val choices = o.actions.map { action ->
            action.label to {
                panel = null
                when (action) {
                    GuideGrid.Action.WATCH -> onWatch(row.channel)
                    GuideGrid.Action.RECORD -> record(row.channel.id, program, force = false)
                    GuideGrid.Action.SERIES -> recordSeries(row.channel.id, program)
                }
            }
        } + ((if (o.actions.isEmpty()) "OK" else "Close") to { panel = null })
        panel = Panel(title = o.title, body = o.lines.joinToString("\n"), choices = choices)
    }

    Box(modifier = modifier.fillMaxSize().background(BowtieColors.bg)) {
        Column(modifier = Modifier.fillMaxSize()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = BowtieDimens.screenPadding, vertical = 20.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(text = "Guide", style = BowtieType.title, color = BowtieColors.text)
                Text(
                    text = "OK to watch or record · Back to channels",
                    style = BowtieType.label,
                    color = BowtieColors.dim,
                )
            }

            when (val s = state) {
                is GuideGridViewModel.LoadState.Loading -> CenterText("Loading the guide…")
                is GuideGridViewModel.LoadState.Empty ->
                    CenterText("No guide yet. Ask your admin to set up a guide source.")
                is GuideGridViewModel.LoadState.Failed -> {
                    Column(
                        modifier = Modifier.fillMaxSize().padding(BowtieDimens.screenPadding),
                        verticalArrangement = Arrangement.Center,
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Text(text = s.message, style = BowtieType.body, color = BowtieColors.alert)
                        Spacer(Modifier.height(16.dp))
                        Button(
                            onClick = { scope.launch { viewModel.refresh() } },
                            colors = tvButtonColors(),
                        ) {
                            Text(text = "Try again", style = BowtieType.body, color = BowtieColors.amber)
                        }
                    }
                }
                is GuideGridViewModel.LoadState.Loaded -> {
                    var viewStart by remember(s.windowStart) { mutableStateOf(s.windowStart) }
                    // First load: focus what's on now on the first channel.
                    LaunchedEffect(s.windowStart) {
                        if (focused == null && refocus == null) {
                            val first = s.rows.firstNotNullOfOrNull { row ->
                                GuideGrid.cells(row.programs, viewStart).firstOrNull()?.let { CellKey(row.channel.id, it.program.start) }
                            }
                            refocus = first
                        }
                    }
                    GuideGridBody(
                        loaded = s,
                        viewStart = viewStart,
                        refocus = refocus,
                        onRefocused = { refocus = null },
                        onFocused = { focused = it },
                        onPage = { page, channelId ->
                            viewStart = page.viewStart
                            refocus = CellKey(channelId, page.focusStart)
                        },
                        onOpen = ::openProgram,
                    )
                }
            }
        }

        notice?.let { msg ->
            Text(
                text = msg,
                style = BowtieType.body,
                color = BowtieColors.text,
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(32.dp)
                    .background(BowtieColors.raised, RoundedCornerShape(8.dp))
                    .padding(horizontal = 20.dp, vertical = 12.dp),
            )
        }
        panel?.let { ChoicePanel(it, onDismiss = { panel = null }) }
    }
}

@Composable
private fun CenterText(text: String) {
    Box(modifier = Modifier.fillMaxSize().padding(BowtieDimens.screenPadding), contentAlignment = Alignment.Center) {
        Text(text = text, style = BowtieType.body, color = BowtieColors.dim)
    }
}

@Composable
private fun GuideGridBody(
    loaded: GuideGridViewModel.LoadState.Loaded,
    viewStart: Instant,
    refocus: CellKey?,
    onRefocused: () -> Unit,
    onFocused: (CellKey) -> Unit,
    onPage: (GuideGrid.Page, Long) -> Unit,
    onOpen: (GuideGridViewModel.Row, GuideProgram) -> Unit,
) {
    BoxWithConstraints(
        modifier = Modifier
            .fillMaxSize()
            .padding(horizontal = BowtieDimens.screenPadding),
    ) {
        val timeWidth = maxWidth - CHANNEL_COLUMN
        val perMinute: Dp = timeWidth / GuideGrid.VIEW.toMinutes().toFloat()
        val now = Instant.now()
        Column(modifier = Modifier.fillMaxSize()) {
            // Time bar: a label every half hour.
            Box(modifier = Modifier.fillMaxWidth().height(36.dp)) {
                GuideGrid.slotMarks(viewStart).forEachIndexed { i, mark ->
                    Text(
                        text = GuideGrid.clock(mark),
                        style = BowtieType.label,
                        color = BowtieColors.dim,
                        modifier = Modifier.offset(x = CHANNEL_COLUMN + perMinute * (i * GuideGrid.SLOT.toMinutes()).toFloat() + 8.dp),
                    )
                }
            }
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                items(loaded.rows, key = { it.channel.id }) { row ->
                    GuideRow(
                        row = row,
                        viewStart = viewStart,
                        windowStart = loaded.windowStart,
                        windowEnd = loaded.windowEnd,
                        perMinute = perMinute,
                        timeWidth = timeWidth,
                        now = now,
                        refocus = refocus,
                        onRefocused = onRefocused,
                        onFocused = onFocused,
                        onPage = onPage,
                        onOpen = onOpen,
                    )
                }
            }
        }
    }
}

@Composable
private fun GuideRow(
    row: GuideGridViewModel.Row,
    viewStart: Instant,
    windowStart: Instant,
    windowEnd: Instant,
    perMinute: Dp,
    timeWidth: Dp,
    now: Instant,
    refocus: CellKey?,
    onRefocused: () -> Unit,
    onFocused: (CellKey) -> Unit,
    onPage: (GuideGrid.Page, Long) -> Unit,
    onOpen: (GuideGridViewModel.Row, GuideProgram) -> Unit,
) {
    val cells = remember(row.programs, viewStart) { GuideGrid.cells(row.programs, viewStart) }
    Row(modifier = Modifier.fillMaxWidth().height(ROW_HEIGHT), verticalAlignment = Alignment.CenterVertically) {
        Column(
            modifier = Modifier
                .width(CHANNEL_COLUMN)
                .fillMaxHeight()
                .padding(end = 12.dp),
            verticalArrangement = Arrangement.Center,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(text = row.channel.guideNumber, style = BowtieType.body, color = BowtieColors.text, maxLines = 1)
                if (row.channel.favorite == true) {
                    Spacer(Modifier.width(8.dp))
                    Text(text = "★", style = BowtieType.body, color = BowtieColors.amber)
                }
            }
            Text(
                text = row.channel.name,
                style = BowtieType.label,
                color = BowtieColors.dim,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        Box(modifier = Modifier.width(timeWidth).fillMaxHeight()) {
            if (cells.isEmpty()) {
                Text(
                    text = "No information",
                    style = BowtieType.label,
                    color = BowtieColors.dim,
                    modifier = Modifier.align(Alignment.CenterStart).padding(start = 12.dp),
                )
            }
            cells.forEachIndexed { i, cell ->
                val key = CellKey(row.channel.id, cell.program.start)
                val requester = remember(key) { FocusRequester() }
                LaunchedEffect(refocus == key, viewStart) {
                    if (refocus != key) return@LaunchedEffect
                    withFrameNanos { }
                    runCatching { requester.requestFocus() }
                    onRefocused()
                }
                val onAir = GuideGrid.phase(cell.program, now) == GuideGrid.Phase.NOW
                Surface(
                    onClick = { onOpen(row, cell.program) },
                    modifier = Modifier
                        .offset(x = perMinute * cell.offsetMinutes.toFloat())
                        .width(perMinute * cell.widthMinutes.toFloat() - 4.dp)
                        .fillMaxHeight()
                        .focusRequester(requester)
                        .onFocusChanged { if (it.isFocused) onFocused(key) }
                        .onPreviewKeyEvent { event ->
                            val native = event.nativeKeyEvent
                            if (native.action != KeyEvent.ACTION_DOWN) return@onPreviewKeyEvent false
                            val page = when {
                                native.keyCode == KeyEvent.KEYCODE_DPAD_RIGHT && i == cells.lastIndex ->
                                    GuideGrid.pageRight(row.programs, cell.program, viewStart, windowEnd)
                                native.keyCode == KeyEvent.KEYCODE_DPAD_LEFT && i == 0 ->
                                    GuideGrid.pageLeft(row.programs, cell.program, viewStart, windowStart)
                                else -> null
                            } ?: return@onPreviewKeyEvent false
                            onPage(page, row.channel.id)
                            true
                        },
                    colors = ClickableSurfaceDefaults.colors(
                        containerColor = if (onAir) BowtieColors.raised else BowtieColors.surface,
                        contentColor = BowtieColors.text,
                        focusedContainerColor = BowtieColors.amber,
                        focusedContentColor = BowtieColors.bg,
                        pressedContainerColor = BowtieColors.amber,
                        pressedContentColor = BowtieColors.bg,
                        disabledContainerColor = BowtieColors.surface,
                        disabledContentColor = BowtieColors.dim,
                    ),
                    shape = ClickableSurfaceDefaults.shape(shape = RoundedCornerShape(6.dp)),
                ) {
                    Column(
                        modifier = Modifier.fillMaxSize().padding(horizontal = 10.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.Center,
                    ) {
                        Text(
                            text = (if (cell.startsBefore) "‹ " else "") + GuideGrid.blockTitle(cell.program),
                            style = BowtieType.label,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = GuideGrid.clock(cell.program.start) + (if (cell.endsAfter) " ›" else ""),
                            style = BowtieType.label,
                            maxLines = 1,
                            modifier = Modifier.padding(top = 2.dp),
                        )
                    }
                }
            }
        }
    }
}

import SwiftUI
import BowtieKit

/// Grid guide for Apple TV: channels down, `GuideGrid.view` of time across
/// from the current half hour. Up/Down move between channels, Left/Right
/// between programs; past the first or last block of a row the view moves by
/// half an hour (`GuideGrid.pageLeft` / `pageRight`). Select on a program
/// offers Watch Now (on air, a tuner free), Record and Record Series.
/// Watching pushes the player on top, so Menu comes back here.
struct TVGuideView: View {
    let client: BowtieClient
    let onWatch: (Channel) -> Void
    /// The channel rail reloads to show new REC marks.
    let onScheduled: () -> Void

    @State private var model: GuideGridModel?
    @State private var flow: RecordFlow?
    @State private var viewStart: Date?
    @State private var actionsFor: Selection?
    @FocusState private var focused: CellKey?

    private let channelColumn: CGFloat = 260
    private let rowHeight: CGFloat = 96

    /// A program block by channel and start (stable across reloads and paging).
    struct CellKey: Hashable {
        let channelId: Int64
        let start: Date
    }

    struct Selection: Identifiable {
        let row: GuideGridModel.Row
        let program: GuideProgram
        let options: GuideGrid.Options
        var id: CellKey { CellKey(channelId: row.channel.id, start: program.start) }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text("Guide")
                    .font(Theme.title(48))
                    .foregroundStyle(Theme.text)
                    .accessibilityAddTraits(.isHeader)
                Spacer()
                Text("Select to watch or record")
                    .font(Theme.label(22))
                    .foregroundStyle(Theme.dim)
            }
            .padding(.horizontal, 80)
            .padding(.bottom, 16)

            content
        }
        .bowtieScreenBackground()
        .toolbar(.hidden, for: .navigationBar)
        .task { await setUp() }
        .confirmationDialog(
            actionsFor?.options.title ?? "",
            isPresented: Binding(
                get: { actionsFor != nil },
                set: { if !$0 { actionsFor = nil } }
            ),
            titleVisibility: .visible,
            presenting: actionsFor
        ) { selection in
            ForEach(selection.options.actions, id: \.self) { action in
                Button(action.rawValue) { perform(action, on: selection) }
            }
            Button(selection.options.actions.isEmpty ? "OK" : "Cancel", role: .cancel) {}
        } message: { selection in
            Text(selection.options.lines.joined(separator: "\n"))
        }
        .recordFlowAlerts(flow)
    }

    @ViewBuilder
    private var content: some View {
        switch model?.state {
        case .loaded(let rows, let windowStart, let windowEnd)?:
            grid(rows: rows, windowStart: windowStart, windowEnd: windowEnd)
        case .empty?:
            message("No guide yet. Ask your admin to set up a guide source.", color: Theme.dim)
        case .failed(let text)?:
            VStack(spacing: 24) {
                message(text, color: Theme.alert)
                Button("Try again") { Task { await model?.load() } }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .loading?, nil:
            VStack(spacing: 16) {
                ProgressView().tint(Theme.amber)
                Text("Loading the guide…")
                    .font(Theme.body(22))
                    .foregroundStyle(Theme.dim)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private func message(_ text: String, color: Color) -> some View {
        Text(text)
            .font(Theme.body(24))
            .foregroundStyle(color)
            .multilineTextAlignment(.center)
            .padding(.horizontal, 80)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    // MARK: - Grid

    private func grid(rows: [GuideGridModel.Row], windowStart: Date, windowEnd: Date) -> some View {
        let start = viewStart ?? windowStart
        return GeometryReader { geo in
            let timeWidth = max(200, geo.size.width - 160 - channelColumn)
            let perMinute = timeWidth / CGFloat(GuideGrid.view / 60)
            VStack(alignment: .leading, spacing: 8) {
                // Time bar: a label every half hour.
                ZStack(alignment: .leading) {
                    ForEach(GuideGrid.slotMarks(viewStart: start), id: \.self) { mark in
                        Text(GuideGrid.clock(mark))
                            .font(Theme.label(22))
                            .foregroundStyle(Theme.dim)
                            .alignmentGuide(.leading) { _ in
                                -(channelColumn + perMinute * CGFloat(mark.timeIntervalSince(start) / 60) + 8)
                            }
                    }
                }
                .frame(height: 32)
                .accessibilityHidden(true)

                ScrollView(.vertical) {
                    LazyVStack(alignment: .leading, spacing: 8) {
                        ForEach(rows) { row in
                            gridRow(
                                row,
                                viewStart: start,
                                windowStart: windowStart,
                                windowEnd: windowEnd,
                                perMinute: perMinute,
                                timeWidth: timeWidth
                            )
                        }
                    }
                    .padding(.vertical, 12)
                }
                .scrollClipDisabled()
            }
            .padding(.horizontal, 80)
        }
    }

    private func gridRow(
        _ row: GuideGridModel.Row,
        viewStart: Date,
        windowStart: Date,
        windowEnd: Date,
        perMinute: CGFloat,
        timeWidth: CGFloat
    ) -> some View {
        let cells = GuideGrid.cells(row.programs, viewStart: viewStart)
        let now = Date()
        return HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    Text(row.channel.guideNumber)
                        .font(Theme.channelNumber(30))
                        .foregroundStyle(Theme.text)
                        .lineLimit(1)
                    if row.channel.isFavorite {
                        Image(systemName: "star.fill")
                            .font(.system(size: 18, weight: .semibold))
                            .foregroundStyle(Theme.amber)
                            .accessibilityHidden(true)
                    }
                }
                Text(row.channel.name)
                    .font(Theme.label(20))
                    .foregroundStyle(Theme.dim)
                    .lineLimit(1)
            }
            .frame(width: channelColumn, alignment: .leading)

            ZStack(alignment: .leading) {
                if cells.isEmpty {
                    Text("No information")
                        .font(Theme.label(20))
                        .foregroundStyle(Theme.dim)
                        .padding(.leading, 16)
                }
                ForEach(Array(cells.enumerated()), id: \.element.program.start) { index, cell in
                    let key = CellKey(channelId: row.channel.id, start: cell.program.start)
                    Button {
                        actionsFor = Selection(
                            row: row,
                            program: cell.program,
                            options: GuideGrid.options(channel: row.channel, program: cell.program, at: Date())
                        )
                    } label: {
                        GridCellLabel(cell: cell)
                    }
                    .buttonStyle(GridCellStyle(onAir: GuideGrid.phase(of: cell.program, at: now) == .now))
                    .frame(width: max(8, perMinute * CGFloat(cell.widthMinutes) - 6), height: rowHeight)
                    // Layout position (not .offset), so focus moves by where blocks really are.
                    .alignmentGuide(.leading) { _ in -perMinute * CGFloat(cell.offsetMinutes) }
                    .focused($focused, equals: key)
                    .onMoveCommand { direction in
                        let page: GuideGrid.Page?
                        switch direction {
                        case .right where index == cells.count - 1:
                            page = GuideGrid.pageRight(
                                programs: row.programs, current: cell.program,
                                viewStart: viewStart, windowEnd: windowEnd
                            )
                        case .left where index == 0:
                            page = GuideGrid.pageLeft(
                                programs: row.programs, current: cell.program,
                                viewStart: viewStart, windowStart: windowStart
                            )
                        default:
                            page = nil
                        }
                        guard let page else { return }
                        self.viewStart = page.viewStart
                        let target = CellKey(channelId: row.channel.id, start: page.focusStart)
                        Task { @MainActor in
                            await Task.yield()
                            focused = target
                        }
                    }
                    .accessibilityLabel(accessibilityLabel(row: row, program: cell.program))
                    .accessibilityHint("Watch or record")
                }
            }
            .frame(width: timeWidth, height: rowHeight, alignment: .leading)
        }
        // Each row its own section, so Left/Right stay on the row.
        .focusSection()
    }

    private func accessibilityLabel(row: GuideGridModel.Row, program: GuideProgram) -> String {
        var parts = [
            "Channel \(row.channel.guideNumber)",
            GuideGrid.blockTitle(program),
            GuideGrid.whenText(program, at: Date()),
        ]
        if let mark = GuideGrid.markText(program) { parts.append(mark) }
        return parts.joined(separator: ", ")
    }

    // MARK: - Actions

    private func perform(_ action: GuideGrid.Action, on selection: Selection) {
        switch action {
        case .watch:
            onWatch(selection.row.channel)
        case .record:
            flow?.record(channel: selection.row.channel, program: selection.program)
        case .series:
            flow?.recordSeries(channel: selection.row.channel, program: selection.program)
        }
    }

    private func setUp() async {
        if model == nil {
            let grid = GuideGridModel(client: client)
            model = grid
            flow = RecordFlow(client: client) { [onScheduled] in
                onScheduled()
                Task { await grid.load() }
            }
        }
        await model?.load()
        // First load: focus what's on now on the first channel.
        if focused == nil, case .loaded(let rows, let windowStart, _)? = model?.state,
           let key = rows.lazy.compactMap({ row in
               GuideGrid.cells(row.programs, viewStart: windowStart).first.map {
                   CellKey(channelId: row.channel.id, start: $0.program.start)
               }
           }).first {
            await Task.yield()
            focused = key
        }
    }
}

// MARK: - Cell

/// A block's look; amber while focused (custom style: no system lift, so
/// neighboring blocks never overlap).
private struct GridCellStyle: ButtonStyle {
    let onAir: Bool

    func makeBody(configuration: Configuration) -> some View {
        GridCellBody(configuration: configuration, onAir: onAir)
    }

    private struct GridCellBody: View {
        let configuration: ButtonStyleConfiguration
        let onAir: Bool
        @Environment(\.isFocused) private var isFocused

        var body: some View {
            configuration.label
                .foregroundStyle(isFocused ? Theme.bg : Theme.text)
                .background(
                    RoundedRectangle(cornerRadius: 8)
                        .fill(isFocused ? Theme.amber : (onAir ? Theme.raised : Theme.surface))
                )
                .scaleEffect(configuration.isPressed ? 0.97 : 1)
        }
    }
}

private struct GridCellLabel: View {
    let cell: GuideGrid.Cell

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                if cell.startsBefore {
                    Image(systemName: "chevron.left").font(.system(size: 16, weight: .semibold))
                }
                if GuideGrid.isMarked(cell.program) {
                    RecordingMarkDot(size: 14)
                }
                Text(GuideGrid.blockTitle(cell.program))
                    .font(Theme.label(24))
                    .lineLimit(1)
            }
            HStack(spacing: 6) {
                Text(GuideGrid.clock(cell.program.start))
                    .font(Theme.label(18))
                    .opacity(0.8)
                if cell.endsAfter {
                    Image(systemName: "chevron.right").font(.system(size: 14, weight: .semibold))
                }
            }
        }
        .padding(.horizontal, 14)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
    }
}

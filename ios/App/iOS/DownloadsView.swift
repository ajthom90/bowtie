import SwiftUI
import BowtieKit

/// Recordings saved on this device. Works with no server: plays the file,
/// shows download progress, and removes downloads. With a `client` it can
/// download again after a failure and sends offline positions to the server.
@MainActor
struct DownloadsView: View {
    var client: BowtieClient?
    @State private var manager = DownloadsManager.shared
    @State private var playing: OfflinePlayback?
    @State private var confirmRemove: OfflineDownload?

    private let pollInterval: Duration = .seconds(1)

    var body: some View {
        Group {
            if manager.items.isEmpty {
                Text("No downloads yet. In Recordings, choose Download on a recording to watch it without a connection.")
                    .font(Theme.body())
                    .foregroundStyle(Theme.dim)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 32)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    ForEach(manager.items) { d in
                        row(d)
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
            }
        }
        .bowtieScreenBackground()
        .navigationTitle("Downloads")
        .navigationBarTitleDisplayMode(.inline)
        .toolbarBackground(Theme.bg, for: .navigationBar)
        .toolbarColorScheme(.dark, for: .navigationBar)
        .task {
            if let client { await manager.syncPositions(client: client) }
            while !Task.isCancelled {
                await manager.refresh()
                do {
                    try await Task.sleep(for: pollInterval)
                } catch {
                    return
                }
            }
        }
        .bowtieToast(manager.message) { manager.message = nil }
        .confirmationDialog(
            "Remove this download?",
            isPresented: Binding(
                get: { confirmRemove != nil },
                set: { if !$0 { confirmRemove = nil } }
            ),
            titleVisibility: .visible,
            presenting: confirmRemove
        ) { d in
            Button("Remove \u{201C}\(d.recording.title)\u{201D}", role: .destructive) {
                Task { await manager.delete(d) }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("The recording stays on your Bowtie server.")
        }
        .fullScreenCover(item: $playing, onDismiss: {
            Task {
                await manager.refresh()
                if let client { await manager.syncPositions(client: client) }
            }
        }) { p in
            RecordingPlayerView(playback: p.playback) { _, seconds in
                manager.savePosition(key: p.key, seconds: seconds)
            }
        }
    }

    private func row(_ d: OfflineDownload) -> some View {
        let transfer = manager.transfers[d.key]
        let failed: Bool = {
            switch transfer {
            case .failed?, .missing?: return !d.complete
            default: return false
            }
        }()
        return Button {
            if d.complete { play(d) }
        } label: {
            VStack(alignment: .leading, spacing: 4) {
                Text(d.recording.title.isEmpty ? "Untitled" : d.recording.title)
                    .font(Theme.label(17))
                    .foregroundStyle(Theme.text)
                    .lineLimit(1)
                if !d.recording.subtitle.isEmpty {
                    Text(d.recording.subtitle)
                        .font(Theme.body(14))
                        .foregroundStyle(Theme.text.opacity(0.85))
                        .lineLimit(1)
                }
                Text(d.recording.channelName)
                    .font(Theme.body(13))
                    .foregroundStyle(Theme.dim)
                    .lineLimit(1)
                Text(DownloadLogic.statusLine(d, transfer))
                    .font(Theme.body(13))
                    .foregroundStyle(failed ? Theme.alert : (d.complete ? Theme.dim : Theme.amber))
                    .lineLimit(2)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.vertical, 6)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowBackground(Theme.bg)
        .listRowSeparatorTint(Theme.line)
        .accessibilityHint(d.complete ? "Play this download" : "")
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            Button {
                confirmRemove = d
            } label: {
                Label(d.complete ? "Remove" : "Cancel", systemImage: "trash")
            }
            .tint(Theme.alert)
            if let client, DownloadLogic.canRetry(d, transfer) {
                Button {
                    Task { await manager.download(d.recording, client: client) }
                } label: {
                    Label("Try Again", systemImage: "arrow.clockwise")
                }
                .tint(Theme.amber)
            }
        }
        .contextMenu {
            if d.complete {
                Button {
                    play(d)
                } label: {
                    Label("Play", systemImage: "play.fill")
                }
            }
            if let client, DownloadLogic.canRetry(d, transfer) {
                Button {
                    Task { await manager.download(d.recording, client: client) }
                } label: {
                    Label("Try Again", systemImage: "arrow.clockwise")
                }
            }
            Button(role: .destructive) {
                confirmRemove = d
            } label: {
                Label(d.complete ? "Remove Download" : "Cancel Download", systemImage: "trash")
            }
        }
    }

    private func play(_ d: OfflineDownload) {
        let start = RecordingLogic.resumePosition(positionSec: d.positionSec, durationSec: d.recording.durationSec) ?? 0
        let playback = RecordingsModel.Playback(
            recording: d.recording,
            url: manager.videoURL(for: d),
            durationSec: d.recording.durationSec,
            resumeAt: nil,
            startSec: start
        )
        playing = OfflinePlayback(key: d.key, playback: playback)
    }
}

/// A download being played (its key, for saving the position locally).
struct OfflinePlayback: Identifiable {
    let key: String
    let playback: RecordingsModel.Playback
    var id: String { key }
}

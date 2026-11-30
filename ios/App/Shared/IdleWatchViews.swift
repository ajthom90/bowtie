import AVFoundation
import SwiftUI
import BowtieKit

// "Still watching?" pieces shared by the live players. The rules and copy
// live in BowtieKit's `IdleWatch`; the state in `PlayerModel`.

extension View {
    /// Drives "Still watching?" while this live player is on screen: once a
    /// second it reports whether playback is paused or playing and lets the
    /// model show, count down or act on the prompt (stop and free the tuner).
    func drivesIdleWatch(
        _ model: PlayerModel,
        status: @escaping @MainActor () -> AVPlayer.TimeControlStatus?
    ) -> some View {
        task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                guard !Task.isCancelled else { return }
                let now = status()
                model.setPaused(now == .paused)
                if now == .playing { model.notePlaying() }
                model.tickIdle()
            }
        }
    }
}

/// "Still watching? Stopping in 42 s to free the tuner." with Keep watching.
/// On tvOS the button is the player's contextual action (it takes remote
/// focus), so the banner there is text only.
struct IdlePromptBanner: View {
    let remaining: TimeInterval
    var onKeepWatching: (() -> Void)?

    #if os(tvOS)
    private let textSize: CGFloat = 24
    #else
    private let textSize: CGFloat = 14
    #endif

    var body: some View {
        HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 2) {
                Text(IdleWatch.promptTitle)
                    .font(Theme.label(textSize))
                    .foregroundStyle(Theme.text)
                Text(IdleWatch.promptText(remaining: remaining))
                    .font(Theme.body(textSize))
                    .foregroundStyle(Theme.dim)
                    .monospacedDigit()
            }
            if let onKeepWatching {
                Button("Keep watching", action: onKeepWatching)
                    #if os(macOS)
                    .keyboardShortcut(.defaultAction)
                    #else
                    .font(Theme.label(textSize))
                    .foregroundStyle(Theme.amber)
                    .buttonStyle(.plain)
                    #endif
                    .accessibilityIdentifier("bowtie.idle.keepWatching")
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .background(Theme.bg.opacity(0.88))
        .clipShape(RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous))
        .transition(.opacity)
        .accessibilityElement(children: .contain)
    }
}

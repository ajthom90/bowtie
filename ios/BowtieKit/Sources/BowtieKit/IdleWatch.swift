import Foundation

/// "Still watching?" for the live player. The same numbers are used by every
/// Bowtie app (web idleModel.ts, Roku IdleWatch.bs, Android IdleWatch.kt,
/// Windows IdleWatch.cs).
///
/// - Paused for 15 minutes, or playing for 4 hours, with no input → ask.
/// - No answer within 60 s → stop the stream and free the tuner.
/// - Any input (or Keep watching) starts the clock over.
public enum IdleWatch {
    public static let pausedPromptAfter: TimeInterval = 15 * 60
    public static let playingPromptAfter: TimeInterval = 4 * 60 * 60
    public static let grace: TimeInterval = 60

    public static let promptTitle = "Still watching?"
    public static let stoppedTitle = "Stopped to free the tuner"
    public static let stoppedMessage =
        "Nobody seemed to be watching, so playback stopped and the tuner is free for others."
    public static let resumeLabel = "Resume"

    /// When the prompt shows. `pausedSince` is nil while playing.
    public static func promptAt(lastActivity: Date, pausedSince: Date?) -> Date {
        if let pausedSince {
            return max(pausedSince, lastActivity).addingTimeInterval(pausedPromptAfter)
        }
        return lastActivity.addingTimeInterval(playingPromptAfter)
    }

    /// nil: nobody needs asking. Positive: prompt with this long left. 0: stop now.
    public static func remaining(now: Date, lastActivity: Date, pausedSince: Date?) -> TimeInterval? {
        let at = promptAt(lastActivity: lastActivity, pausedSince: pausedSince)
        guard now >= at else { return nil }
        return max(0, at.addingTimeInterval(grace).timeIntervalSince(now))
    }

    public static func promptText(remaining: TimeInterval) -> String {
        "Stopping in \(max(0, Int(remaining.rounded(.up)))) s to free the tuner."
    }
}

/// After a playback failure the player opens a new session by itself, up to
/// `maxRestarts` times; `resetAfter` of healthy playback (see `markHealthy`)
/// refills the budget. Only then is the error shown (and the session let go).
/// A channel that never plays reaches the error after `maxRestarts`, however
/// slow each attempt is.
public struct RecoveryBudget: Sendable {
    public static let maxRestarts = 2
    public static let resetAfter: TimeInterval = 60

    private var restarts = 0
    private var healthySince: Date?

    public init() {}

    /// Playback is seen playing at `now`.
    public mutating func markHealthy(now: Date) {
        if healthySince == nil { healthySince = now }
    }

    /// true: restart. false: give up.
    public mutating func allowRestart(now: Date) -> Bool {
        if let healthySince, now.timeIntervalSince(healthySince) >= Self.resetAfter {
            restarts = 0
        }
        healthySince = nil
        guard restarts < Self.maxRestarts else { return false }
        restarts += 1
        return true
    }

    public mutating func reset() {
        restarts = 0
        healthySince = nil
    }
}

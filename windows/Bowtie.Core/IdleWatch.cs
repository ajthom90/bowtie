namespace Bowtie.Core;

/// <summary>
/// "Still watching?" and the automatic-recovery budget for the live player.
/// The same numbers are used by every Bowtie app (web idleModel.ts /
/// recoveryModel.ts, Roku IdleWatch.bs, Android IdleWatch.kt, Apple
/// IdleWatch.swift).
/// <list type="bullet">
/// <item>Paused for 15 minutes, or playing for 4 hours, with no input → ask.</item>
/// <item>No answer within 60 s → stop the stream and free the tuner.</item>
/// <item>Any input (or Keep watching) starts the clock over.</item>
/// </list>
/// </summary>
public static class IdleWatch
{
    public static readonly TimeSpan PausedPromptAfter = TimeSpan.FromMinutes(15);
    public static readonly TimeSpan PlayingPromptAfter = TimeSpan.FromHours(4);
    public static readonly TimeSpan Grace = TimeSpan.FromSeconds(60);

    public const string PromptTitle = "Still watching?";
    public const string StoppedTitle = "Stopped to free the tuner";
    public const string StoppedMessage =
        "Nobody seemed to be watching, so playback stopped and the tuner is free for others.";
    public const string ResumeLabel = "Resume";

    /// <summary>When the prompt shows. <paramref name="pausedSince"/> is null while playing.</summary>
    public static DateTimeOffset PromptAt(DateTimeOffset lastActivity, DateTimeOffset? pausedSince) =>
        pausedSince is { } p
            ? (p > lastActivity ? p : lastActivity) + PausedPromptAfter
            : lastActivity + PlayingPromptAfter;

    /// <summary>
    /// null: nobody needs asking. Positive: show the prompt with this much
    /// left. Zero: stop now.
    /// </summary>
    public static TimeSpan? Remaining(DateTimeOffset now, DateTimeOffset lastActivity, DateTimeOffset? pausedSince)
    {
        var at = PromptAt(lastActivity, pausedSince);
        if (now < at) return null;
        var left = at + Grace - now;
        return left > TimeSpan.Zero ? left : TimeSpan.Zero;
    }

    public static string PromptText(TimeSpan left) =>
        $"Stopping in {Math.Max(0, (int)Math.Ceiling(left.TotalSeconds))} s to free the tuner.";
}

/// <summary>
/// After a playback failure the player opens a new session by itself, up to
/// <see cref="MaxRestarts"/> times; <see cref="ResetAfter"/> of healthy playback
/// (see <see cref="MarkHealthy"/>) refills the budget. Only then is the error
/// shown (and the session let go). A channel that never plays reaches the
/// error after <see cref="MaxRestarts"/>, however slow each attempt is.
/// </summary>
public sealed class RecoveryBudget
{
    public const int MaxRestarts = 2;
    public static readonly TimeSpan ResetAfter = TimeSpan.FromSeconds(60);

    private int _restarts;
    private DateTimeOffset? _healthySince;

    /// <summary>Playback is seen playing at <paramref name="now"/>.</summary>
    public void MarkHealthy(DateTimeOffset now) => _healthySince ??= now;

    /// <summary>True: restart. False: give up.</summary>
    public bool AllowRestart(DateTimeOffset now)
    {
        if (_healthySince is { } since && now - since >= ResetAfter) _restarts = 0;
        _healthySince = null;
        if (_restarts >= MaxRestarts) return false;
        _restarts++;
        return true;
    }

    public void Reset()
    {
        _restarts = 0;
        _healthySince = null;
    }
}

using System.Globalization;

namespace Bowtie.Core;

/// <summary>
/// Pure helpers for the grid guide (channels down, time across): the window
/// to load, which program blocks a time span shows and where, how Left/Right
/// page the span at its edges, and what A on a program offers.
/// Mirrors Roku <c>bowtie.guideGrid</c> and Android <c>GuideGrid</c>.
/// </summary>
public static class GuideGrid
{
    /// <summary>The grid moves and labels time in half-hour slots.</summary>
    public static readonly TimeSpan Slot = TimeSpan.FromMinutes(30);

    /// <summary>Guide loaded per request (the server allows up to 24 hours).</summary>
    public static readonly TimeSpan Window = TimeSpan.FromHours(12);

    /// <summary>Time shown across the screen at once.</summary>
    public static readonly TimeSpan View = TimeSpan.FromHours(2);

    /// <summary>Start of the half-hour slot holding <paramref name="at"/> (UTC).</summary>
    public static DateTimeOffset SlotStart(DateTimeOffset at)
    {
        var s = at.ToUnixTimeSeconds();
        var slot = (long)Slot.TotalSeconds;
        var floored = s - (((s % slot) + slot) % slot);
        return DateTimeOffset.FromUnixTimeSeconds(floored);
    }

    public enum Phase { Past, Now, Future }

    /// <summary>Ended, on air (start inclusive, stop exclusive), or later.</summary>
    public static Phase PhaseOf(GuideProgram p, DateTimeOffset at) =>
        p.Stop <= at ? Phase.Past : p.Start <= at ? Phase.Now : Phase.Future;

    /// <summary>One block inside a view, in minutes from its left edge, after clipping.</summary>
    public sealed record Cell(
        GuideProgram Program,
        double OffsetMinutes,
        double WidthMinutes,
        bool StartsBefore,
        bool EndsAfter);

    /// <summary>The blocks overlapping <c>[viewStart, viewStart + span)</c>, in time order.</summary>
    public static IReadOnlyList<Cell> Cells(IEnumerable<GuideProgram> programs, DateTimeOffset viewStart, TimeSpan? span = null)
    {
        var viewEnd = viewStart + (span ?? View);
        return programs
            .Where(p => p.Stop > viewStart && p.Start < viewEnd && p.Stop > p.Start)
            .OrderBy(p => p.Start)
            .Select(p =>
            {
                var from = p.Start < viewStart ? viewStart : p.Start;
                var to = p.Stop > viewEnd ? viewEnd : p.Stop;
                return new Cell(p, (from - viewStart).TotalMinutes, (to - from).TotalMinutes, p.Start < viewStart, p.Stop > viewEnd);
            })
            .ToList();
    }

    /// <summary>The half-hour marks across a view, for the time bar.</summary>
    public static IReadOnlyList<DateTimeOffset> SlotMarks(DateTimeOffset viewStart, TimeSpan? span = null)
    {
        var n = (int)((span ?? View).TotalMinutes / Slot.TotalMinutes);
        return Enumerable.Range(0, n).Select(i => viewStart + TimeSpan.FromTicks(Slot.Ticks * i)).ToList();
    }

    /// <summary>After a page: where the view starts and which program (by start) keeps focus.</summary>
    public sealed record Page(DateTimeOffset ViewStart, DateTimeOffset FocusStart);

    /// <summary>
    /// Right on a row's last block: the view moves a slot later (not past the
    /// loaded window). Focus stays on <paramref name="current"/> while more of
    /// it comes into view, else moves to the program after it. Null at the end.
    /// </summary>
    public static Page? PageRight(
        IReadOnlyList<GuideProgram> programs, GuideProgram current, DateTimeOffset viewStart,
        DateTimeOffset windowEnd, TimeSpan? span = null)
    {
        var view = span ?? View;
        var last = windowEnd - view;
        if (viewStart >= last) return null;
        var viewEnd = viewStart + view;
        var moved = viewStart + Slot > last ? last : viewStart + Slot;
        var focus = current.Stop > viewEnd
            ? current
            : programs.Where(p => p.Start >= current.Stop).OrderBy(p => p.Start).FirstOrDefault() ?? current;
        return new Page(moved, focus.Start);
    }

    /// <summary>
    /// Left on a row's first block: the view moves a slot earlier (not before
    /// <paramref name="windowStart"/>). Focus stays on <paramref name="current"/>
    /// while more of it comes into view, else moves to the program before it.
    /// Null at the start.
    /// </summary>
    public static Page? PageLeft(
        IReadOnlyList<GuideProgram> programs, GuideProgram current, DateTimeOffset viewStart, DateTimeOffset windowStart)
    {
        if (viewStart <= windowStart) return null;
        var moved = viewStart - Slot < windowStart ? windowStart : viewStart - Slot;
        var focus = current.Start < viewStart
            ? current
            : programs.Where(p => p.Stop <= current.Start).OrderByDescending(p => p.Start).FirstOrDefault() ?? current;
        return new Page(moved, focus.Start);
    }

    /// <summary>True while the program has a recording that will happen, is happening or happened.</summary>
    public static bool IsMarked(GuideProgram p) => p.Recording?.State is
        Recording.Scheduled or Recording.Waiting or "recording" or "converting" or "ready";

    /// <summary>"Recording scheduled", "Recording now", … for a marked program; else null.</summary>
    public static string? MarkText(GuideProgram p) => p.Recording?.State switch
    {
        "scheduled" => "Recording scheduled",
        "waiting" => "Waiting for a tuner",
        "recording" => "Recording now",
        "converting" or "ready" => "Recorded",
        _ => null,
    };

    /// <summary>A block's text: ● while marked, the title, "· New" for a first airing.</summary>
    public static string BlockTitle(GuideProgram p)
    {
        var t = p.Locked ? "Blocked" : (p.Title.Length == 0 ? "No information" : p.Title);
        if (p.IsNew == true) t += " · New";
        if (IsMarked(p)) t = "● " + t;
        return t;
    }

    public enum Action { Watch, Record, Series }

    public static string Label(Action a) => a switch
    {
        Action.Watch => "Watch now",
        Action.Record => "Record",
        _ => "Record series",
    };

    public sealed record Options(string Title, IReadOnlyList<string> Lines, IReadOnlyList<Action> Actions);

    /// <summary>A on a program: the dialog's title, its lines and what it offers.</summary>
    public static Options OptionsFor(Channel channel, GuideProgram p, DateTimeOffset at, TimeZoneInfo zone)
    {
        var phase = PhaseOf(p, at);
        var title = p.Locked ? "Blocked by parental controls" : (p.Title.Length == 0 ? "No information" : p.Title);
        var lines = new List<string> { $"{channel.GuideNumber} {channel.Name} · {RecordingLogic.FormatWhen(p.Start, p.Stop, at, zone)}" };
        if (!p.Locked && p.Subtitle.Length > 0) lines.Add(p.Subtitle);
        if (MarkText(p) is { } mark) lines.Add(mark);
        if (!p.Locked && p.Description.Length > 0)
        {
            lines.Add(p.Description.Length > 240 ? p.Description.Substring(0, 239) + "…" : p.Description);
        }
        var actions = new List<Action>();
        if (phase == Phase.Now && !p.Locked)
        {
            if (channel.IsWatchable) actions.Add(Action.Watch);
            else lines.Add("All tuners are busy right now.");
        }
        if (phase == Phase.Past)
        {
            lines.Add("This program has ended.");
        }
        else
        {
            if (!IsMarked(p)) actions.Add(Action.Record);
            actions.Add(Action.Series);
        }
        return new Options(title, lines, actions);
    }

    /// <summary>A time bar label: "7:30 PM".</summary>
    public static string Clock(DateTimeOffset at, TimeZoneInfo zone) =>
        TimeZoneInfo.ConvertTime(at, zone).ToString("h:mm tt", CultureInfo.InvariantCulture);
}

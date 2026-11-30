namespace Bowtie.Core.ViewModels;

/// <summary>A grid guide row: the channel and its programs in the loaded window (time order).</summary>
public sealed record GuideGridRow(Channel Channel, IReadOnlyList<GuideProgram> Programs);

/// <summary>Outcome of Record / Record series from the guide.</summary>
public abstract record ScheduleOutcome
{
    private ScheduleOutcome() { }

    /// <summary>Scheduled: a line to show (with any warning).</summary>
    public sealed record Done(string Message) : ScheduleOutcome;

    /// <summary>409: the tuners are booked then; offer Record anyway.</summary>
    public sealed record Conflict(string Message) : ScheduleOutcome;

    public sealed record Failed(string Message) : ScheduleOutcome;
}

/// <summary>
/// The grid guide: <see cref="GuideGrid.Window"/> of guide from the current
/// half hour (one <c>GET /guide</c>), favorites first, and recording from
/// any program. Mirrors the Android GuideGridViewModel.
/// </summary>
public sealed class GuideGridViewModel : ObservableObject
{
    private readonly BowtieClient _client;
    private readonly Func<DateTimeOffset> _now;

    private ChannelListStatus _status = ChannelListStatus.Loading;
    private IReadOnlyList<GuideGridRow> _rows = Array.Empty<GuideGridRow>();
    private string? _error;

    public GuideGridViewModel(BowtieClient client, Func<DateTimeOffset>? now = null)
    {
        _client = client;
        _now = now ?? (() => DateTimeOffset.UtcNow);
    }

    public ChannelListStatus Status
    {
        get => _status;
        private set => SetProperty(ref _status, value);
    }

    public IReadOnlyList<GuideGridRow> Rows
    {
        get => _rows;
        private set => SetProperty(ref _rows, value);
    }

    public string? Error
    {
        get => _error;
        private set => SetProperty(ref _error, value);
    }

    /// <summary>The loaded span: [WindowStart, WindowEnd).</summary>
    public DateTimeOffset WindowStart { get; private set; }

    public DateTimeOffset WindowEnd { get; private set; }

    /// <summary>Loads the guide. With a grid already shown, a failed reload keeps it.</summary>
    public async Task RefreshAsync()
    {
        var shown = Status == ChannelListStatus.Loaded;
        if (!shown) Status = ChannelListStatus.Loading;
        var start = GuideGrid.SlotStart(_now());
        var end = start + GuideGrid.Window;
        try
        {
            var guide = await _client.GuideAsync(start, end);
            var rows = BuildRows(guide);
            WindowStart = start;
            WindowEnd = end;
            Error = null;
            Rows = rows;
            Status = rows.Count == 0 ? ChannelListStatus.Empty : ChannelListStatus.Loaded;
        }
        catch (Exception e) when (e is BowtieException or System.Text.Json.JsonException)
        {
            if (shown) return;
            Error = ErrorText.For(e);
            Status = ChannelListStatus.Failed;
        }
    }

    /// <summary>Record: by the program's exact start; marks it in the grid when done.</summary>
    public async Task<ScheduleOutcome> RecordAsync(long channelId, GuideProgram program, bool force = false)
    {
        ScheduledRecording created;
        try
        {
            created = await _client.ScheduleRecordingAsync(channelId, program.Start, force);
        }
        catch (RecordingConflictException e)
        {
            return new ScheduleOutcome.Conflict(e.Message);
        }
        catch (NotFoundException)
        {
            return new ScheduleOutcome.Failed("That program isn't in the guide anymore.");
        }
        catch (BowtieException e)
        {
            return new ScheduleOutcome.Failed(RecordingLogic.ErrorMessage(e));
        }
        var mark = new GuideRecordingMark { Id = created.Recording.Id, State = created.Recording.State };
        Rows = Rows.Select(r => r.Channel.Id != channelId
                ? r
                : r with { Programs = r.Programs.Select(p => p.Start == program.Start ? p with { Recording = mark } : p).ToList() })
            .ToList();
        var line = $"Set to record: {(program.Title.Length == 0 ? "this program" : program.Title)}";
        var warning = created.Warnings.FirstOrDefault()?.Message;
        return new ScheduleOutcome.Done(string.IsNullOrEmpty(warning) ? line : $"{line}. {warning}");
    }

    /// <summary>Record series, then a reload so every scheduled airing is marked.</summary>
    public async Task<ScheduleOutcome> RecordSeriesAsync(long channelId, GuideProgram program)
    {
        CreatedRecordingRule created;
        try
        {
            created = await _client.CreateRecordingRuleAsync(channelId, program.Start);
        }
        catch (NotFoundException)
        {
            return new ScheduleOutcome.Failed("That program isn't in the guide anymore.");
        }
        catch (BowtieException e)
        {
            return new ScheduleOutcome.Failed(RecordingLogic.ErrorMessage(e));
        }
        await RefreshAsync();
        var n = created.Scheduled;
        var episodes = n == 1 ? "1 episode" : $"{n} episodes";
        return new ScheduleOutcome.Done($"Recording series: {program.Title}. Scheduled {episodes}.");
    }

    /// <summary>Guide rows: favorites first (guide-number order), then the server's order.</summary>
    public static IReadOnlyList<GuideGridRow> BuildRows(IEnumerable<GuideChannel> guide)
    {
        var rows = guide.Select(g => new GuideGridRow(
            new Channel
            {
                Id = g.ChannelId,
                GuideNumber = g.GuideNumber,
                Name = g.Name,
                LogoUrl = g.LogoUrl,
                Favorite = g.Favorite,
                Watchable = g.Watchable,
            },
            g.Programs.OrderBy(p => p.Start).ToList())).ToList();
        var favorites = rows.Where(r => r.Channel.IsFavorite)
            .OrderBy(r => r.Channel.GuideNumber, GuideNumberComparer.Instance);
        return favorites.Concat(rows.Where(r => !r.Channel.IsFavorite)).ToList();
    }
}

/// <summary>"9.1" before "11.1", "4.2" before "4.10"; non-numbers compare as text.</summary>
internal sealed class GuideNumberComparer : IComparer<string>
{
    public static readonly GuideNumberComparer Instance = new();

    public int Compare(string? a, string? b)
    {
        var pa = (a ?? "").Split('.', '-');
        var pb = (b ?? "").Split('.', '-');
        for (var i = 0; i < Math.Max(pa.Length, pb.Length); i++)
        {
            if (i >= pa.Length) return -1;
            if (i >= pb.Length) return 1;
            var c = long.TryParse(pa[i], out var x) && long.TryParse(pb[i], out var y)
                ? x.CompareTo(y)
                : string.CompareOrdinal(pa[i], pb[i]);
            if (c != 0) return c;
        }
        return string.CompareOrdinal(a, b);
    }
}

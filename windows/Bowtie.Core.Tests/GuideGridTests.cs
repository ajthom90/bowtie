using Bowtie.Core.ViewModels;

namespace Bowtie.Core.Tests;

public class GuideGridTests
{
    private static DateTimeOffset T(string s) => DateTimeOffset.Parse(s, System.Globalization.CultureInfo.InvariantCulture);

    private static GuideProgram P(string start, string stop, string title = "Show") =>
        new() { Start = T(start), Stop = T(stop), Title = title };

    private static readonly DateTimeOffset Now = T("2026-11-30T15:36:46Z");
    private static readonly GuideProgram News = P("2026-11-30T15:00:00Z", "2026-11-30T16:00:00Z", "News");
    private static readonly GuideProgram Quiz = P("2026-11-30T16:00:00Z", "2026-11-30T16:30:00Z", "Quiz");
    private static readonly GuideProgram Movie = P("2026-11-30T16:30:00Z", "2026-11-30T18:00:00Z", "Movie");
    private static readonly GuideProgram[] Row = { News, Quiz, Movie };
    private static readonly Channel Kstp = new() { Id = 5, GuideNumber = "5.1", Name = "KSTP" };

    [Fact]
    public void Slot_start_floors_to_the_half_hour()
    {
        Assert.Equal(T("2026-11-30T15:30:00Z"), GuideGrid.SlotStart(Now));
        Assert.Equal(T("2026-11-30T15:30:00Z"), GuideGrid.SlotStart(T("2026-11-30T15:30:00Z")));
        Assert.True(GuideGrid.Window <= TimeSpan.FromHours(24));
    }

    [Fact]
    public void Phase_past_now_future()
    {
        Assert.Equal(GuideGrid.Phase.Now, GuideGrid.PhaseOf(News, Now));
        Assert.Equal(GuideGrid.Phase.Future, GuideGrid.PhaseOf(Quiz, Now));
        Assert.Equal(GuideGrid.Phase.Past, GuideGrid.PhaseOf(News, Quiz.Start));
        Assert.Equal(GuideGrid.Phase.Now, GuideGrid.PhaseOf(Quiz, Quiz.Start));
    }

    [Fact]
    public void Cells_clip_to_the_view()
    {
        var cells = GuideGrid.Cells(Row.Reverse(), T("2026-11-30T15:30:00Z"));
        Assert.Equal(new[] { "News", "Quiz", "Movie" }, cells.Select(c => c.Program.Title));
        Assert.Equal(new[] { 0.0, 30, 60 }, cells.Select(c => c.OffsetMinutes));
        Assert.Equal(new[] { 30.0, 30, 60 }, cells.Select(c => c.WidthMinutes));
        Assert.True(cells[0].StartsBefore);
        Assert.True(cells[2].EndsAfter);
        Assert.Equal(4, GuideGrid.SlotMarks(T("2026-11-30T15:30:00Z")).Count);
    }

    [Fact]
    public void Paging_right_and_left()
    {
        var end = T("2026-11-30T21:30:00Z");
        var stay = GuideGrid.PageRight(Row, Movie, T("2026-11-30T15:30:00Z"), end)!;
        Assert.Equal(T("2026-11-30T16:00:00Z"), stay.ViewStart);
        Assert.Equal(Movie.Start, stay.FocusStart);
        Assert.Equal(Movie.Start, GuideGrid.PageRight(Row, Quiz, T("2026-11-30T14:30:00Z"), end)!.FocusStart);
        Assert.Null(GuideGrid.PageRight(Row, Movie, T("2026-11-30T19:30:00Z"), end));

        var start = T("2026-11-30T15:30:00Z");
        var back = GuideGrid.PageLeft(Row, Quiz, T("2026-11-30T16:00:00Z"), start)!;
        Assert.Equal(start, back.ViewStart);
        Assert.Equal(News.Start, back.FocusStart);
        Assert.Equal(Movie.Start, GuideGrid.PageLeft(Row, Movie, T("2026-11-30T17:00:00Z"), start)!.FocusStart);
        Assert.Null(GuideGrid.PageLeft(Row, News, start, start));
    }

    [Fact]
    public void Block_titles()
    {
        Assert.Equal("News", GuideGrid.BlockTitle(News));
        Assert.Equal("News · New", GuideGrid.BlockTitle(News with { IsNew = true }));
        Assert.Equal("● News", GuideGrid.BlockTitle(News with { Recording = new GuideRecordingMark { Id = 1, State = "scheduled" } }));
        Assert.Equal("News", GuideGrid.BlockTitle(News with { Recording = new GuideRecordingMark { Id = 1, State = "failed" } }));
        Assert.Equal("Blocked", GuideGrid.BlockTitle(News with { Locked = true }));
    }

    [Fact]
    public void Options_for_each_kind_of_program()
    {
        var utc = TimeZoneInfo.Utc;
        var onAir = GuideGrid.OptionsFor(Kstp, News with { Subtitle = "Evening", Description = "Headlines." }, Now, utc);
        Assert.Equal(new[] { GuideGrid.Action.Watch, GuideGrid.Action.Record, GuideGrid.Action.Series }, onAir.Actions);
        Assert.Equal("News", onAir.Title);
        Assert.StartsWith("5.1 KSTP · Today", onAir.Lines[0]);
        Assert.Equal(new[] { "Evening", "Headlines." }, onAir.Lines.Skip(1));

        Assert.Equal(new[] { GuideGrid.Action.Record, GuideGrid.Action.Series }, GuideGrid.OptionsFor(Kstp, Quiz, Now, utc).Actions);

        var marked = GuideGrid.OptionsFor(Kstp, News with { Recording = new GuideRecordingMark { Id = 1, State = "recording" } }, Now, utc);
        Assert.Equal(new[] { GuideGrid.Action.Watch, GuideGrid.Action.Series }, marked.Actions);
        Assert.Contains("Recording now", marked.Lines);

        var busy = GuideGrid.OptionsFor(Kstp with { Watchable = false }, News, Now, utc);
        Assert.Equal(new[] { GuideGrid.Action.Record, GuideGrid.Action.Series }, busy.Actions);
        Assert.Contains("All tuners are busy right now.", busy.Lines);

        var ended = GuideGrid.OptionsFor(Kstp, News, T("2026-11-30T16:10:00Z"), utc);
        Assert.Empty(ended.Actions);
        Assert.Contains("This program has ended.", ended.Lines);

        var blocked = GuideGrid.OptionsFor(Kstp, News with { Locked = true, Description = "secret" }, Now, utc);
        Assert.Equal("Blocked by parental controls", blocked.Title);
        Assert.DoesNotContain("secret", blocked.Lines);
    }
}

public class GuideGridViewModelTests
{
    private const string Guide = """
        [{"channelId":5,"guideNumber":"5.1","name":"KSTP","logoUrl":"","favorite":false,"watchable":true,"programs":[
            {"start":"2026-10-04T01:00:00Z","stop":"2026-10-04T02:00:00Z","title":"Late","subtitle":"","description":"","category":""},
            {"start":"2026-10-04T00:00:00Z","stop":"2026-10-04T01:00:00Z","title":"Early","subtitle":"","description":"","category":""}]},
         {"channelId":11,"guideNumber":"11.1","name":"KARE","logoUrl":"","favorite":true,"programs":[]},
         {"channelId":9,"guideNumber":"9.1","name":"KMSP","logoUrl":"","favorite":true,"watchable":false,"programs":[]}]
        """;

    private static readonly DateTimeOffset Clock = DateTimeOffset.Parse("2026-10-04T00:10:00Z", System.Globalization.CultureInfo.InvariantCulture);

    [Fact]
    public async Task Loads_twelve_hours_from_the_half_hour_favorites_first()
    {
        var server = new FakeServer();
        var (client, _) = TestClients.SignedIn(server);
        server.Json("GET", "/api/v1/guide", Guide);
        var vm = new GuideGridViewModel(client, () => Clock);

        await vm.RefreshAsync();

        Assert.Equal(ChannelListStatus.Loaded, vm.Status);
        Assert.Equal(new long[] { 9, 11, 5 }, vm.Rows.Select(r => r.Channel.Id));
        Assert.False(vm.Rows[0].Channel.IsWatchable);
        Assert.Equal(new[] { "Early", "Late" }, vm.Rows[2].Programs.Select(p => p.Title));
        var seen = Uri.UnescapeDataString(server.For("GET", "/api/v1/guide").Single().PathAndQuery);
        Assert.Contains("start=2026-10-04T00:00:00Z", seen);
        Assert.Contains("stop=2026-10-04T12:00:00Z", seen);
    }

    [Fact]
    public async Task Record_posts_the_exact_start_and_marks_the_block()
    {
        var server = new FakeServer();
        var (client, _) = TestClients.SignedIn(server);
        server.Json("GET", "/api/v1/guide", Guide)
            .Json("POST", "/api/v1/recordings",
                """{"recording":{"id":42,"title":"Late","state":"scheduled","channelId":5},"warnings":[{"code":"allTuners","message":"This uses every tuner."}]}""",
                201);
        var vm = new GuideGridViewModel(client, () => Clock);
        await vm.RefreshAsync();
        var late = vm.Rows[2].Programs[1];

        var outcome = await vm.RecordAsync(5, late);

        var done = Assert.IsType<ScheduleOutcome.Done>(outcome);
        Assert.Equal("Set to record: Late. This uses every tuner.", done.Message);
        var body = server.For("POST", "/api/v1/recordings").Single().Body;
        Assert.Contains("\"channelId\":5", body);
        Assert.Contains("\"programStart\":\"2026-10-04T01:00:00", body);
        Assert.DoesNotContain("force", body);
        Assert.Equal(42, vm.Rows[2].Programs[1].Recording?.Id);
        Assert.Null(vm.Rows[2].Programs[0].Recording);
    }

    [Fact]
    public async Task Record_conflict_and_record_anyway()
    {
        var server = new FakeServer();
        var (client, _) = TestClients.SignedIn(server);
        server.Json("GET", "/api/v1/guide", Guide)
            .Json("POST", "/api/v1/recordings", """{"error":"Only 2 tuners","tunerCount":2,"conflicts":[]}""", 409);
        var vm = new GuideGridViewModel(client, () => Clock);
        await vm.RefreshAsync();

        var outcome = await vm.RecordAsync(5, vm.Rows[2].Programs[0]);
        Assert.Equal("Only 2 tuners", Assert.IsType<ScheduleOutcome.Conflict>(outcome).Message);

        await vm.RecordAsync(5, vm.Rows[2].Programs[0], force: true);
        Assert.Contains("\"force\":true", server.For("POST", "/api/v1/recordings").Last().Body);
    }

    [Fact]
    public async Task Record_series_posts_a_rule_and_reloads()
    {
        var server = new FakeServer();
        var (client, _) = TestClients.SignedIn(server);
        server.Json("GET", "/api/v1/guide", Guide)
            .Json("POST", "/api/v1/recording-rules", """{"rule":{"id":3,"title":"Late"},"scheduled":4}""", 201);
        var vm = new GuideGridViewModel(client, () => Clock);
        await vm.RefreshAsync();

        var outcome = await vm.RecordSeriesAsync(5, vm.Rows[2].Programs[1]);

        Assert.Equal("Recording series: Late. Scheduled 4 episodes.", Assert.IsType<ScheduleOutcome.Done>(outcome).Message);
        Assert.Equal(2, server.For("GET", "/api/v1/guide").Count());
    }

    [Fact]
    public async Task A_failed_reload_keeps_the_grid()
    {
        var server = new FakeServer();
        var (client, _) = TestClients.SignedIn(server);
        server.Json("GET", "/api/v1/guide", Guide);
        var vm = new GuideGridViewModel(client, () => Clock);
        await vm.RefreshAsync();
        server.Json("GET", "/api/v1/guide", """{"error":"boom"}""", 500);
        await vm.RefreshAsync();
        Assert.Equal(ChannelListStatus.Loaded, vm.Status);
    }

    [Theory]
    [InlineData(typeof(ScheduledRecording))]
    [InlineData(typeof(CreatedRecordingRule))]
    public void Wire_types_have_generated_metadata(Type type) =>
        Assert.NotNull(BowtieJsonContext.Default.GetTypeInfo(type));
}

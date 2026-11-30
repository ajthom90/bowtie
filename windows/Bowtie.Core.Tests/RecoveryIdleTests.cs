using Bowtie.Core.ViewModels;

namespace Bowtie.Core.Tests;

/// <summary>Automatic recovery, releasing the tuner on errors, and "Still watching?".</summary>
public class RecoveryIdleTests
{
    private static readonly Channel News = new() { Id = 7, Name = "News" };
    private static readonly ClientCaps Device = Caps.Detect(false, false, false, 1080);

    /// <summary>The debounce passes at once; heartbeats wait for <paramref name="beats"/> to allow one.</summary>
    private static (PlayerViewModel Vm, FakeServer Server, ManualTimeProvider Clock) Make(SemaphoreSlim? beats = null)
    {
        var server = new FakeServer();
        var (client, _) = TestClients.SignedIn(server);
        var clock = new ManualTimeProvider();
        var n = 0;
        server.On("POST", "/api/v1/sessions", _ => FakeServer.Response(200, FakeServer.SessionJson($"v{++n}")));
        var vm = new PlayerViewModel(client, Device, debounce: TimeSpan.Zero,
            delay: (t, ct) => t == TimeSpan.Zero ? Task.CompletedTask
                : beats != null ? beats.WaitAsync(ct) : Task.Delay(Timeout.Infinite, ct),
            timeProvider: clock);
        return (vm, server, clock);
    }

    private static async Task WaitFor(Func<bool> condition)
    {
        for (var i = 0; i < 200 && !condition(); i++) await Task.Delay(10);
        Assert.True(condition());
    }

    private static int Deletes(FakeServer server, string viewerId) =>
        server.For("DELETE", $"/api/v1/sessions/{viewerId}").Count();

    [Fact]
    public async Task A_playback_failure_opens_a_new_session_twice_then_fails_and_frees_the_tuner()
    {
        var (vm, server, _) = Make();
        vm.Play(News);
        await vm.ReplaceTask;

        var texts = new List<string>();
        vm.PropertyChanged += (_, e) =>
        {
            if (e.PropertyName == nameof(PlayerViewModel.StartingText)) texts.Add(vm.StartingText);
        };
        vm.OnPlaybackFailed(ErrorText.StreamStopped);
        await vm.ReplaceTask;
        Assert.Contains("Reconnecting…", texts);
        Assert.Equal("v2", Assert.IsType<PlayerState.Playing>(vm.State).Session.ViewerId);
        Assert.False(vm.IsReconnecting);
        Assert.Equal(1, Deletes(server, "v1"));

        vm.OnPlaybackFailed(ErrorText.StreamStopped);
        await vm.ReplaceTask;
        Assert.Equal("v3", Assert.IsType<PlayerState.Playing>(vm.State).Session.ViewerId);

        vm.OnPlaybackFailed(ErrorText.StreamStopped);
        Assert.Equal(ErrorText.StreamStopped, Assert.IsType<PlayerState.Failed>(vm.State).Message);
        await vm.StopTask;
        Assert.Equal(1, Deletes(server, "v3"));

        // Try again starts over with a fresh budget.
        vm.Retry();
        await vm.ReplaceTask;
        vm.OnPlaybackFailed(ErrorText.StreamStopped);
        await vm.ReplaceTask;
        Assert.IsType<PlayerState.Playing>(vm.State);
        vm.Dispose();
    }

    [Fact]
    public async Task The_restart_budget_refills_after_a_minute_of_playing()
    {
        var (vm, _, clock) = Make();
        vm.Play(News);
        await vm.ReplaceTask;
        vm.OnPlaybackFailed("x");
        await vm.ReplaceTask;
        vm.OnPlaybackFailed("x");
        await vm.ReplaceTask;
        vm.OnPlaybackRecovered(); // the picture plays
        clock.Advance(TimeSpan.FromSeconds(61));
        vm.OnPlaybackFailed("x");
        await vm.ReplaceTask;
        Assert.IsType<PlayerState.Playing>(vm.State);
        vm.Dispose();
    }

    [Fact]
    public async Task A_channel_that_never_plays_gives_up_however_slow_each_attempt_is()
    {
        var (vm, _, clock) = Make();
        vm.Play(News);
        await vm.ReplaceTask;
        vm.OnPlaybackFailed("x");
        await vm.ReplaceTask;
        clock.Advance(TimeSpan.FromMinutes(5));
        vm.OnPlaybackFailed("x");
        await vm.ReplaceTask;
        clock.Advance(TimeSpan.FromMinutes(5));
        vm.OnPlaybackFailed("x");
        Assert.IsType<PlayerState.Failed>(vm.State);
        vm.Dispose();
    }


    [Fact]
    public async Task A_second_403_fails_and_deletes_the_viewer()
    {
        var (vm, server, _) = Make();
        vm.Play(News);
        await vm.ReplaceTask;
        vm.OnPlaybackAuthError();
        await vm.ReplaceTask;
        vm.OnPlaybackAuthError();
        Assert.IsType<PlayerState.Failed>(vm.State);
        await vm.StopTask;
        Assert.Equal(1, Deletes(server, "v2"));
        vm.Dispose();
    }

    [Fact]
    public async Task A_heartbeat_404_opens_a_new_session_without_deleting_the_gone_one()
    {
        var beats = new SemaphoreSlim(0);
        var (vm, server, _) = Make(beats);
        server.On("POST", "/api/v1/sessions/v1/heartbeat", _ => FakeServer.Response(404, """{"error":"not found"}"""));
        vm.Play(News);
        await vm.ReplaceTask;
        beats.Release();
        await WaitFor(() => vm.State is PlayerState.Playing { Session.ViewerId: "v2" });
        Assert.Equal(0, Deletes(server, "v1"));
        vm.Dispose();
    }

    [Fact]
    public async Task Paused_fifteen_minutes_asks_then_stops_and_frees_the_tuner()
    {
        var (vm, server, clock) = Make();
        vm.Play(News);
        await vm.ReplaceTask;
        vm.OnPausedChanged(true);

        clock.Advance(TimeSpan.FromMinutes(15) - TimeSpan.FromSeconds(1));
        vm.TickIdle();
        Assert.Null(vm.IdlePrompt);

        clock.Advance(TimeSpan.FromSeconds(1));
        vm.TickIdle();
        Assert.Equal(TimeSpan.FromSeconds(60), vm.IdlePrompt);

        // A stray pointer move doesn't answer it.
        vm.NoteActivity();
        clock.Advance(TimeSpan.FromSeconds(60));
        vm.TickIdle();
        var failed = Assert.IsType<PlayerState.Failed>(vm.State);
        Assert.True(failed.IdleStop);
        Assert.Null(vm.IdlePrompt);
        await vm.StopTask;
        Assert.Equal(1, Deletes(server, "v1"));

        // Resume opens a new session.
        vm.Retry();
        await vm.ReplaceTask;
        Assert.IsType<PlayerState.Playing>(vm.State);
        vm.Dispose();
    }

    [Fact]
    public async Task Keep_watching_and_input_start_the_clock_over()
    {
        var (vm, _, clock) = Make();
        vm.Play(News);
        await vm.ReplaceTask;

        clock.Advance(TimeSpan.FromHours(3));
        vm.NoteActivity();
        clock.Advance(TimeSpan.FromHours(3));
        vm.TickIdle();
        Assert.Null(vm.IdlePrompt);

        clock.Advance(TimeSpan.FromHours(1));
        vm.TickIdle();
        Assert.NotNull(vm.IdlePrompt);
        vm.KeepWatching();
        Assert.Null(vm.IdlePrompt);
        clock.Advance(TimeSpan.FromMinutes(5));
        vm.TickIdle();
        Assert.IsType<PlayerState.Playing>(vm.State);
        vm.Dispose();
    }

    [Fact]
    public void Idle_rules()
    {
        var t0 = DateTimeOffset.UnixEpoch;
        Assert.Null(IdleWatch.Remaining(t0 + TimeSpan.FromHours(4) - TimeSpan.FromSeconds(1), t0, null));
        Assert.Equal(TimeSpan.FromSeconds(60), IdleWatch.Remaining(t0 + TimeSpan.FromHours(4), t0, null));
        Assert.Equal(TimeSpan.Zero, IdleWatch.Remaining(t0 + TimeSpan.FromHours(5), t0, null));
        // Input after the pause counts.
        Assert.Null(IdleWatch.Remaining(t0 + TimeSpan.FromMinutes(15), t0 + TimeSpan.FromMinutes(1), t0));
        Assert.Equal("Stopping in 42 s to free the tuner.", IdleWatch.PromptText(TimeSpan.FromSeconds(41.2)));
    }
}

using System;
using System.Collections.Generic;
using System.Linq;
using System.Threading.Tasks;
using Bowtie.Core;
using Bowtie.Core.ViewModels;
using BowtieXbox.Services;
using Windows.Foundation;
using Windows.System;
using Windows.UI;
using Windows.UI.Text;
using Windows.UI.Xaml;
using Windows.UI.Xaml.Automation;
using Windows.UI.Xaml.Controls;
using Windows.UI.Xaml.Input;
using Windows.UI.Xaml.Media;
using Windows.UI.Xaml.Navigation;

namespace BowtieXbox.Pages
{
    /// <summary>
    /// Grid guide: channels down (favorites first), two hours across from the
    /// current half hour, 12 hours loaded. D-pad moves between blocks; past a
    /// row's first or last block the view moves by half an hour
    /// (<see cref="GuideGrid.PageLeft"/> / <see cref="GuideGrid.PageRight"/>).
    /// A on a program offers Watch now (on air, a tuner free), Record (a
    /// clash offers Record anyway) and Record series. B goes back.
    /// </summary>
    public sealed partial class GuidePage : Page
    {
        private const string Hint = "A to watch or record · B back to channels";
        private const double ChannelColumn = 240;
        private const double RowHeight = 84;

        private static readonly SolidColorBrush OnAirBrush = new SolidColorBrush(Color.FromArgb(0xFF, 0x23, 0x2B, 0x34));
        private static readonly SolidColorBrush BlockBrush = new SolidColorBrush(Color.FromArgb(0xFF, 0x1A, 0x20, 0x27));

        private GuideGridViewModel? _vm;
        private BowtieClient? _forClient;
        private DateTimeOffset _viewStart;
        private (long ChannelId, DateTimeOffset Start)? _focusKey;
        private readonly Dictionary<(long, DateTimeOffset), Button> _buttons = new Dictionary<(long, DateTimeOffset), Button>();
        private bool _dialogOpen;

        /// <summary>What a block button stands for.</summary>
        private sealed class CellTag
        {
            public CellTag(GuideGridRow row, GuideProgram program, int index, int count)
            {
                Row = row;
                Program = program;
                Index = index;
                Count = count;
            }

            public GuideGridRow Row { get; }
            public GuideProgram Program { get; }
            public int Index { get; }
            public int Count { get; }
        }

        public GuidePage()
        {
            InitializeComponent();
            // Back from the player keeps the grid where it was.
            NavigationCacheMode = NavigationCacheMode.Required;
        }

        protected override async void OnNavigatedTo(NavigationEventArgs e)
        {
            base.OnNavigatedTo(e);
            try
            {
                var client = AppServices.Client;
                if (!ReferenceEquals(client, _forClient) || _vm == null)
                {
                    _forClient = client;
                    _vm = new GuideGridViewModel(client);
                    _focusKey = null;
                }
                if (_vm.Status != ChannelListStatus.Loaded) ShowStatus(busy: true, text: "Loading the guide…", retry: false);
                await _vm.RefreshAsync();
                if (!ReferenceEquals(Frame?.Content, this)) return;
                Render(resetView: _focusKey == null);
            }
            catch (Exception ex)
            {
                App.LogCrash("guide load", ex);
                ShowStatus(busy: false, text: ErrorText.SomethingWentWrong, retry: true);
            }
        }

        // ── Rendering ───────────────────────────────────────────────────────

        private void Render(bool resetView)
        {
            var vm = _vm;
            if (vm == null) return;
            switch (vm.Status)
            {
                case ChannelListStatus.Loading:
                    ShowStatus(busy: true, text: "Loading the guide…", retry: false);
                    return;
                case ChannelListStatus.Empty:
                    ShowStatus(busy: false, text: "No guide yet. Ask your admin to set up a guide source.", retry: true);
                    return;
                case ChannelListStatus.Failed:
                    ShowStatus(busy: false, text: vm.Error ?? ErrorText.SomethingWentWrong, retry: true);
                    return;
            }
            if (resetView || _viewStart < vm.WindowStart || _viewStart > vm.WindowEnd - GuideGrid.View)
            {
                _viewStart = vm.WindowStart;
            }
            StatusPanel.Visibility = Visibility.Collapsed;
            Spinner.IsActive = false;
            RetryButton.Visibility = Visibility.Collapsed;
            Scroller.Visibility = Visibility.Visible;
            BuildRows();
            FocusKeyOrFirst();
        }

        private double PerMinute()
        {
            var width = ListArea.ActualWidth > 0 ? ListArea.ActualWidth : 1600;
            return Math.Max(200, width - ChannelColumn - 8) / GuideGrid.View.TotalMinutes;
        }

        private void BuildRows()
        {
            var vm = _vm;
            if (vm == null) return;
            var perMinute = PerMinute();
            var zone = TimeZoneInfo.Local;
            var now = DateTimeOffset.UtcNow;

            TimeBar.Children.Clear();
            foreach (var mark in GuideGrid.SlotMarks(_viewStart))
            {
                var label = new TextBlock
                {
                    Text = GuideGrid.Clock(mark, zone),
                    FontSize = 20,
                    Foreground = (Brush)Application.Current.Resources["BowtieMuted"],
                };
                Canvas.SetLeft(label, ChannelColumn + (mark - _viewStart).TotalMinutes * perMinute + 8);
                TimeBar.Children.Add(label);
            }

            RowsPanel.Children.Clear();
            _buttons.Clear();
            foreach (var row in vm.Rows)
            {
                var line = new Grid { Height = RowHeight };
                line.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(ChannelColumn) });
                line.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });

                var name = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
                name.Children.Add(new TextBlock
                {
                    Text = (row.Channel.IsFavorite ? "★ " : "") + row.Channel.GuideNumber,
                    FontSize = 26,
                    FontWeight = FontWeights.SemiBold,
                });
                name.Children.Add(new TextBlock
                {
                    Text = row.Channel.Name,
                    FontSize = 18,
                    Foreground = (Brush)Application.Current.Resources["BowtieMuted"],
                    TextTrimming = TextTrimming.CharacterEllipsis,
                });
                line.Children.Add(name);

                var canvas = new Canvas { Height = RowHeight };
                Grid.SetColumn(canvas, 1);
                var cells = GuideGrid.Cells(row.Programs, _viewStart);
                if (cells.Count == 0)
                {
                    var none = new TextBlock
                    {
                        Text = "No information",
                        FontSize = 20,
                        Foreground = (Brush)Application.Current.Resources["BowtieMuted"],
                    };
                    Canvas.SetLeft(none, 12);
                    Canvas.SetTop(none, RowHeight / 2 - 14);
                    canvas.Children.Add(none);
                }
                for (var i = 0; i < cells.Count; i++)
                {
                    var cell = cells[i];
                    var button = BlockButton(row, cell, i, cells.Count, perMinute, zone, now);
                    Canvas.SetLeft(button, cell.OffsetMinutes * perMinute);
                    canvas.Children.Add(button);
                    _buttons[(row.Channel.Id, cell.Program.Start)] = button;
                }
                line.Children.Add(canvas);
                RowsPanel.Children.Add(line);
            }
        }

        private Button BlockButton(GuideGridRow row, GuideGrid.Cell cell, int index, int count, double perMinute,
            TimeZoneInfo zone, DateTimeOffset now)
        {
            var text = new StackPanel { Spacing = 2 };
            text.Children.Add(new TextBlock
            {
                Text = (cell.StartsBefore ? "‹ " : "") + GuideGrid.BlockTitle(cell.Program),
                FontSize = 22,
                TextTrimming = TextTrimming.CharacterEllipsis,
            });
            text.Children.Add(new TextBlock
            {
                Text = GuideGrid.Clock(cell.Program.Start, zone) + (cell.EndsAfter ? " ›" : ""),
                FontSize = 16,
                Foreground = (Brush)Application.Current.Resources["BowtieMuted"],
            });
            var button = new Button
            {
                Content = text,
                Width = Math.Max(8, cell.WidthMinutes * perMinute - 4),
                Height = RowHeight,
                HorizontalContentAlignment = HorizontalAlignment.Left,
                VerticalContentAlignment = VerticalAlignment.Center,
                Padding = new Thickness(12, 6, 12, 6),
                Background = GuideGrid.PhaseOf(cell.Program, now) == GuideGrid.Phase.Now ? OnAirBrush : BlockBrush,
                Tag = new CellTag(row, cell.Program, index, count),
            };
            AutomationProperties.SetName(button,
                $"Channel {row.Channel.GuideNumber}, {GuideGrid.BlockTitle(cell.Program)}, " +
                RecordingLogic.FormatWhen(cell.Program.Start, cell.Program.Stop, now, zone));
            button.Click += OnBlockClick;
            button.GotFocus += (_, __) => _focusKey = (row.Channel.Id, cell.Program.Start);
            return button;
        }

        private void FocusKeyOrFirst()
        {
            RowsPanel.UpdateLayout();
            Button? target = null;
            if (_focusKey is { } key && _buttons.TryGetValue(key, out var kept)) target = kept;
            if (target == null)
            {
                // The same channel's block in view now, else the first block.
                target = (_focusKey is { } k ? _buttons.Where(b => b.Key.Item1 == k.ChannelId).Select(b => b.Value).FirstOrDefault() : null)
                         ?? _buttons.Values.FirstOrDefault();
            }
            if (target == null) return;
            target.StartBringIntoView();
            target.Focus(FocusState.Keyboard);
        }

        private void ShowStatus(bool busy, string text, bool retry)
        {
            Scroller.Visibility = Visibility.Collapsed;
            TimeBar.Children.Clear();
            StatusPanel.Visibility = Visibility.Visible;
            Spinner.IsActive = busy;
            StatusText.Text = text;
            RetryButton.Visibility = retry ? Visibility.Visible : Visibility.Collapsed;
            if (retry) RetryButton.Focus(FocusState.Programmatic);
        }

        private void OnListAreaSizeChanged(object sender, SizeChangedEventArgs e)
        {
            ListArea.Clip = new RectangleGeometry { Rect = new Rect(0, 0, e.NewSize.Width, e.NewSize.Height) };
            if (Scroller.Visibility == Visibility.Visible && Math.Abs(e.NewSize.Width - e.PreviousSize.Width) > 1)
            {
                BuildRows();
                FocusKeyOrFirst();
            }
        }

        // ── Paging at a row's edges ─────────────────────────────────────────

        private void OnGridKeyDown(object sender, KeyRoutedEventArgs e)
        {
            if (_vm == null || _dialogOpen) return;
            if (!(FocusManager.GetFocusedElement() is Button button) || !(button.Tag is CellTag tag)) return;
            var right = e.Key == VirtualKey.Right || e.Key == VirtualKey.GamepadDPadRight || e.Key == VirtualKey.GamepadLeftThumbstickRight;
            var left = e.Key == VirtualKey.Left || e.Key == VirtualKey.GamepadDPadLeft || e.Key == VirtualKey.GamepadLeftThumbstickLeft;
            GuideGrid.Page? page = null;
            if (right && tag.Index == tag.Count - 1)
            {
                // Swallowed even at the window's end, so focus never jumps to another row.
                e.Handled = true;
                page = GuideGrid.PageRight(tag.Row.Programs, tag.Program, _viewStart, _vm.WindowEnd);
            }
            else if (left && tag.Index == 0)
            {
                e.Handled = true;
                page = GuideGrid.PageLeft(tag.Row.Programs, tag.Program, _viewStart, _vm.WindowStart);
            }
            if (page == null) return;
            _viewStart = page.ViewStart;
            _focusKey = (tag.Row.Channel.Id, page.FocusStart);
            BuildRows();
            FocusKeyOrFirst();
        }

        // ── Actions ─────────────────────────────────────────────────────────

        private async void OnBlockClick(object sender, RoutedEventArgs e)
        {
            if (!(sender is Button button) || !(button.Tag is CellTag tag) || _vm == null || _dialogOpen) return;
            try
            {
                var options = GuideGrid.OptionsFor(tag.Row.Channel, tag.Program, DateTimeOffset.UtcNow, TimeZoneInfo.Local);
                var action = await AskAsync(options);
                if (action == null) return;
                switch (action.Value)
                {
                    case GuideGrid.Action.Watch:
                        Frame.Navigate(typeof(PlayerPage), tag.Row.Channel);
                        break;
                    case GuideGrid.Action.Record:
                        await RecordAsync(tag, force: false);
                        break;
                    case GuideGrid.Action.Series:
                        await ShowOutcomeAsync(await _vm.RecordSeriesAsync(tag.Row.Channel.Id, tag.Program), tag);
                        Render(resetView: false);
                        break;
                }
            }
            catch (Exception ex)
            {
                App.LogCrash("guide action", ex);
                Notice(ErrorText.SomethingWentWrong);
            }
        }

        private async Task RecordAsync(CellTag tag, bool force)
        {
            if (_vm == null) return;
            var outcome = await _vm.RecordAsync(tag.Row.Channel.Id, tag.Program, force);
            if (outcome is ScheduleOutcome.Done) Render(resetView: false);
            await ShowOutcomeAsync(outcome, tag);
        }

        private async Task ShowOutcomeAsync(ScheduleOutcome outcome, CellTag tag)
        {
            switch (outcome)
            {
                case ScheduleOutcome.Done done:
                    Notice(done.Message);
                    break;
                case ScheduleOutcome.Failed failed:
                    Notice(failed.Message);
                    break;
                case ScheduleOutcome.Conflict conflict:
                    var dialog = new ContentDialog
                    {
                        Title = "Not enough tuners",
                        Content = new TextBlock { Text = conflict.Message, TextWrapping = TextWrapping.WrapWholeWords, FontSize = 22 },
                        PrimaryButtonText = "Record anyway",
                        CloseButtonText = "Cancel",
                        DefaultButton = ContentDialogButton.Close,
                    };
                    _dialogOpen = true;
                    ContentDialogResult result;
                    try
                    {
                        result = await dialog.ShowAsync();
                    }
                    finally
                    {
                        _dialogOpen = false;
                    }
                    if (result == ContentDialogResult.Primary) await RecordAsync(tag, force: true);
                    break;
            }
        }

        /// <summary>The program's dialog: its lines and one button per action; null on Cancel.</summary>
        private async Task<GuideGrid.Action?> AskAsync(GuideGrid.Options options)
        {
            GuideGrid.Action? chosen = null;
            var panel = new StackPanel { Spacing = 12 };
            foreach (var line in options.Lines)
            {
                panel.Children.Add(new TextBlock { Text = line, TextWrapping = TextWrapping.WrapWholeWords, FontSize = 20 });
            }
            var dialog = new ContentDialog
            {
                Title = options.Title,
                CloseButtonText = options.Actions.Count == 0 ? "OK" : "Cancel",
            };
            Button? first = null;
            foreach (var action in options.Actions)
            {
                var b = new Button
                {
                    Content = GuideGrid.Label(action),
                    Style = (Style)Application.Current.Resources["TvButton"],
                    HorizontalAlignment = HorizontalAlignment.Stretch,
                };
                var picked = action;
                b.Click += (_, __) =>
                {
                    chosen = picked;
                    dialog.Hide();
                };
                panel.Children.Add(b);
                first ??= b;
            }
            dialog.Content = new ScrollViewer { Content = panel, MaxHeight = 560 };
            if (first != null) dialog.Opened += (_, __) => first.Focus(FocusState.Keyboard);
            _dialogOpen = true;
            try
            {
                await dialog.ShowAsync();
            }
            finally
            {
                _dialogOpen = false;
            }
            return chosen;
        }

        private async void Notice(string text)
        {
            HintLabel.Text = text;
            await Task.Delay(TimeSpan.FromSeconds(5));
            if (HintLabel.Text == text) HintLabel.Text = Hint;
        }

        private async void OnRetry(object sender, RoutedEventArgs e)
        {
            if (_vm == null) return;
            ShowStatus(busy: true, text: "Loading the guide…", retry: false);
            await _vm.RefreshAsync();
            Render(resetView: true);
        }
    }
}

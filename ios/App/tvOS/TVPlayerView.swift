import SwiftUI
import AVKit
import AVFoundation
import BowtieKit

/// Full-screen tvOS player: native `AVPlayerViewController` transport with a
/// quality + stats tab panel via `customInfoViewControllers`.
struct TVPlayerView: View {
    let channel: Channel
    let serverURL: URL
    let maxQuality: String
    var nowTitle: String?
    /// When the program now on a channel ends (guide), for End of this program.
    var programEnd: (Channel) -> Date? = { _ in nil }
    @Bindable var playerModel: PlayerModel

    @Environment(\.dismiss) private var dismiss

    @State private var bridge = TVPlayerBridge()
    @State private var isStopping = false
    @State private var stallRetryTask: Task<Void, Never>?
    @State private var stallAttempt = 0
    @State private var indicatedBitrate: Double?
    @State private var droppedFrames: Int?
    @State private var statsPollTask: Task<Void, Never>?
    @State private var outOfWindowNotice: String?
    @State private var noticeHideTask: Task<Void, Never>?
    /// Survives channel changes here; gone when the player is.
    @State private var sleepTimer = SleepTimer()

    private static let stallBackoffs: [Duration] = [
        .seconds(1), .seconds(2), .seconds(4),
    ]
    private static let noticeHideDelay: Duration = .seconds(4)

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()

            TVPlayerContainer(
                bridge: bridge,
                maxQuality: maxQuality,
                selectedProfile: playerModel.selectedProfile,
                sessionMeta: sessionMetaOptional,
                indicatedBitrate: indicatedBitrate,
                droppedFrames: droppedFrames,
                signalLine: playerModel.signalStatsLine,
                onSelectProfile: { profile in
                    Task { await playerModel.setProfile(profile) }
                },
                sleepTimer: sleepTimer,
                sleepProgramEnd: programEnd(playerModel.currentChannel ?? channel),
                sleepWarning: sleepTimer.isWarning,
                idleKeepWatching: playerModel.idlePromptRemaining != nil
                    ? { playerModel.keepWatching() }
                    : nil,
                onActivity: { playerModel.noteActivity() }
            )
            .ignoresSafeArea()

            if let left = playerModel.idlePromptRemaining {
                // Keep watching is the player's contextual action (remote focus).
                IdlePromptBanner(remaining: left)
                    .padding(.top, 60)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            } else if sleepTimer.isWarning, let remaining = sleepTimer.remaining {
                // Keep watching is the player's contextual action (remote focus).
                SleepWarningBanner(remaining: remaining)
                    .padding(.top, 60)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            }

            if let note = playerModel.weakSignalNote {
                WeakSignalNote(text: note)
                    .padding(.top, sleepTimer.isWarning ? 150 : 60)
                    .padding(.trailing, 80)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topTrailing)
                    .allowsHitTesting(false)
            }

            if case .stalled = playerModel.state {
                stalledSpinner
            } else if case .starting = playerModel.state {
                stalledSpinner
            }

            if let notice = outOfWindowNotice {
                Text(notice)
                    .font(Theme.body(22))
                    .foregroundStyle(Theme.text)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 32)
                    .padding(.vertical, 18)
                    .background(Theme.bg.opacity(0.88))
                    .clipShape(RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous))
                    .padding(.bottom, 120)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
                    .transition(.opacity)
                    .accessibilityLabel(notice)
            }

            if isBlockingError {
                errorPanel
                    .padding(60)
            }
        }
        .navigationBarBackButtonHidden(isStopping)
        .onAppear {
            startStatsPolling()
        }
        .onDisappear {
            statsPollTask?.cancel()
            stallRetryTask?.cancel()
            Task { await playerModel.stop() }
        }
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.willTerminateNotification)) { _ in
            Task { await playerModel.stop() }
        }
        .onChange(of: playerModel.state) { _, newState in
            handleStateChange(newState)
        }
        .announcesWeakSignal(playerModel)
        .announcesSlowStart(playerModel)
        .onChange(of: bridge.playerErrorIsForbidden) { _, isForbidden in
            if isForbidden {
                bridge.playerErrorIsForbidden = false
                Task { await playerModel.playbackAuthFailed() }
            }
        }
        .onChange(of: bridge.playerDidStall) { _, stalled in
            if stalled {
                bridge.playerDidStall = false
                beginStallRecovery()
            }
        }
        .onChange(of: bridge.playerDidRecover) { _, recovered in
            if recovered {
                bridge.playerDidRecover = false
                stallRetryTask?.cancel()
                stallAttempt = 0
                if case .stalled = playerModel.state {
                    playerModel.resumePlaying()
                }
            }
        }
        .onChange(of: bridge.playerDidJumpToLive) { _, jumped in
            if jumped {
                bridge.playerDidJumpToLive = false
                showOutOfWindowNotice()
            }
        }
        .task(id: sessionIdentity) {
            await loadPlayerIfNeeded()
        }
        .drivesSleepTimer(sleepTimer) {
            Task { await leave() }
        }
        .drivesIdleWatch(playerModel) {
            bridge.player?.timeControlStatus == .paused
        }
        // SharePlay: bind the group to the AVPlayer, whichever came first.
        .task(id: coordinationKey) {
            if let group = playerModel.group, let player = bridge.player {
                group.coordinate(player)
            }
        }
        .alert(
            "Leave Watch Together?",
            isPresented: Binding(
                get: { playerModel.pendingGroupZap != nil },
                set: { if !$0 { playerModel.cancelGroupZap() } }
            ),
            presenting: playerModel.pendingGroupZap
        ) { zap in
            Button("Watch \(zap.name)", role: .destructive) {
                Task { await playerModel.confirmGroupZap(zap) }
            }
            Button("Keep Watching Together", role: .cancel) {
                playerModel.cancelGroupZap()
            }
        } message: { zap in
            Text("You're watching \(playerModel.currentChannel?.name ?? "this channel") with your group. Watching \(zap.name) leaves the group.")
        }
    }

    private var coordinationKey: String {
        let player = bridge.player.map { "\(ObjectIdentifier($0).hashValue)" } ?? "-"
        let group = playerModel.group.map { "\(ObjectIdentifier($0).hashValue)" } ?? "-"
        return "\(player)|\(group)"
    }

    private func showOutOfWindowNotice() {
        outOfWindowNotice = PlayerModel.outOfWindowNotice
        noticeHideTask?.cancel()
        noticeHideTask = Task { @MainActor in
            do {
                try await Task.sleep(for: Self.noticeHideDelay)
            } catch {
                return
            }
            guard !Task.isCancelled else { return }
            withAnimation(.easeOut(duration: 0.25)) {
                outOfWindowNotice = nil
            }
        }
    }

    // MARK: - Overlay chrome

    private var stalledSpinner: some View {
        VStack(spacing: 16) {
            ProgressView()
                .tint(Theme.amber)
                .scaleEffect(1.4)
            Text(playerModel.state == .stalled ? "Reconnecting…" : playerModel.startingText)
                .font(Theme.body(22))
                .multilineTextAlignment(.center)
                .foregroundStyle(Theme.dim)
        }
        .padding(28)
        .background(Theme.bg.opacity(0.75))
        .clipShape(RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous))
        .accessibilityLabel(playerModel.state == .stalled ? "Reconnecting" : (playerModel.isSlowStart ? StartingCopy.slowStart : "Starting"))
    }

    private var isBlockingError: Bool {
        switch playerModel.state {
        case .failed, .tunersBusy:
            return true
        default:
            return false
        }
    }

    @ViewBuilder
    private var errorPanel: some View {
        switch playerModel.state {
        case .tunersBusy(let sessions, let otherInUse):
            VStack(spacing: 20) {
                Text("All tuners are in use")
                    .font(Theme.title(28))
                    .foregroundStyle(Theme.alert)
                    .multilineTextAlignment(.center)

                if let otherApps = TunersBusyCopy.otherAppsLine(otherInUse: otherInUse) {
                    Text(otherApps)
                        .font(Theme.body(22))
                        .foregroundStyle(Theme.text)
                        .multilineTextAlignment(.center)
                }

                if !sessions.isEmpty {
                    VStack(alignment: .leading, spacing: 10) {
                        Text("Who's watching")
                            .font(Theme.label(18))
                            .foregroundStyle(Theme.dim)
                        ForEach(Array(sessions.enumerated()), id: \.offset) { _, session in
                            let names = session.viewers.map(\.username).joined(separator: ", ")
                            Text("\(session.channelName)\(names.isEmpty ? "" : " — \(names)")")
                                .font(Theme.body(20))
                                .foregroundStyle(Theme.text)
                        }
                    }
                    .frame(maxWidth: 640, alignment: .leading)
                    .padding(16)
                    .background(Theme.surface)
                    .clipShape(RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous))
                }

                errorActions
            }
            .padding(32)
            .background(Theme.bg.opacity(0.94))
            .clipShape(RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous)
                    .stroke(Theme.line, lineWidth: 1)
            )
            .focusSection()

        case .failed(let message):
            VStack(spacing: 20) {
                if playerModel.stoppedForIdle {
                    Text(IdleWatch.stoppedTitle)
                        .font(Theme.title(28))
                        .foregroundStyle(Theme.text)
                        .multilineTextAlignment(.center)
                }
                Text(message)
                    .font(Theme.body(24))
                    .foregroundStyle(playerModel.stoppedForIdle ? Theme.dim : Theme.alert)
                    .multilineTextAlignment(.center)
                errorActions
            }
            .padding(32)
            .background(Theme.bg.opacity(0.94))
            .clipShape(RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: Theme.cornerRadius, style: .continuous)
                    .stroke(Theme.line, lineWidth: 1)
            )
            .focusSection()

        default:
            EmptyView()
        }
    }

    /// Resume after "Still watching?" stopped playback; Try again otherwise.
    private var retryLabel: String {
        if case .failed = playerModel.state, playerModel.stoppedForIdle { return IdleWatch.resumeLabel }
        return "Try again"
    }

    private var errorActions: some View {
        HStack(spacing: 24) {
            Button {
                Task { await playerModel.retry() }
            } label: {
                Text(retryLabel)
                    .font(Theme.label(22))
            }
            .accessibilityLabel(retryLabel)

            Button {
                Task { await leave() }
            } label: {
                Text("Back")
                    .font(Theme.label(22))
            }
            .accessibilityLabel("Back")
        }
    }

    // MARK: - Playback wiring

    private var sessionIdentity: String {
        switch playerModel.state {
        case .playing(let s):
            return "\(s.viewerId)|\(s.playlistUrl)"
        case .stalled:
            if let s = playerModel.lastSession {
                return "stall|\(s.viewerId)|\(s.playlistUrl)"
            }
            return "stalled"
        default:
            return "\(playerModel.state)"
        }
    }

    private var sessionMetaOptional: SessionInfoMeta? {
        if case .playing(let s) = playerModel.state {
            return s.session
        }
        return playerModel.lastSession?.session
    }

    private func loadPlayerIfNeeded() async {
        let session: CreatedSession?
        switch playerModel.state {
        case .playing(let s):
            session = s
        case .stalled:
            session = playerModel.lastSession
        default:
            session = nil
        }
        guard let session else {
            if case .idle = playerModel.state {
                bridge.replacePlayer(nil)
            } else if case .tunersBusy = playerModel.state {
                bridge.replacePlayer(nil)
            }
            return
        }

        let url = ServerURL.resolve(path: session.playlistUrl, against: serverURL)
        SharedItemIdentity.register(playlistURL: url, sessionId: session.session?.id)
        bridge.load(url: url)
        stallAttempt = 0
    }

    private func handleStateChange(_ newState: PlayerModel.State) {
        switch newState {
        case .playing:
            stallAttempt = 0
            stallRetryTask?.cancel()
        case .starting:
            stallRetryTask?.cancel()
        case .stalled:
            break
        case .failed, .tunersBusy:
            stallRetryTask?.cancel()
            bridge.replacePlayer(nil)
        case .idle:
            stallRetryTask?.cancel()
            bridge.replacePlayer(nil)
        }
    }

    private func beginStallRecovery() {
        guard playerModel.lastSession != nil || {
            if case .playing = playerModel.state { return true }
            return false
        }() else { return }

        if case .playing = playerModel.state {
            playerModel.markStalled()
        }
        guard case .stalled = playerModel.state else { return }

        stallRetryTask?.cancel()
        stallRetryTask = Task { @MainActor in
            while !Task.isCancelled {
                if stallAttempt >= Self.stallBackoffs.count {
                    // Opens a new session by itself (RecoveryBudget), else fails.
                    await playerModel.playbackFailed()
                    return
                }
                let delay = Self.stallBackoffs[stallAttempt]
                stallAttempt += 1
                do {
                    try await Task.sleep(for: delay)
                } catch {
                    return
                }
                guard !Task.isCancelled else { return }
                guard case .stalled = playerModel.state else { return }
                if let session = playerModel.lastSession {
                    let url = ServerURL.resolve(path: session.playlistUrl, against: serverURL)
                    SharedItemIdentity.register(playlistURL: url, sessionId: session.session?.id)
                    bridge.load(url: url)
                }
            }
        }
    }

    private func startStatsPolling() {
        statsPollTask?.cancel()
        statsPollTask = Task { @MainActor in
            while !Task.isCancelled {
                let sample = bridge.accessLogSample()
                indicatedBitrate = sample.bitrate
                droppedFrames = sample.dropped
                do {
                    try await Task.sleep(for: .seconds(1))
                } catch {
                    return
                }
            }
        }
    }

    @MainActor
    private func leave() async {
        guard !isStopping else { return }
        isStopping = true
        stallRetryTask?.cancel()
        await playerModel.stop()
        dismiss()
    }
}

// MARK: - Bridge (player ownership + error / stall flags)

@MainActor
@Observable
final class TVPlayerBridge {
    var player: AVPlayer?
    var playerErrorIsForbidden = false
    var playerDidStall = false
    var playerDidRecover = false
    /// Out-of-window clamp: position fell before seekable start → jumped to live edge.
    var playerDidJumpToLive = false

    private var itemStatusObs: NSKeyValueObservation?
    private var itemKeepUpObs: NSKeyValueObservation?
    private var itemEmptyObs: NSKeyValueObservation?
    private var seekableObs: NSKeyValueObservation?
    private var timeControlObs: NSKeyValueObservation?
    private var failedObserver: NSObjectProtocol?
    /// Saved audio language / captions choice, applied per item.
    @ObservationIgnored private let mediaMemory = MediaSelectionMemory()
    private var periodicTimeObserver: Any?
    /// Startup buffering is not a stall; StallGate decides (shared with iOS).
    private var stallGate = StallGate()
    private var stallTicker: Task<Void, Never>?
    private var now: TimeInterval { ProcessInfo.processInfo.systemUptime }

    func load(url: URL) {
        let item = AVPlayerItem(url: url)
        if let player {
            player.replaceCurrentItem(with: item)
        } else {
            let p = AVPlayer(playerItem: item)
            player = p
        }
        observe(item: item)
        stallGate.loaded(at: now)
        startStallTicker()
        // In a SharePlay group with others, the coordinator applies the group's
        // play/pause state; an autoplay here would un-pause everyone.
        if player?.playbackCoordinator.otherParticipants.isEmpty ?? true {
            player?.play()
        }
    }

    private func startStallTicker() {
        stallTicker?.cancel()
        stallTicker = Task { @MainActor [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                guard let self, !Task.isCancelled else { return }
                if self.stallGate.check(at: self.now) == .stalled {
                    self.playerDidStall = true
                }
            }
        }
    }

    func replacePlayer(_ newPlayer: AVPlayer?) {
        tearDownObservers()
        player?.pause()
        player?.replaceCurrentItem(with: nil)
        player = newPlayer
    }

    func accessLogSample() -> (bitrate: Double?, dropped: Int?) {
        guard let event = player?.currentItem?.accessLog()?.events.last else {
            return (nil, nil)
        }
        let bitrate: Double? = event.indicatedBitrate > 0 ? event.indicatedBitrate : nil
        let dropped: Int? = event.numberOfDroppedVideoFrames >= 0
            ? event.numberOfDroppedVideoFrames
            : nil
        return (bitrate, dropped)
    }

    private func observe(item: AVPlayerItem) {
        tearDownObservers()
        mediaMemory.watch(item)

        itemStatusObs = item.observe(\.status, options: [.new]) { [weak self] item, _ in
            Task { @MainActor in
                self?.handleItemStatus(item)
            }
        }
        itemKeepUpObs = item.observe(\.isPlaybackLikelyToKeepUp, options: [.new]) { [weak self] item, _ in
            Task { @MainActor in
                self?.handleBufferState(item)
            }
        }
        itemEmptyObs = item.observe(\.isPlaybackBufferEmpty, options: [.new]) { [weak self] item, _ in
            Task { @MainActor in
                self?.handleBufferState(item)
            }
        }
        seekableObs = item.observe(\.seekableTimeRanges, options: [.new]) { [weak self] _, _ in
            Task { @MainActor in
                self?.clampIfBehindSeekableWindow()
            }
        }
        if let player {
            timeControlObs = player.observe(\.timeControlStatus, options: [.new]) { [weak self] player, _ in
                Task { @MainActor in
                    self?.handleTimeControl(player)
                }
            }
            let interval = CMTime(seconds: 2, preferredTimescale: 600)
            periodicTimeObserver = player.addPeriodicTimeObserver(
                forInterval: interval,
                queue: .main
            ) { [weak self] _ in
                Task { @MainActor in
                    self?.clampIfBehindSeekableWindow()
                }
            }
        }

        failedObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemFailedToPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] note in
            Task { @MainActor in
                let error = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? Error
                self?.handleFailure(error)
            }
        }
    }

    /// When playback position is before the first seekable range start, seek to
    /// the live edge (range end) and flag the out-of-window notice.
    func clampIfBehindSeekableWindow() {
        guard let player, let item = player.currentItem else { return }
        let ranges = item.seekableTimeRanges
        guard let value = ranges.first else { return }
        let range = value.timeRangeValue
        guard range.duration.isNumeric, range.duration.seconds > 0 else { return }
        let current = player.currentTime()
        guard current.isNumeric else { return }
        let start = range.start
        if CMTimeCompare(current, start) < 0 {
            let liveEdge = CMTimeRangeGetEnd(range)
            player.seek(to: liveEdge, toleranceBefore: .zero, toleranceAfter: .zero)
            playerDidJumpToLive = true
        }
    }

    private func handleItemStatus(_ item: AVPlayerItem) {
        switch item.status {
        case .failed:
            handleFailure(item.error)
        case .readyToPlay:
            playerDidRecover = true
            mediaMemory.itemReady(item)
        case .unknown:
            break
        @unknown default:
            break
        }
    }

    private func handleBufferState(_ item: AVPlayerItem) {
        // Live HLS underrun: StallGate reports a stall only if it outlasts its grace.
        if item.isPlaybackBufferEmpty && !item.isPlaybackLikelyToKeepUp,
           player?.timeControlStatus == .waitingToPlayAtSpecifiedRate {
            stallGate.waiting(at: now)
        }
    }

    private func handleTimeControl(_ player: AVPlayer) {
        switch player.timeControlStatus {
        case .playing:
            if stallGate.playing(at: now) == .recovered {
                playerDidRecover = true
            }
        case .waitingToPlayAtSpecifiedRate:
            stallGate.waiting(at: now)
        case .paused:
            stallGate.paused(at: now)
        @unknown default:
            break
        }
    }

    private func handleFailure(_ error: Error?) {
        if Self.isForbidden(error) {
            playerErrorIsForbidden = true
        } else {
            playerDidStall = true
        }
    }

    static func isForbidden(_ error: Error?) -> Bool {
        var current: NSError? = error as NSError?
        while let err = current {
            if err.domain == NSURLErrorDomain && err.code == NSURLErrorUserAuthenticationRequired {
                return true
            }
            for key in ["HTTPStatusCode", "statusCode", "httpStatus"] {
                if let status = err.userInfo[key] as? Int, status == 403 {
                    return true
                }
                if let status = err.userInfo[key] as? NSNumber, status.intValue == 403 {
                    return true
                }
            }
            if err.localizedDescription.contains("403") {
                return true
            }
            current = err.userInfo[NSUnderlyingErrorKey] as? NSError
        }
        return false
    }

    private func tearDownObservers() {
        mediaMemory.stop()
        stallTicker?.cancel()
        stallTicker = nil
        itemStatusObs?.invalidate()
        itemKeepUpObs?.invalidate()
        itemEmptyObs?.invalidate()
        seekableObs?.invalidate()
        timeControlObs?.invalidate()
        if let player, let periodicTimeObserver {
            player.removeTimeObserver(periodicTimeObserver)
        }
        periodicTimeObserver = nil
        seekableObs = nil
        itemStatusObs = nil
        itemKeepUpObs = nil
        itemEmptyObs = nil
        timeControlObs = nil
        if let failedObserver {
            NotificationCenter.default.removeObserver(failedObserver)
            self.failedObserver = nil
        }
    }
}

// MARK: - AVPlayerViewController + custom info panels

private struct TVPlayerContainer: UIViewControllerRepresentable {
    var bridge: TVPlayerBridge
    var maxQuality: String
    var selectedProfile: String
    var sessionMeta: SessionInfoMeta?
    var indicatedBitrate: Double?
    var droppedFrames: Int?
    var signalLine: String?
    var onSelectProfile: (String) -> Void
    var sleepTimer: SleepTimer
    var sleepProgramEnd: Date?
    var sleepWarning: Bool
    /// Set while "Still watching?" is up: the contextual Keep watching answers it.
    var idleKeepWatching: (() -> Void)?
    /// Any remote press or touch-surface tap ("Still watching?").
    var onActivity: () -> Void = {}

    func makeUIViewController(context: Context) -> AVPlayerViewController {
        let vc = AVPlayerViewController()
        context.coordinator.onActivity = onActivity
        context.coordinator.watchActivity(on: vc.view)
        // Spec D: native live-DVR scrubber (do not force linear-only playback).
        vc.showsPlaybackControls = true
        vc.requiresLinearPlayback = false
        vc.player = bridge.player
        context.coordinator.installInfoPanels(on: vc, sleepTimer: sleepTimer, programEnd: sleepProgramEnd)
        return vc
    }

    func updateUIViewController(_ vc: AVPlayerViewController, context: Context) {
        if vc.player !== bridge.player {
            vc.player = bridge.player
        }
        context.coordinator.maxQuality = maxQuality
        context.coordinator.selectedProfile = selectedProfile
        context.coordinator.onSelectProfile = onSelectProfile
        context.coordinator.refreshQualityPanel()
        context.coordinator.refreshStatsPanel(
            meta: sessionMeta,
            indicatedBitrate: indicatedBitrate,
            droppedFrames: droppedFrames,
            signalLine: signalLine
        )
        context.coordinator.onActivity = onActivity
        context.coordinator.sleep.update(
            vc,
            timer: sleepTimer,
            programEnd: sleepProgramEnd,
            warning: sleepWarning,
            idleKeepWatching: idleKeepWatching
        )
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(
            maxQuality: maxQuality,
            selectedProfile: selectedProfile,
            onSelectProfile: onSelectProfile
        )
    }

    @MainActor
    final class Coordinator {
        var maxQuality: String
        var selectedProfile: String
        var onSelectProfile: (String) -> Void

        private var qualityHost: UIHostingController<TVQualityPanel>?
        private var statsHost: UIHostingController<TVStatsPanel>?
        let sleep = TVSleepTimerSupport()
        private let activityWatcher = ActivityWatcher()
        var onActivity: () -> Void {
            get { activityWatcher.onActivity }
            set { activityWatcher.onActivity = newValue }
        }

        /// Sees every remote press and touch-surface tap without taking it
        /// from the player's own controls.
        func watchActivity(on view: UIView) {
            let presses = UITapGestureRecognizer(target: activityWatcher, action: #selector(ActivityWatcher.seen))
            presses.allowedPressTypes = [
                UIPress.PressType.select, .playPause, .menu, .upArrow, .downArrow, .leftArrow, .rightArrow,
            ].map { NSNumber(value: $0.rawValue) }
            presses.cancelsTouchesInView = false
            presses.delegate = activityWatcher
            view.addGestureRecognizer(presses)
            let touches = UITapGestureRecognizer(target: activityWatcher, action: #selector(ActivityWatcher.seen))
            touches.allowedTouchTypes = [NSNumber(value: UITouch.TouchType.indirect.rawValue)]
            touches.cancelsTouchesInView = false
            touches.delegate = activityWatcher
            view.addGestureRecognizer(touches)
        }

        init(
            maxQuality: String,
            selectedProfile: String,
            onSelectProfile: @escaping (String) -> Void
        ) {
            self.maxQuality = maxQuality
            self.selectedProfile = selectedProfile
            self.onSelectProfile = onSelectProfile
        }

        func installInfoPanels(on vc: AVPlayerViewController, sleepTimer: SleepTimer, programEnd: Date?) {
            let quality = UIHostingController(
                rootView: TVQualityPanel(
                    maxQuality: maxQuality,
                    selectedProfile: selectedProfile,
                    onSelect: { [weak self] profile in
                        self?.onSelectProfile(profile)
                    }
                )
            )
            quality.title = "Quality"

            let stats = UIHostingController(
                rootView: TVStatsPanel(
                    meta: nil,
                    indicatedBitrate: nil,
                    droppedFrames: nil,
                    signalLine: nil
                )
            )
            stats.title = "Stats"

            qualityHost = quality
            statsHost = stats
            vc.customInfoViewControllers = [
                quality,
                sleep.makePanel(timer: sleepTimer, programEnd: programEnd),
                stats,
            ]
        }

        func refreshQualityPanel() {
            qualityHost?.rootView = TVQualityPanel(
                maxQuality: maxQuality,
                selectedProfile: selectedProfile,
                onSelect: { [weak self] profile in
                    self?.onSelectProfile(profile)
                }
            )
        }

        func refreshStatsPanel(
            meta: SessionInfoMeta?,
            indicatedBitrate: Double?,
            droppedFrames: Int?,
            signalLine: String?
        ) {
            statsHost?.rootView = TVStatsPanel(
                meta: meta,
                indicatedBitrate: indicatedBitrate,
                droppedFrames: droppedFrames,
                signalLine: signalLine
            )
        }
    }
}

// MARK: - Info panel content

/// Quality picker hosted inside `AVPlayerViewController.customInfoViewControllers`.
private struct TVQualityPanel: View {
    let maxQuality: String
    let selectedProfile: String
    let onSelect: (String) -> Void

    var body: some View {
        List {
            // Choices are a ceiling: playback adapts below it.
            Text("The most this player will use")
                .font(.caption)
                .foregroundStyle(.secondary)
            Button {
                onSelect("")
            } label: {
                qualityRow(title: "Auto", selected: selectedProfile.isEmpty)
            }

            ForEach(GuideLogic.allowedProfiles(maxQuality: maxQuality), id: \.self) { profile in
                Button {
                    onSelect(profile)
                } label: {
                    qualityRow(
                        title: profile.capitalized,
                        selected: selectedProfile == profile
                    )
                }
            }
        }
        .listStyle(.grouped)
        .focusSection()
    }

    private func qualityRow(title: String, selected: Bool) -> some View {
        HStack {
            Text(title)
                .font(Theme.label(28))
                .foregroundStyle(Theme.text)
            Spacer()
            if selected {
                Image(systemName: "checkmark")
                    .foregroundStyle(Theme.amber)
            }
        }
    }
}

/// Stats-for-nerds hosted as an info tab (reuses `StatsOverlay` layout tokens).
private struct TVStatsPanel: View {
    let meta: SessionInfoMeta?
    let indicatedBitrate: Double?
    let droppedFrames: Int?
    let signalLine: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            Text("Playback stats")
                .font(Theme.title(28))
                .foregroundStyle(Theme.text)

            StatsOverlay(
                meta: meta,
                indicatedBitrate: indicatedBitrate,
                droppedFrames: droppedFrames,
                signalLine: signalLine
            )
            .scaleEffect(1.35, anchor: .topLeading)

            Spacer(minLength: 0)
        }
        .padding(40)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Theme.bg)
        .focusSection()
    }
}

#Preview {
    NavigationStack {
        TVPlayerView(
            channel: Channel(id: 1, guideNumber: "7.1", name: "Local News", logoUrl: ""),
            serverURL: URL(string: "http://127.0.0.1:8400")!,
            maxQuality: "high",
            nowTitle: "Evening Report",
            playerModel: PlayerModel(
                client: BowtieClient(
                    server: URL(string: "http://127.0.0.1:8400")!,
                    store: InMemorySessionStore()
                ),
                caps: Caps.make(maxHeight: 2160)
            )
        )
    }
}

/// Watches remote presses and touch-surface taps for "Still watching?"
/// without taking them from the player's own controls: it notes each one as
/// it arrives and declines to handle it.
final class ActivityWatcher: NSObject, UIGestureRecognizerDelegate {
    var onActivity: () -> Void = {}

    @objc func seen() {
        onActivity()
    }

    func gestureRecognizer(
        _ gestureRecognizer: UIGestureRecognizer,
        shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer
    ) -> Bool {
        true
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive press: UIPress) -> Bool {
        onActivity()
        return false
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        onActivity()
        return false
    }
}

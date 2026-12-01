import SwiftUI
import BowtieKit

@main
struct BowtieApp: App {
    @UIApplicationDelegateAdaptor(BowtieAppDelegate.self) private var appDelegate
    @State private var appModel = AppModel(store: KeychainSessionStore())

    var body: some Scene {
        WindowGroup {
            RootView(appModel: appModel)
                .preferredColorScheme(.dark)
        }
    }
}

/// Hands background download events back to `DownloadsManager`, so a
/// download that finished while the app was suspended is saved.
@MainActor
final class BowtieAppDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        DownloadsManager.shared.attach()
        return true
    }

    func application(
        _ application: UIApplication,
        handleEventsForBackgroundURLSession identifier: String,
        completionHandler: @escaping () -> Void
    ) {
        DownloadsManager.shared.backgroundCompletion = completionHandler
        DownloadsManager.shared.attach()
    }
}

// MARK: - Root

/// Routes on `AppModel.phase`. Owns `PlayerModel` so leaving `.ready`
/// (sign-out / change-server) can stop a live session even as the list tears down.
@MainActor
struct RootView: View {
    @Bindable var appModel: AppModel
    @State private var playerModel: PlayerModel?
    @State private var downloads = DownloadsManager.shared
    @State private var showDownloads = false
    /// iPhone Duo: the fold, for the Connect and Sign in screens.
    @State private var foldLayout: FoldLayout?

    var body: some View {
        Group {
            switch appModel.phase {
            case .connect:
                ConnectView(appModel: appModel)
                    .foldLeadingPane(foldLayout)
                    .overlay(alignment: .topTrailing) { offlineDownloadsButton }
            case .login:
                LoginView(appModel: appModel)
                    .foldLeadingPane(foldLayout)
                    .overlay(alignment: .topTrailing) { offlineDownloadsButton }
            case .checking:
                CheckingView()
            case .ready:
                if let playerModel {
                    ChannelListView(appModel: appModel, playerModel: playerModel)
                } else {
                    CheckingView()
                }
            }
        }
        .background {
            ZStack {
                // Fills the other side of the fold when the column moves off it.
                Theme.bg.ignoresSafeArea()
                Color.clear.readsFoldLayout($foldLayout)
            }
        }
        .animation(.easeInOut(duration: 0.18), value: appModel.phase)
        .task(id: appModel.phase) {
            switch appModel.phase {
            case .checking:
                await appModel.start()
            case .ready:
                ensurePlayerModel()
            case .connect, .login:
                break
            }
        }
        // SharePlay: sessions arrive for the app's lifetime.
        .task {
            await downloads.refresh()
        }
        .task {
            #if SHAREPLAY
            await appModel.observeGroupSessions()
            #endif
        }
        .onChange(of: appModel.pendingGroupJoin?.id) { _, _ in
            handOverGroupJoin()
        }
        .alert(
            "Watch Together",
            isPresented: Binding(
                get: { appModel.watchTogetherMessage != nil },
                set: { if !$0 { appModel.watchTogetherMessage = nil } }
            )
        ) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(appModel.watchTogetherMessage ?? "")
        }
        .onChange(of: appModel.phase) { previous, phase in
            // Real leave: stop playback when auth shell replaces the guide.
            if previous == .ready && phase != .ready {
                let model = playerModel
                playerModel = nil
                if let model {
                    Task { await model.stop() }
                }
            }
        }
    }

    /// Downloads play without the server, so they stay reachable when it
    /// can't be reached (or before signing in again).
    @ViewBuilder
    private var offlineDownloadsButton: some View {
        if !downloads.items.isEmpty {
            Button {
                showDownloads = true
            } label: {
                Label("Downloads", systemImage: "arrow.down.circle")
                    .font(Theme.label(15))
                    .foregroundStyle(Theme.amber)
                    .padding(12)
            }
            .accessibilityHint("Watch recordings saved on this device")
            .sheet(isPresented: $showDownloads) {
                NavigationStack {
                    DownloadsView(client: nil)
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                DoneToolbarButton { showDownloads = false }
                            }
                        }
                }
            }
        }
    }

    private func ensurePlayerModel() {
        guard playerModel == nil, let client = appModel.client else { return }
        playerModel = PlayerModel(client: client, caps: Caps.current())
        handOverGroupJoin()
    }

    /// A SharePlay group the app model accepted goes to the player once one
    /// exists for the (possibly just switched-to) server.
    private func handOverGroupJoin() {
        guard appModel.phase == .ready, let playerModel, let request = appModel.takeGroupJoin() else {
            return
        }
        Task { await playerModel.receiveGroup(request.group) }
    }
}

// MARK: - Checking

private struct CheckingView: View {
    var body: some View {
        VStack(spacing: 16) {
            Text("Bowtie")
                .font(Theme.channelNumber(40))
                .foregroundStyle(Theme.amber)
            ProgressView()
                .tint(Theme.amber)
            Text("Signing in…")
                .font(Theme.body(15))
                .foregroundStyle(Theme.dim)
        }
        .bowtieScreenBackground()
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Signing in")
    }
}

#Preview("Connect") {
    RootView(appModel: AppModel(store: InMemorySessionStore()))
}

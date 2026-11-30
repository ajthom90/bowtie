import Foundation
import Observation
import BowtieKit

/// Offline downloads on iPhone and iPad: prepares a recording on the server,
/// downloads the MP4 with a background URLSession (keeps going when the app
/// is suspended, Wi-Fi only unless allowed), keeps the files and their
/// metadata on disk, and holds the local resume position until the server
/// can take it.
@Observable
@MainActor
final class DownloadsManager: NSObject {
    static let shared = DownloadsManager()

    static let sessionIdentifier = "app.bowtie.downloads"
    nonisolated static let allowMobileDataKey = "downloads.allowMobileData"
    private static let preparePoll: Duration = .milliseconds(1500)

    /// Downloads on the device, newest first.
    private(set) var items: [OfflineDownload] = []
    /// Live state of downloads still in progress, by key.
    private(set) var transfers: [String: TransferState] = [:]
    /// Recording id → progress (0…1) while the server prepares it.
    private(set) var preparing: [Int64: Double] = [:]
    /// A one-line result or error to show.
    var message: String?

    var allowMobileData: Bool {
        get { UserDefaults.standard.bool(forKey: Self.allowMobileDataKey) }
        set { UserDefaults.standard.set(newValue, forKey: Self.allowMobileDataKey) }
    }

    /// From the app delegate: iOS relaunched the app for finished downloads.
    @ObservationIgnored var backgroundCompletion: (() -> Void)?

    @ObservationIgnored nonisolated let store: OfflineDownloadStore
    @ObservationIgnored private var backgroundSession: URLSession?

    /// Created on first use (also when iOS relaunches the app for finished downloads).
    private var session: URLSession {
        if let backgroundSession { return backgroundSession }
        let config = URLSessionConfiguration.background(withIdentifier: Self.sessionIdentifier)
        config.sessionSendsLaunchEvents = true
        config.isDiscretionary = false
        let made = URLSession(configuration: config, delegate: self, delegateQueue: nil)
        backgroundSession = made
        return made
    }

    /// Reconnects to the background session (app launch, or iOS waking the app).
    func attach() {
        _ = session
    }

    override private init() {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        var root = base.appendingPathComponent("Recordings", isDirectory: true)
        try? FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        // Large and re-downloadable: never in iCloud backups.
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? root.setResourceValues(values)
        store = OfflineDownloadStore(root: root)
        super.init()
    }

    /// Reads the downloads and reattaches to transfers still running.
    func refresh() async {
        items = store.list()
        let tasks = await session.allTasks
        var live: [String: TransferState] = [:]
        for task in tasks {
            guard let key = task.taskDescription, task.state == .running || task.state == .suspended else { continue }
            let total = task.countOfBytesExpectedToReceive
            live[key] = task.countOfBytesReceived > 0 ? .running(bytes: task.countOfBytesReceived, total: total) : .queued
        }
        for d in items where !d.complete {
            if let state = live[d.key] {
                transfers[d.key] = state
            } else if case .failed? = transfers[d.key] {
                // Keep the reason.
            } else {
                transfers[d.key] = .missing
            }
        }
    }

    func item(for recording: Recording, server: URL) -> OfflineDownload? {
        let key = OfflineDownloadStore.key(server: server, recordingId: recording.id)
        return items.first { $0.key == key }
    }

    func videoURL(for d: OfflineDownload) -> URL { store.videoURL(d.key) }

    /// Prepares `recording` on the server (following its progress), checks
    /// there's room, and starts the background download.
    func download(_ recording: Recording, client: BowtieClient) async {
        guard preparing[recording.id] == nil else { return }
        preparing[recording.id] = 0
        defer { preparing[recording.id] = nil }
        do {
            let ready = try await prepare(recording.id, client: client)
            let free = Self.freeBytes(at: store.root)
            guard DownloadLogic.hasRoom(free: free, size: ready.sizeBytes) else {
                message = DownloadLogic.noRoomMessage(size: ready.sizeBytes, free: free)
                return
            }
            let server = client.serverURL
            let key = OfflineDownloadStore.key(server: server, recordingId: recording.id)
            await cancelTask(key)
            store.delete(key)
            try store.save(OfflineDownload(
                key: key,
                server: server.absoluteString,
                recording: recording,
                fileName: ready.fileName,
                sizeBytes: ready.sizeBytes,
                positionSec: ready.positionSec
            ))
            var request = URLRequest(url: ServerURL.resolve(path: ready.url, against: server))
            request.allowsCellularAccess = allowMobileData
            request.allowsExpensiveNetworkAccess = allowMobileData
            let task = session.downloadTask(with: request)
            task.taskDescription = key
            task.countOfBytesClientExpectsToReceive = ready.sizeBytes
            task.resume()
            transfers[key] = .queued
            items = store.list()
            message = "Downloading \u{201C}\(recording.title)\u{201D}. It's in Downloads."
        } catch is CancellationError {
            return
        } catch let failure as PrepareFailed {
            message = failure.message
        } catch {
            message = DownloadLogic.errorMessage(error)
        }
    }

    func delete(_ d: OfflineDownload) async {
        await cancelTask(d.key)
        store.delete(d.key)
        transfers[d.key] = nil
        items = store.list()
    }

    /// Sign-out: every download on the device goes.
    func deleteAll() async {
        for task in await session.allTasks { task.cancel() }
        store.deleteAll()
        transfers = [:]
        items = []
    }

    /// Saves the local resume position (from the offline player).
    func savePosition(key: String, seconds: Double) {
        guard let sec = RecordingLogic.positionToSave(seconds: seconds) else { return }
        store.update(key) {
            $0.positionSec = sec
            $0.positionSynced = false
        }
        items = store.list()
    }

    /// Sends positions saved offline to `client`'s server (best-effort).
    func syncPositions(client: BowtieClient) async {
        let server = client.serverURL.absoluteString
        for d in store.list() where !d.positionSynced && d.server == server {
            do {
                try await client.saveRecordingPosition(id: d.recording.id, positionSec: d.positionSec)
                store.update(d.key) { cur in
                    // A newer local save while sending stays unsynced.
                    if cur.positionSec == d.positionSec { cur.positionSynced = true }
                }
            } catch {
                // Offline, or the recording is gone on the server: next time.
            }
        }
        items = store.list()
    }

    // MARK: - Private

    private func prepare(_ id: Int64, client: BowtieClient) async throws -> RecordingDownload {
        while true {
            let d = try await client.prepareRecordingDownload(id: id)
            switch d.state {
            case RecordingDownload.ready:
                return d
            case RecordingDownload.failed:
                throw PrepareFailed(message: d.error.isEmpty ? "Preparing the download failed. Try again." : d.error)
            default:
                preparing[id] = min(max(d.progress, 0), 1)
                try await Task.sleep(for: Self.preparePoll)
            }
        }
    }

    private func cancelTask(_ key: String) async {
        for task in await session.allTasks where task.taskDescription == key {
            task.cancel()
        }
    }

    private static func freeBytes(at url: URL) -> Int64 {
        let values = try? url.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey])
        return values?.volumeAvailableCapacityForImportantUsage ?? 0
    }

    private func finished(key: String, size: Int64) {
        store.update(key) {
            $0.complete = true
            $0.sizeBytes = size
        }
        transfers[key] = nil
        items = store.list()
    }

    private func failed(key: String, reason: String) {
        transfers[key] = .failed(reason)
        items = store.list()
    }

    private func progressed(key: String, bytes: Int64, total: Int64) {
        transfers[key] = .running(bytes: bytes, total: total)
    }

    private struct PrepareFailed: LocalizedError {
        let message: String
        var errorDescription: String? { message }
    }
}

extension DownloadsManager: URLSessionDownloadDelegate {
    nonisolated func urlSession(
        _ session: URLSession,
        downloadTask: URLSessionDownloadTask,
        didFinishDownloadingTo location: URL
    ) {
        guard let key = downloadTask.taskDescription else { return }
        let status = (downloadTask.response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            Task { @MainActor in self.failed(key: key, reason: DownloadLogic.httpFailure(status)) }
            return
        }
        // The file at `location` is gone once this returns: move it now.
        let dest = store.videoURL(key)
        do {
            guard FileManager.default.fileExists(atPath: store.folder(key).path) else { return } // removed meanwhile
            try? FileManager.default.removeItem(at: dest)
            try FileManager.default.moveItem(at: location, to: dest)
            let size = (try? dest.resourceValues(forKeys: [.fileSizeKey]).fileSize).map { Int64($0) } ?? 0
            Task { @MainActor in self.finished(key: key, size: size) }
        } catch {
            Task { @MainActor in self.failed(key: key, reason: "couldn't save the file") }
        }
    }

    nonisolated func urlSession(
        _ session: URLSession,
        downloadTask: URLSessionDownloadTask,
        didWriteData bytesWritten: Int64,
        totalBytesWritten: Int64,
        totalBytesExpectedToWrite: Int64
    ) {
        guard let key = downloadTask.taskDescription else { return }
        Task { @MainActor in self.progressed(key: key, bytes: totalBytesWritten, total: totalBytesExpectedToWrite) }
    }

    nonisolated func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard let key = task.taskDescription, let error else { return }
        if (error as? URLError)?.code == .cancelled { return }
        Task { @MainActor in self.failed(key: key, reason: "the connection dropped") }
    }

    nonisolated func urlSessionDidFinishEvents(forBackgroundURLSession session: URLSession) {
        Task { @MainActor in
            self.backgroundCompletion?()
            self.backgroundCompletion = nil
        }
    }
}

import Foundation

/// A recording saved on this device for offline viewing: what's needed to
/// list and play it with no server (the recording as the server described
/// it, including commercial breaks), plus the local resume position.
public struct OfflineDownload: Codable, Equatable, Identifiable, Sendable {
    /// Folder name: server and recording id.
    public let key: String
    /// The server it came from (its base URL).
    public let server: String
    public var recording: Recording
    public var fileName: String
    public var sizeBytes: Int64
    /// The file is complete.
    public var complete: Bool
    /// Resume position, saved locally while watching.
    public var positionSec: Int
    /// The position has been sent to the server.
    public var positionSynced: Bool
    public var addedAt: Date

    public var id: String { key }

    public init(
        key: String,
        server: String,
        recording: Recording,
        fileName: String = "",
        sizeBytes: Int64 = 0,
        complete: Bool = false,
        positionSec: Int = 0,
        positionSynced: Bool = true,
        addedAt: Date = Date()
    ) {
        self.key = key
        self.server = server
        self.recording = recording
        self.fileName = fileName
        self.sizeBytes = sizeBytes
        self.complete = complete
        self.positionSec = positionSec
        self.positionSynced = positionSynced
        self.addedAt = addedAt
    }
}

/// Downloads on disk: one folder per download under `root`, holding
/// `meta.json` and `video.mp4`. Plain file I/O, so it works with no server.
public struct OfflineDownloadStore: Sendable {
    public static let metaName = "meta.json"
    public static let videoName = "video.mp4"

    public let root: URL

    public init(root: URL) {
        self.root = root
    }

    /// Folder name for a recording on a server: "<host>_<port>-<id>".
    public static func key(server: URL, recordingId: Int64) -> String {
        var host = server.host ?? "server"
        if let port = server.port { host += "_\(port)" }
        let safe = String(host.map { $0.isLetter || $0.isNumber || $0 == "." || $0 == "-" ? $0 : "_" })
        return "\(safe)-\(recordingId)"
    }

    public func folder(_ key: String) -> URL { root.appendingPathComponent(key, isDirectory: true) }

    public func videoURL(_ key: String) -> URL { folder(key).appendingPathComponent(Self.videoName) }

    /// Every download, newest first. Folders with unreadable metadata are skipped.
    public func list() -> [OfflineDownload] {
        let dirs = (try? FileManager.default.contentsOfDirectory(
            at: root,
            includingPropertiesForKeys: [.isDirectoryKey]
        )) ?? []
        return dirs.compactMap { get($0.lastPathComponent) }.sorted { $0.addedAt > $1.addedAt }
    }

    public func get(_ key: String) -> OfflineDownload? {
        let url = folder(key).appendingPathComponent(Self.metaName)
        guard let data = try? Data(contentsOf: url) else { return nil }
        return try? JSONDecoder().decode(OfflineDownload.self, from: data)
    }

    public func save(_ d: OfflineDownload) throws {
        let dir = folder(d.key)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let data = try JSONEncoder().encode(d)
        try data.write(to: dir.appendingPathComponent(Self.metaName), options: .atomic)
    }

    /// Applies `change` to the stored download (nil when it's gone).
    @discardableResult
    public func update(_ key: String, _ change: (inout OfflineDownload) -> Void) -> OfflineDownload? {
        guard var d = get(key) else { return nil }
        change(&d)
        try? save(d)
        return d
    }

    public func delete(_ key: String) {
        try? FileManager.default.removeItem(at: folder(key))
    }

    public func deleteAll() {
        for d in (try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: nil)) ?? [] {
            try? FileManager.default.removeItem(at: d)
        }
    }
}

/// What a background download is doing.
public enum TransferState: Equatable, Sendable {
    case queued
    case running(bytes: Int64, total: Int64)
    case failed(String)
    /// The system no longer has this download (the app was removed from
    /// memory mid-download, or it was cancelled).
    case missing
}

/// Wording and decisions for offline downloads.
public enum DownloadLogic {
    /// Free space kept beyond the file itself.
    public static let spaceMargin: Int64 = 200 * 1_000_000

    public static func hasRoom(free: Int64, size: Int64) -> Bool { free >= size + spaceMargin }

    public static func noRoomMessage(size: Int64, free: Int64) -> String {
        "Not enough space on this device: the download needs \(RecordingLogic.formatSize(size)) "
            + "and \(RecordingLogic.formatSize(max(0, free))) is free."
    }

    /// Only ready recordings the caller may play can be downloaded.
    public static func canDownload(_ r: Recording) -> Bool { r.isPlayable }

    /// Button text while the server prepares the file.
    public static func preparingLabel(_ progress: Double) -> String {
        let pct = Int(min(max(progress, 0), 1) * 100)
        return pct > 0 ? "Preparing \(pct)%" : "Preparing…"
    }

    public static func percent(bytes: Int64, total: Int64) -> String {
        guard total > 0 else { return RecordingLogic.formatSize(bytes) }
        return "\(min(max(bytes * 100 / total, 0), 100))%"
    }

    /// One line under a download in the Downloads list.
    public static func statusLine(_ d: OfflineDownload, _ t: TransferState?) -> String {
        if d.complete {
            let size = RecordingLogic.formatSize(d.sizeBytes)
            return d.positionSec > 10 ? "\(size) · Watched to \(RecordingLogic.formatTimestamp(d.positionSec))" : size
        }
        switch t {
        case nil, .queued?:
            return "Waiting to download"
        case .running(let bytes, let total)?:
            return "Downloading \(percent(bytes: bytes, total: total))"
        case .failed(let reason)?:
            return "Download failed: \(reason)"
        case .missing?:
            return "Download stopped"
        }
    }

    /// Whether the row should offer Try again.
    public static func canRetry(_ d: OfflineDownload, _ t: TransferState?) -> Bool {
        guard !d.complete else { return false }
        switch t {
        case .failed?, .missing?: return true
        default: return false
        }
    }

    /// Why an HTTP status ended a download.
    public static func httpFailure(_ status: Int) -> String {
        switch status {
        case 403, 404: return "the link expired"
        default: return "the server answered \(status)"
        }
    }

    /// Error text for preparing a download: the server's own words when it sent some.
    public static func errorMessage(_ error: Error) -> String {
        if case .server(let status, let message)? = error as? BowtieError,
           [409, 503, 507].contains(status), !message.isEmpty {
            return message
        }
        return RecordingErrorCopy.message(for: error)
    }

    public static let signOutNote = "Signing out also removes downloaded recordings from this device."
}

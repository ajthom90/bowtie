import XCTest
@testable import BowtieKit

final class OfflineDownloadsTests: XCTestCase {
    private var root: URL!

    override func setUpWithError() throws {
        root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: root)
    }

    func testKeyIsSafeAndPerServer() {
        XCTAssertEqual(OfflineDownloadStore.key(server: URL(string: "http://192.168.1.5:8400/")!, recordingId: 7), "192.168.1.5_8400-7")
        XCTAssertEqual(OfflineDownloadStore.key(server: URL(string: "https://tv.example.com")!, recordingId: 7), "tv.example.com-7")
    }

    func testSaveListUpdateDelete() throws {
        let store = OfflineDownloadStore(root: root)
        XCTAssertTrue(store.list().isEmpty)
        let rec = RecordingFixtures.recording(id: 1)
        try store.save(OfflineDownload(key: "s-1", server: "http://s", recording: rec, addedAt: Date(timeIntervalSince1970: 1)))
        try store.save(OfflineDownload(key: "s-2", server: "http://s", recording: RecordingFixtures.recording(id: 2), addedAt: Date(timeIntervalSince1970: 2)))
        XCTAssertEqual(store.list().map(\.key), ["s-2", "s-1"])
        XCTAssertEqual(store.get("s-1")?.recording, rec)

        store.update("s-1") {
            $0.positionSec = 90
            $0.positionSynced = false
        }
        XCTAssertEqual(store.get("s-1")?.positionSec, 90)
        XCTAssertEqual(store.get("s-1")?.positionSynced, false)
        XCTAssertNil(store.update("gone") { _ in })

        try Data("mp4".utf8).write(to: store.videoURL("s-2"))
        store.delete("s-2")
        XCTAssertFalse(FileManager.default.fileExists(atPath: store.folder("s-2").path))
        XCTAssertEqual(store.list().map(\.key), ["s-1"])

        store.deleteAll()
        XCTAssertTrue(store.list().isEmpty)
    }

    func testUnreadableMetadataIsSkipped() throws {
        let store = OfflineDownloadStore(root: root)
        let junk = root.appendingPathComponent("junk")
        try FileManager.default.createDirectory(at: junk, withIntermediateDirectories: true)
        try Data("{not json".utf8).write(to: junk.appendingPathComponent(OfflineDownloadStore.metaName))
        try store.save(OfflineDownload(key: "s-1", server: "http://s", recording: RecordingFixtures.recording(id: 1)))
        XCTAssertEqual(store.list().map(\.key), ["s-1"])
    }

    func testLogic() {
        let d = OfflineDownload(key: "k", server: "s", recording: RecordingFixtures.recording(), sizeBytes: 2_000_000_000)
        XCTAssertTrue(DownloadLogic.hasRoom(free: 3_000_000_000, size: 2_000_000_000))
        XCTAssertFalse(DownloadLogic.hasRoom(free: 2_000_000_001, size: 2_000_000_000))
        XCTAssertEqual(DownloadLogic.preparingLabel(0), "Preparing…")
        XCTAssertEqual(DownloadLogic.preparingLabel(0.427), "Preparing 42%")
        XCTAssertEqual(DownloadLogic.statusLine(d, .running(bytes: 50, total: 100)), "Downloading 50%")
        XCTAssertEqual(DownloadLogic.statusLine(d, .failed("the link expired")), "Download failed: the link expired")
        var done = d
        done.complete = true
        done.positionSec = 125
        XCTAssertEqual(DownloadLogic.statusLine(done, nil), "2.0 GB · Watched to 2:05")
        XCTAssertTrue(DownloadLogic.canRetry(d, .missing))
        XCTAssertFalse(DownloadLogic.canRetry(d, .running(bytes: 1, total: 2)))
        XCTAssertFalse(DownloadLogic.canRetry(done, .missing))
        XCTAssertTrue(DownloadLogic.canDownload(RecordingFixtures.recording()))
        XCTAssertFalse(DownloadLogic.canDownload(RecordingFixtures.recording(state: "converting")))
        XCTAssertFalse(DownloadLogic.canDownload(RecordingFixtures.recording(locked: true)))
        let full = "the server doesn't have enough free space to prepare this download"
        XCTAssertEqual(DownloadLogic.errorMessage(BowtieError.server(status: 507, message: full)), full)
    }

    func testPrepareDownloadDecodes() async throws {
        StubURLProtocol.reset()
        defer { StubURLProtocol.reset() }
        StubURLProtocol.handler = { _ in
            (200, Data("""
            {"state":"ready","quality":"original","url":"/api/v1/recordings/7/download/original.mp4?token=t",
             "sizeBytes":1834221568,"fileName":"Jeopardy!.mp4","durationSec":1800,"positionSec":312}
            """.utf8), [:])
        }
        let client = BowtieClient(server: TestFixtures.baseURL, store: InMemorySessionStore(), urlSession: TestFixtures.makeStubSession())
        await client.setAccessTokenForTesting("access-1")
        let d = try await client.prepareRecordingDownload(id: 7)
        XCTAssertEqual(d.state, RecordingDownload.ready)
        XCTAssertEqual(d.sizeBytes, 1_834_221_568)
        XCTAssertEqual(d.positionSec, 312)
        let req = try XCTUnwrap(StubURLProtocol.recorded.first)
        XCTAssertEqual(req.httpMethod, "POST")
        XCTAssertEqual(req.url?.path, "/api/v1/recordings/7/download")
    }
}

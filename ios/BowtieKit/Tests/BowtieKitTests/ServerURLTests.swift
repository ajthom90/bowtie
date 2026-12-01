import XCTest
@testable import BowtieKit

final class ServerURLTests: XCTestCase {
    func testNormalizeAddsHTTPSchemeToHostPort() {
        let url = ServerURL.normalize("192.168.1.50:8400")
        XCTAssertEqual(url?.absoluteString, "http://192.168.1.50:8400")
    }

    func testNormalizeStripsTrailingSlash() {
        let url = ServerURL.normalize("https://tv.example.com/")
        XCTAssertEqual(url?.absoluteString, "https://tv.example.com")
    }

    func testNormalizeRejectsEmpty() {
        XCTAssertNil(ServerURL.normalize(""))
        XCTAssertNil(ServerURL.normalize("   "))
    }

    func testNormalizeRejectsGarbage() {
        XCTAssertNil(ServerURL.normalize("not a url"))
        XCTAssertNil(ServerURL.normalize("://"))
        XCTAssertNil(ServerURL.normalize("http://"))
    }

    func testNormalizePreservesHTTPSAndPort() {
        let url = ServerURL.normalize("https://tv.example.com:8443/")
        XCTAssertEqual(url?.absoluteString, "https://tv.example.com:8443")
    }

    func testResolvePreservesQuery() {
        let base = URL(string: "http://192.168.1.50:8400")!
        let resolved = ServerURL.resolve(
            path: "/api/v1/stream/x/index.m3u8?token=abc",
            against: base
        )
        XCTAssertEqual(resolved.scheme, "http")
        XCTAssertEqual(resolved.host, "192.168.1.50")
        XCTAssertEqual(resolved.port, 8400)
        XCTAssertEqual(resolved.path, "/api/v1/stream/x/index.m3u8")
        XCTAssertEqual(resolved.query, "token=abc")
        XCTAssertEqual(
            resolved.absoluteString,
            "http://192.168.1.50:8400/api/v1/stream/x/index.m3u8?token=abc"
        )
    }

    func testCandidatesTryHTTPSThenHTTPOnlyWithoutAScheme() {
        XCTAssertEqual(ServerURL.candidates(" host:8400/ ").map(\.absoluteString), ["https://host:8400", "http://host:8400"])
        XCTAssertEqual(ServerURL.candidates("http://host:8400").map(\.absoluteString), ["http://host:8400"])
        XCTAssertEqual(ServerURL.candidates("https://host").map(\.absoluteString), ["https://host"])
        XCTAssertEqual(ServerURL.candidates("  "), [])
        XCTAssertEqual(ServerURL.candidates("ftp://host"), [])
    }

    func testResolvePrefersHTTPS() async {
        let cases: [(Set<String>, String?)] = [
            (["https", "http"], "https://host:8400"),
            (["https"], "https://host:8400"),
            (["http"], "http://host:8400"),
            ([], nil),
        ]
        for (answers, expected) in cases {
            let url = await ServerURL.resolve("host:8400") { answers.contains($0.scheme ?? "") }
            XCTAssertEqual(url?.absoluteString, expected)
        }
    }

    func testResolveWaitsForASlowHTTPSAnswer() async {
        let url = await ServerURL.resolve("host") { url in
            if url.scheme == "https" { try? await Task.sleep(nanoseconds: 100_000_000) }
            return true
        }
        XCTAssertEqual(url?.absoluteString, "https://host")
    }
}

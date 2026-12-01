import XCTest

/// App Store screenshots: signs in, then captures the channel list,
/// Recordings, Downloads (after downloading a short recording) and a guide search.
/// Skipped unless a server is supplied, like PlaybackUITests:
///
///     TEST_RUNNER_BOWTIE_UITEST_URL=https://tv.example.com \
///     TEST_RUNNER_BOWTIE_UITEST_USER=… TEST_RUNNER_BOWTIE_UITEST_PASS=… \
///     TEST_RUNNER_BOWTIE_UITEST_SEARCH=news \
///     xcodebuild test -scheme Bowtie -only-testing:BowtieUITests/StoreScreenshotUITests …
///
/// Export with `xcrun xcresulttool export attachments`. Set the status bar
/// first (`xcrun simctl status_bar <device> override --time 9:41 …`).
final class StoreScreenshotUITests: XCTestCase {
    private var app: XCUIApplication!

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard ProcessInfo.processInfo.environment["BOWTIE_UITEST_URL"] != nil else {
            throw XCTSkip("BOWTIE_UITEST_URL not set; no server to capture")
        }
        app = XCUIApplication()
        app.launch()
    }

    func testCaptureStoreScreenshots() throws {
        let env = ProcessInfo.processInfo.environment
        let channels = app.navigationBars["Channels"]
        signIn(env, channels: channels)
        XCTAssertTrue(channels.waitForExistence(timeout: 20), "channel list did not appear")
        // The system's "Save Password?" prompt after a fresh sign-in.
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for notNow in [
            app.buttons["Not Now"], springboard.buttons["Not Now"],
            app.descendants(matching: .any)["Not Now"].firstMatch,
        ] where notNow.waitForExistence(timeout: 3) {
            notNow.tap()
        }
        // Let logos and now/next load.
        RunLoop.current.run(until: Date().addingTimeInterval(6))
        attach("01-channels")

        let recordingsBar = app.navigationBars["Recordings"]
        // A late system prompt can swallow the first tap.
        for _ in 0..<3 where !recordingsBar.exists {
            app.buttons["Recordings"].tap()
            _ = recordingsBar.waitForExistence(timeout: 8)
        }
        XCTAssertTrue(recordingsBar.exists, "no Recordings screen:\n\(app.debugDescription)")
        RunLoop.current.run(until: Date().addingTimeInterval(5))
        attach("03-recordings")

        downloadARecording()
        barButton(recordingsBar, "Downloads").tap()
        let downloadsBar = app.navigationBars["Downloads"]
        XCTAssertTrue(downloadsBar.waitForExistence(timeout: 10), "no Downloads screen")
        // The server converts the recording to MP4 first, then it downloads.
        // A finished one shows just its size ("2.1 GB"); a big one from a
        // remote server may still be in progress, which makes a fine shot too.
        let status = app.staticTexts.matching(
            NSPredicate(format: "label MATCHES %@", "^([0-9.,]+ (KB|MB|GB)|Downloading [0-9]+%)$")
        ).firstMatch
        XCTAssertTrue(status.waitForExistence(timeout: 300), "the download did not start:\n\(app.debugDescription)")
        let finished = app.staticTexts.matching(
            NSPredicate(format: "label MATCHES %@", "^[0-9.,]+ (KB|MB|GB)$")
        ).firstMatch
        _ = finished.waitForExistence(timeout: 60)
        attach("04-downloads")

        // Back to the channel list for the guide search.
        goBack(from: downloadsBar)
        goBack(from: recordingsBar)
        if !channels.waitForExistence(timeout: 10) {
            // Relaunching lands on the channel list.
            app.terminate()
            app.launch()
        }
        XCTAssertTrue(channels.waitForExistence(timeout: 20), "channel list did not come back:\n\(app.debugDescription)")

        // Guide search. No playing video: App Review can object to recognizable
        // broadcast shows in screenshots.
        let search = app.searchFields.firstMatch
        XCTAssertTrue(search.waitForExistence(timeout: 5), "no guide search field")
        search.tap()
        // On a fresh simulator the first tap can land before the field takes focus.
        for _ in 0..<3 where !app.keyboards.firstMatch.waitForExistence(timeout: 3) {
            search.tap()
        }
        // Return submits the search and puts the keyboard away. Typing can
        // drop keys on a busy simulator, so check and type again.
        let query = env["BOWTIE_UITEST_SEARCH"] ?? "news"
        for _ in 0..<3 {
            search.typeText(query)
            if (search.value as? String) == query { break }
            let clear = search.buttons.firstMatch
            if clear.exists { clear.tap() }
            RunLoop.current.run(until: Date().addingTimeInterval(1))
        }
        XCTAssertEqual(search.value as? String, query, "could not type the search")
        search.typeText("\n")
        RunLoop.current.run(until: Date().addingTimeInterval(5))
        attach("02-search")
    }

    /// A navigation bar button by label or identifier. On iOS 27 some bar
    /// buttons report as Other rather than Button, so fall back to any type.
    private func barButton(_ bar: XCUIElement, _ name: String) -> XCUIElement {
        // On iPhone Duo's outer screen the bar's buttons sit in a side rail,
        // outside the navigation bar element.
        for candidate in [bar.buttons[name], bar.descendants(matching: .any)[name].firstMatch,
                          app.buttons[name], app.descendants(matching: .any)[name].firstMatch]
        where candidate.exists {
            return candidate
        }
        return bar.buttons[name]
    }

    /// Taps the navigation bar's back button and waits for the bar to go.
    private func goBack(from bar: XCUIElement) {
        guard bar.exists else { return }
        let back = barButton(bar, "BackButton")
        (back.exists ? back : bar.buttons.firstMatch).tap()
        let gone = NSPredicate(format: "exists == false")
        _ = XCTWaiter.wait(for: [expectation(for: gone, evaluatedWith: bar)], timeout: 5)
    }

    /// Starts downloading a short finished recording.
    private func downloadARecording() {
        let recorded = app.buttons["Recorded"]
        if recorded.exists { recorded.tap() }
        // A finished recording's row reads like "Title, Recorded, …, 23 min, …".
        // Under an hour converts and downloads quickly; skip Continue Watching
        // cards ("16 min left").
        let finished = NSPredicate(format: "label CONTAINS ', Recorded,' AND NOT (label CONTAINS ' left')")
        let short = NSCompoundPredicate(andPredicateWithSubpredicates: [
            finished, NSPredicate(format: "label CONTAINS ' min' AND NOT (label CONTAINS ' hr')"),
        ])
        let shortRow = app.buttons.matching(short).firstMatch
        let anyRow = app.buttons.matching(finished).firstMatch
        XCTAssertTrue(anyRow.waitForExistence(timeout: 10), "no finished recording to download:\n\(app.debugDescription)")
        let row = shortRow.exists ? shortRow : anyRow
        // The leading swipe offers Download (a full swipe starts it); the
        // context menu is the fallback.
        row.swipeRight()
        let download = app.buttons["Download"]
        if download.waitForExistence(timeout: 3) {
            download.tap()
        } else if !app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'Downloading'")).firstMatch.exists {
            row.press(forDuration: 1.5)
            XCTAssertTrue(download.waitForExistence(timeout: 5), "no Download action:\n\(app.debugDescription)")
            download.tap()
        }
        // Let the "Downloading …" toast go.
        RunLoop.current.run(until: Date().addingTimeInterval(5))
    }

    private func signIn(_ env: [String: String], channels: XCUIElement) {
        let urlField = app.textFields.firstMatch
        let username = app.textFields["Username"]
        let first = waitForAny([channels, username, urlField], timeout: 15)
        if first == urlField && !username.exists && !channels.exists {
            urlField.tap()
            urlField.typeText(env["BOWTIE_UITEST_URL"]!)
            app.buttons["Validate"].tap()
            XCTAssertTrue(username.waitForExistence(timeout: 15), "login screen did not appear")
        }
        if username.exists {
            username.tap()
            username.typeText(env["BOWTIE_UITEST_USER"] ?? "admin")
            let password = app.secureTextFields["Password"]
            password.tap()
            password.typeText(env["BOWTIE_UITEST_PASS"] ?? "")
            app.buttons["Sign in"].tap()
        }
    }

    private func waitForAny(_ elements: [XCUIElement], timeout: TimeInterval) -> XCUIElement? {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if let hit = elements.first(where: \.exists) {
                return hit
            }
            RunLoop.current.run(until: Date().addingTimeInterval(0.25))
        }
        return nil
    }

    private func attach(_ name: String) {
        let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }
}

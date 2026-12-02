# Changelog

All notable changes to Bowtie are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project aims to follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- **Mac app as a direct download.** Each GitHub Release now has
  `bowtie-macos-X.Y.Z.dmg`: the Mac app signed with Developer ID and
  notarized by Apple, for people who'd rather not use the Mac App Store. It
  matches the App Store version except SharePlay (Watch Together), which needs
  the App Store build.

## [0.28.0] — 2026-12-01

### Added

- **iPhone Duo support in the iOS app.** With the phone partially open,
  the live and recording players put the video on one side of the fold and
  Bowtie's controls on the other. On the outer display the player controls
  stay clear of the front camera. Toolbar buttons now carry icons, so they
  still show when iPhone Duo runs bars down the side of the screen. Needs a
  build with Xcode 27.1 or later; other iPhones and iPads are unchanged.
  Continue watching cards no longer run under iPhone Duo's side bar.

### Fixed

- **Player buttons work again on iOS 27.** Done, the sleep timer, quality
  and info in the live and recording players ignored taps (the player's
  tap watcher took them), so the player couldn't be closed. The Quality
  menu also no longer closes by itself after 3 seconds.

### Changed

- **Server addresses without `http://` or `https://` try https first.** When
  you type an address like `bowtie.example.com` or `192.168.1.50:8400` in the
  iPhone, iPad, Apple TV, Mac, Android, Android TV, Windows, Xbox or Roku app,
  or on the phone page for setting up a TV, the app checks the server over
  both https and http and uses https when it answers, falling back to http
  otherwise. An address typed with a scheme is used exactly as typed.

## [0.27.0] — 2026-11-30

### Added

- **Preview pictures when seeking in Roku recordings.** The server makes a
  small picture every 10 seconds of each recording (a Roku BIF file, with
  FFmpeg, after conversion, or on the first play of an older recording),
  and the Roku shows them above the progress bar while you rewind or fast
  forward. `POST /api/v1/recordings/{id}/play` adds `bifUrl` once they
  exist. Needed for Roku Streaming Store certification.

- **Signed-in devices in the web app.** Account now lists every phone,
  computer and TV signed in to your account (name, browser or app, address,
  last activity), with Sign out for each, "Sign out other devices" and
  "Sign out everywhere". A device you sign out loses access at once, not
  after 15 minutes. New API: `GET /api/v1/me/sessions`,
  `DELETE /api/v1/me/sessions/{id}`, `POST /api/v1/me/sessions/sign-out-others`;
  login accepts an optional `deviceName`.
- **Change password in the web app** (Account → Change password), with an
  8-character minimum and a confirmation field. This browser stays signed in.
- **Live captions are back.** The broadcast's closed captions (CC1) now stay
  in the video and every player shows them from there: the CC button on the
  web, the subtitles menu on iPhone, iPad, Apple TV and Mac, the captions
  button on Android and Windows, and the Roku's own caption setting. There's
  no separate caption stream any more, so a gap between captions can't hold
  up the picture, the problem that turned them off in 0.24.0. They need a
  software, NVENC, Quick Sync (H.264) or VAAPI (FFmpeg 6 or newer) encoder;
  VideoToolbox servers don't show captions yet. On Quick Sync, a channel with
  captions decodes MPEG-2 in software, and with FFmpeg older than 6.1 (as in
  the Docker image) also deinterlaces and scales in software, so it uses more
  CPU than before. With `BOWTIE_MULTITRACK=off`
  the server no longer announces them to players.
- **Download recordings to watch offline (web, and the server side for the
  apps).** Recordings has a **Download** button on every recording you can
  play: the server prepares one MP4 (the recording's own video and stereo
  audio, copied without re-encoding, so it takes seconds) and your browser
  saves it. Downloads resume if they're interrupted. The phone and tablet
  apps will use the same `POST /api/v1/recordings/{id}/download` endpoint.
  Prepared copies are deleted after 3 days unused, and first when disk is
  low. Design: `docs/superpowers/specs/2026-11-30-offline-downloads-design.md`.
- **Android phones and tablets: download recordings and watch them
  offline.** Recorded recordings have a **Download** button; the download
  runs in the background with a notification (Wi-Fi only unless you turn on
  **Download over mobile data** in Settings) and resumes after a dropped
  connection. **Downloads** in Recordings lists them with progress; they play
  from the file with skip-ad markers, and your position is sent to the server
  when it's reachable again. Downloads also open from the Connect and Sign in
  screens and from "Can't reach your server", so they play away from home. Signing out or
  changing server removes them.
- **iPhone and iPad: download recordings and watch them offline.** Swipe a
  recording (or long-press it) and choose **Download**; the download runs in
  the background, even with Bowtie closed, and waits for Wi-Fi unless you turn
  on **Download over mobile data** in Settings. **Downloads** in Recordings
  lists them with progress; they play from the file with Skip ad, and your
  position goes to the server when it's reachable again. Downloads also open
  from the Connect and Sign in screens. Signing out removes them, and they
  aren't included in iCloud backups.
- **"Still watching?" in every app.** Live TV paused for 15 minutes, or
  playing for 4 hours with no button press, tap or mouse movement, asks
  "Still watching?". With no answer in 60 seconds, playback stops and the
  tuner is freed; **Resume** starts it again. Web Multiview asks once for all
  its tiles. Same rules on web, Roku, Android phone and TV, iPhone, iPad,
  Apple TV, Mac, Windows and Xbox.

### Changed

- **Roku: ready for Streaming Store certification checks.** The app now
  tells the Roku when it has finished starting (the launch beacons Roku times
  against its 15-second limit), with Connect and Sign in counted as sign-in
  dialogs. The manifest moves to RSG 1.3, adds the full-HD focus icon and the
  current HD icon size, and asks for low-memory warnings. The subtitle now
  reads "Live TV from your own antenna".
- **Roku: deep links.** Launching the app, or sending it a link while it
  runs, with `mediaType=live` and a channel id starts that channel; an
  episode, movie or special with a recording id plays that recording from
  where you left off; a series or season opens Recordings. Links wait for
  sign-in. A channel that isn't there or is busy, or a recording that isn't
  ready or is blocked by parental controls, leaves the app on Home. Needed
  for Roku Streaming Store certification.
- **Roku: store builds leave out developer tools.** The self-test scene and
  the Info-key debug overlay are only in development builds
  (`npm run package:dev`, used by `npm run deploy`).

### Security

- **Safer TV quick sign-in approval.** The approve screen now shows the
  address the TV asked from and how long ago, warns never to approve a code
  someone sent you, and warns again when the TV is on a different network
  than the approving browser. An approved TV appears in the device list
  under its own name, so a wrongly approved one can be signed out.
- **Server: sign-in can no longer be used to overload the server.** After
  20 failed sign-ins from one address, or 10 for one username, within 15
  minutes, sign-in answers "too many attempts" until the window passes.
  Only a few password checks run at once, unknown usernames take as long
  to reject as wrong passwords, JSON request bodies are capped at 1 MiB,
  and connections that send headers slowly or sit idle are closed.
- **Server: new passwords must be at least 8 characters.** Existing
  shorter passwords still sign in.
- **Changing a password signs out the account's other devices.** Changing
  your own password, or an admin resetting it, now ends every session of
  that account, including access tokens already handed out. The device you
  changed it on stays signed in (the server returns it a new token pair;
  the iOS and Android apps use it). Older app builds on that device are
  asked to sign in again.
- **Role changes and account deletion take effect at once.** Demoting or
  deleting a user ends their sessions, and admin pages check the user's
  current role in the database instead of the role written in their token,
  so a removed admin no longer keeps admin access for up to 15 minutes.
- **Only you (or an admin) can stop your stream.** Any signed-in account
  could stop, or keep alive, another person's stream by its viewer ID, and
  the "all tuners in use" reply handed those IDs to every account. Stopping
  or heartbeating a stream with a sign-in now requires that it's yours or
  that you're an admin (others get 403), and non-admins no longer see other
  viewers' IDs in that reply.

### Fixed

- **Live TV: no more frozen picture after a bad timestamp or a short
  dropout.** A single corrupt timestamp in a weak broadcast used to freeze
  the picture for as long as the timestamp was off (up to several seconds)
  and push live further behind; ad-break timestamp jumps and short signal
  dropouts did the same on a smaller scale. Bowtie now closes these jumps on
  every video and audio track alike, so the picture keeps moving, the audio
  stays in sync, and a dropout is skipped instead of replayed as a still
  frame.
- **"All tuners in use" while no one is watching.** After you left or
  changed a channel, its tuner stayed held for about a minute, so flipping
  through channels or a recording starting just then could fail with "all
  tuners in use". Now, when every tuner is busy, Bowtie first frees the ones
  nobody is watching and tries again. Channels someone is still watching or
  recording are never taken.
- **Android: live TV stops when you leave the app.** Pressing Home on Fire TV
  or Android TV, locking the phone, or switching apps without Picture in
  Picture left the channel playing in the background and kept a tuner busy
  until Android closed the app. Live TV now stops and frees the tuner, and
  the same channel starts again when you come back. Picture in Picture on
  phones keeps playing as before.
- **Android: Bowtie pauses for calls and other apps' audio.** Live TV and
  recordings now take audio focus, so they no longer play over a phone call
  or another app's music.
- Series rules for news, talk and other shows without episode data now record every airing instead of only the first.
- **Live TV recovers by itself.** When a stream stops (network drop, the
  server restarting, a phone or tab waking from sleep, the server ending the
  stream), the player now reconnects with a fresh session, up to twice,
  before showing an error. A minute of good playback earns two more, so a
  stream that hiccups now and then keeps recovering while a channel that
  never plays still ends on the error. The web player also retries in place
  first (reload for network errors, decoder reset for media errors), and a
  web page coming back from sleep checks its stream straight away.
- **Error screens no longer hold a tuner.** When playback gives up, the app
  now ends its server session instead of keeping it alive with heartbeats
  until someone pressed Try again or Back. Xbox also lets the TV sleep
  while an error is shown.

## [0.26.1] — 2026-10-14

### Added

- **Roku: rewind live TV and get back to live.** Rewind, Left and Instant
  Replay go back 10 seconds; Fast Forward goes 10 seconds ahead and stops
  at live. Options starts with **Go to live** while you're behind, and the
  top bar shows "● Live", or "Live −1:30" when you're 1 minute 30 seconds
  behind. Before, Rewind jumped to the start of the server's buffer with no
  way back but changing channel.

### Fixed

- **Roku: live TV starts at live.** Tuning to a channel someone was already
  watching (or that was still running from a moment ago) started at the
  oldest part of the server's buffer, up to its whole length (15 minutes by
  default) behind live. It now jumps to live as soon as the picture starts.
- **Roku: Up reaches the filters, Recent and the Recordings and Settings
  buttons.** Up on the first channel wrapped round to the last one, so the
  header buttons couldn't be reached from the channel list (the Recordings
  list had the same wrap). The Recordings button's name is no longer cut
  off.

## [0.26.0] — 2026-10-13

### Added

- **Xbox: favorites in place, slow starts and reception notes.** Favorites
  appear at the top and again in server order under All channels, with
  section headers only when there are favorites. The headers sit above
  their rows (the D-pad skips them), and rows scrolling up no longer slide
  under the page title. The first channel shows its focus box as soon as
  the list appears. Pressing Y on either copy updates both and keeps focus
  on that copy, or its All channels copy when the favorite shortcut
  disappears. Returning from the player remembers the copy you opened,
  and goes back to it once it reappears if the list left it out while it
  was still starting. After five seconds of starting, the player explains
  that the stream is still buffering and may take a little while. It
  keeps "Weak signal (46%) — the picture may break up." in the corner while
  the antenna reception is poor (Narrator reads it when it appears), and
  the channel name that any button or key brings up now shows the latest
  reading ("Signal quality 46% · strength 96% · error-free 0%"). When every
  tuner is busy, the channel list shows only the channels you can join,
  under a note, and checks again every 30 seconds and when you come back
  to the app, keeping the controller's focus on the same channel (or its
  neighbor). On a PC without a controller, arrow keys move, Enter watches,
  F adds or removes a favorite, and Escape or Backspace leaves the player.
  A stream that fails to open is tried again twice before giving up.
  Player errors are plain words ("The stream stopped. Try again."); the
  detail goes to the app's log. Narrator reads each channel row ("9.1 FOX
  9, favorite, now …, next …") and section header by name. On a PC the app
  opens in a window, and only the player goes full screen. With the
  Microsoft Store identity set, the Xbox workflow also builds a Store
  upload targeting Xbox for the same Store product as the Windows app.

### Changed

- **Ready for the App Store and Microsoft Store.** The Apple apps carry a
  privacy manifest (no tracking, no data collected) and explain why they
  ask for local network access. The Windows app now targets desktop PCs
  only. Store listing text and screenshots are in `docs/store/`.

### Fixed

- **Apple TV: the Channels buttons show their full names.** On tvOS 27 the
  Search, Recordings and Settings buttons were cut off ("S…ch"); they now
  sit in a header row beside the Channels title.
- **No empty band around Continue watching.** On iPhone, iPad and Mac the
  shelf above the Recordings list no longer leaves tall blank space around
  its cards.

## [0.25.1] — 2026-10-13

### Added

- **Windows app.** A native app for Windows 10 and 11 on Intel/AMD (x64)
  and ARM PCs (Surface Pro X and Copilot+ PCs). Sign in to your server once
  (it's remembered in the Windows Credential Locker), then watch live TV
  with favorites (shown at the top and in their normal place) and a Recent
  row, pause and rewind live TV (← and → skip 30 seconds), jump back with
  **Go Live**, pick quality, audio and captions, change channels with Page
  Up/Page Down, and go full screen with F11 or a double-click. **Recordings**
  play with resume and can be kept, stopped or deleted, with **Skip ad**
  over detected commercial breaks (and **Skip ads automatically** in the
  account menu). A **sleep timer**, the **All · Sports · Movies · News · Kids
  · New** guide filters and **Continue watching** work like the other apps,
  and so do weak-signal notes, busy-tuner channel lists and plain-words
  errors. Slow starts show a note after five seconds and wait up to 60
  seconds for the server. **Recordings → Shows → Edit** changes an existing
  series recording's episodes, channel and keep limit on supported servers.
  Each release attaches `bowtie-windows.msixbundle` (and the `.cer` to trust
  before installing) plus zips that run without installing; see
  `windows/README.md`.

### Fixed

- **Windows and Xbox no longer fail the first start of a channel.** Live TV
  waits briefly for every quality and audio track to be ready. Tracks that
  take longer are left out until they appear, so playback can still start.
  The Windows app also retries a stream that fails to open, so it starts
  on older servers too.

## [0.25.0] — 2026-10-13

### Added

- **Edit a series recording without starting over.** In Recordings → Shows,
  Edit changes new or all episodes, the channel, and how many to keep, on
  web, Apple, Android, Android TV and Roku. Upcoming recordings update right
  away; recordings in progress or finished stay as they are. A lower keep
  count applies as new episodes finish, so saving never deletes anything.

### Changed

- **Favorites stay in the full channel list.** All clients show favorites at
  the top and again in their normal place in All channels. Starring either
  copy updates both; player channel up/down still visits each channel once.
- **App versions match the release.** TestFlight builds of the Apple apps
  and the Roku channel now carry the release version (0.25.0) instead of a
  fixed placeholder.

### Fixed

- **One slow channel no longer holds up the others.** When the disk was
  slow, Bowtie could stall every live stream while it read one stream's
  files. It now reads them without blocking the others.
- **Timestamps in the stream timeline are rounded to the nearest
  millisecond** instead of cut off.

## [0.24.0] — 2026-10-12

### Fixed

- **Live TV no longer freezes during ads or shows without captions.** While
  a channel sent no captions, the transcoder could stop reading the video,
  so the picture froze until captions came back, and after a minute Bowtie
  restarted the stream. The same thing made some channels slow to start.
  Live captions are off for now to fix this (see Changed).
- **Live sound stays in step after a reception glitch.** Missing audio is
  filled with silence, so it no longer drifts away from the picture. The
  Dolby Digital (AC-3) track is now re-encoded (384 kb/s) for live TV
  instead of copied, so its dropouts are filled too.
- **A slow transcoder is no longer restarted.** When FFmpeg stops reading
  for 30 seconds, Bowtie first drops its backlog and lets it catch up; it
  restarts FFmpeg only if it still reads nothing 30 seconds later.
- **Restarts pick up faster and cleaner.** A restarted transcoder starts at
  the last full video frame instead of mid-picture.
- **Players keep their place across a restart.** Every playlist carries
  Bowtie's own clock (program date-time) and marks a restart at the same
  moment in every quality and audio track, so players and SharePlay stay
  in step. A restarted transcoder's output is held back until every quality
  and audio track has started, so no player sees half a restart; if a track
  doesn't start within 15 seconds, Bowtie restarts the transcoder again.
- **Old caption files are cleaned up** after a transcoder restart.

### Changed

- **Live captions are temporarily off.** They come back in a later release,
  run in their own process so they can't hold up the video.

### Added

- `GET /api/v1/sessions/{viewerId}/timeline` maps the current live window
  to wall-clock time, for players that can't read program date-time. It
  needs the signed-in owner's Bearer token; anyone else gets 404.

### Notes for Intel Quick Sync (QSV) servers

After updating, please watch the server log around ad breaks for:
- `transcoder stuck` (should no longer appear on a healthy encoder);
- `transcoder read nothing … dropped its … backlog` followed by
  `transcoder reading again` (a slow moment that recovered — expected);
- `stream: timeline … gap before` outside real reception problems;
- `restarting it` or `discarded before it was complete` (a restart
  that didn't produce every track in time), and `ending the session`
  (three failed runs in a row: viewers reconnect to a fresh session).

## [0.23.0] — 2026-10-11

### Added

- **TV setup from your phone.** Apple TV, Android TV / Fire TV and Roku
  show a QR code on the Connect screen. Scan it, type your server address
  on the phone, and sign in on your server's own page — no typing on the
  TV. The phone and TV need to be on the same Wi-Fi; typing the address on
  the TV still works. Apple TV may ask for Local Network access the first
  time Connect shows.
- **A slow channel start says so.** On Roku, iPhone, iPad, Apple TV, Mac,
  Android phone and TV, and the web player and multiview tiles, when a
  channel is still starting after 5 seconds, "Starting…" changes to "Still
  starting — the stream is buffering. This can take a little while." Each
  new channel, quality change or Try again starts the count over, and
  "Reconnecting…" stays as it is. On Roku and in the web player the
  spinner and note stay up until the first frame plays; in the Apple and
  Android apps and in multiview tiles they end when the server has the
  stream ready and the picture starts loading. On Roku, a reconnect's
  "Reconnecting… (n/3)" now also stays up until the picture is back.

### Changed

- **Android TV / Fire TV sign-in opens on "Sign in with your phone"**, as on
  Apple TV and Roku, and asks for a code by itself; "Use a password
  instead" switches to the username and password form.

### Fixed

- **A slow start no longer reads as "Can't reach your Bowtie server".**
  Roku and Android gave up on starting a channel after 10 seconds, while
  the server can take up to about 50 (tuning, then the first segment).
  They now wait up to 60 seconds, like the Apple apps; a server that
  doesn't answer at all still shows "Can't reach".
- **Roku: changing channel or going back during a slow start no longer
  waits for it.** The old start is hung up at once, so the server drops it
  instead of opening a viewer that held a tuner and counted against the
  account's stream limit ("already watching") while the next channel
  started.
- **Roku: a server that refuses the connection or can't be found** now
  shows "Can't reach your Bowtie server. Check your connection and try
  again." instead of "Playback failed".

## [0.22.1] — 2026-10-06

### Fixed

- **Search hides Watch on busy channels.** Guide search results now say
  whether their channel can start, so the iPhone, iPad, Apple TV, Mac and
  Android apps only offer Watch on a program that's on now when a tuner
  can play it. Record and Record series stay available.

## [0.22.0] — 2026-10-06

### Added

- **Apple apps (iPhone, iPad, Apple TV, Mac): weak signal, busy tuners and
  plain-words errors.** Live TV shows "Weak signal (46%) — the picture may
  break up." when the antenna reading is poor, and the stats panel shows
  "Signal quality 46% · strength 96% · error-free 0%". When every tuner is
  busy, the channel lists show only channels you can join, under "All
  tuners are in use — showing channels you can join." (or "All tuners are
  in use. Try again in a few minutes." when none can start), and check
  again every 30 seconds and when the app comes back. Errors read in plain
  words ("Can't reach your Bowtie server. Check your connection and try
  again.") instead of network or decoder text; the detail goes to the log.
- **Android phone and TV apps: weak signal, busy tuners and plain-words
  errors.** While a channel's reception is poor, the player shows a small
  "Weak signal (46%) — the picture may break up." note by the channel name,
  and the stats overlay shows "Signal quality 46% · strength 96% ·
  error-free 0%". When every tuner is busy, the channel list (with
  Favorites and Recent) shows only the channels you can join, with a note
  that says so, and checks again every 30 seconds so channels come back
  as soon as a tuner frees up. Error messages are now plain words ("Can't
  reach your Bowtie server. Check your connection and try again.") instead
  of exception text, HTTP codes or player error codes; a failed sign-in
  because the server can't be reached no longer says "Wrong username or
  password."

## [0.21.0] — 2026-10-06

### Added

- **Server: antenna reception for the players.** While someone watches live
  TV, the player's heartbeat can ask for the tuner's reception (signal
  quality, strength and error-free percentage, read from the HDHomeRun and
  cached for 10 seconds). The server calls it weak only after two bad
  readings in a row, so a single blip never shows a warning. Older apps are
  unaffected.
- **Roku: weak signal, busy tuners and plain-words errors.** The Roku
  player's top bar shows the antenna reading ("Signal quality 46% · strength
  96% · error-free 0%"), and when the server says the signal is weak a small
  note reads "Weak signal (46%) — the picture may break up." (Audio Guide
  reads it out). When every tuner a channel needs is busy, the channel list,
  Recent row and Up/Down zapping show only the channels you can join, with
  "All tuners are in use — showing channels you can join." (or "All tuners
  are in use. Try again in a few minutes." with Try again when none are
  left); the list re-checks every 30 seconds so channels come back when a
  tuner frees up. Error screens no longer show player error codes or raw
  server pages: they say "Can't reach your Bowtie server…", "The stream
  stopped. Try again." or the server's own message, and keep the detail in
  the debug log.
- **Web: weak-signal note and reception in Stats.** While a live channel's
  antenna signal is weak, the player shows a small, steady note — "Weak
  signal (46%) — the picture may break up." — and Stats shows the latest
  reading ("Signal quality 46% · strength 96% · error-free 0%"). Nothing
  shows against older servers or for recordings.
- **Web: all tuners busy.** When every tuner is busy with other channels,
  the Recent row, channel search and the Multiview picker show only the
  channels you can join, under "All tuners are in use — showing channels
  you can join." (or "All tuners are in use. Try again in a few minutes."
  when none can start). The guide keeps every row for browsing and
  recording, but dims busy channels and turns off their Watch actions. The
  guide and an open Multiview picker check again every 30 seconds and when
  you come back to the tab.

### Changed

- **Web: plain-words errors.** HTTP status text, proxy pages and browser
  network errors no longer reach viewers: they see "Can't reach your Bowtie
  server. Check your connection and try again.", "The stream stopped. Try
  again." or a plain fallback, with the detail in the browser console. The
  server's own messages are shown as before.

## [0.20.1] — 2026-10-06

### Changed

- **Plain-words errors when a channel won't start.** Instead of messages
  like "no signal on this channel: ingest dial: device returned HTTP 503:
  807 No Video Data", everyone now sees what happened and what to do —
  "This channel isn't coming in right now — your antenna isn't getting a
  picture from it. Try again later or pick another channel." — in every app.
  Admins also get the technical cause in parentheses. A device that can't
  play a channel's format no longer shows the raw codec error to viewers.

## [0.20.0] — 2026-10-05

### Added

- **Notifications: username and password.** Admin → Settings →
  Notifications has **Username** and **Password or access token** fields
  for a protected ntfy topic (or any URL behind a login); for an ntfy
  access token, leave Username empty. The password is never sent back to
  the page, an empty field keeps the saved one, and **Remove the saved
  password** clears it. A `user:pass@` already in the URL keeps working
  and moves into the fields the next time you save, so it's no longer
  shown in the URL. **Send test** uses what's in the form.
- **Mac app: SharePlay.** Watch Together works in the Mac app too, with
  iPhone, iPad, Apple TV or another Mac on a FaceTime call: the SharePlay
  button in the player's top bar shares the channel, and joining a group
  opens its channel and follows the sharer's channel changes.
- **`BOWTIE_HDHOMERUN_GUIDE=off`** stops a server from downloading the free
  HDHomeRun guide, so a test or second server sharing a tuner doesn't use
  up the downloads your main server needs.

### Fixed

- **Free HDHomeRun guide never arriving.** SiliconDust limits how often each
  tuner may download its guide and answers HTTP 403 once that's used up.
  Bowtie retried every hour, which kept it refused. Now a 403 waits the
  same 20-28 hours as a successful download, the next allowed time is kept
  across restarts, and Admin → EPG → Refresh follows the same schedule. The
  Admin message no longer claims a once-a-day limit.
- **Channels in number order.** Channel lists, the guide and the IPTV
  playlist listed channels as text, so 11.1 came before 5.1. They're now in
  channel-number order (5.1, 5.2, 5.10, 9.1, 11.1) in every app.

## [0.19.2] — 2026-10-05

### Added

- **Find and add your Schedules Direct lineup in Bowtie.** Admin → Settings
  → Schedules Direct → **Find your lineup**: enter a ZIP or postal code,
  then **Add** a lineup (antenna lineups are listed first). Bowtie adds it
  to your Schedules Direct account and picks it; press Save. Bowtie uses
  Schedules Direct's newer JSON service, whose lineups are managed in the
  app — the "Add a new lineup" link on the Schedules Direct website is for
  its older XML service and doesn't apply.

### Fixed

- **Schedules Direct: clear errors instead of "unreachable".** A new
  account (a trial, say) has no lineups; Load lineups said "schedules
  direct is unreachable" and now says the account has no lineups yet and
  points you to Find your lineup. Other Schedules Direct errors (an expired
  account, for one) show what Schedules Direct said; "unreachable" now
  means only that the server couldn't reach Schedules Direct, and the
  server log records the underlying error.

## [0.19.1] — 2026-10-04

### Fixed

- **Web: Back, Forward and refresh.** Recordings, Admin and Account have
  their own addresses (`/recordings`, `/admin/epg`, …), so the browser's Back
  button — and the Back gesture on phones — moves between them and closes a
  player instead of leaving Bowtie, and refreshing keeps you where you were.
  Refreshing on a player goes back to the list without starting a stream.

## [0.19.0] — 2026-10-04

### Added

- **Record by time (web).** Recordings → Upcoming → **Record by time**:
  pick a channel, a date and a start and end time (an end before the start
  runs past midnight) — handy for a game that's not in the guide, or a
  server with no guide data. Asks before going ahead if your tuners are
  already booked.

## [0.18.1] — 2026-10-04

### Fixed

- **Web: leaving a channel while it's still starting** no longer leaves a
  tuner busy for a couple of minutes.
- **Web guide with no listings** now says so ("No guide data yet"; admins
  get a link to Admin → EPG), and Admin → EPG explains the free HDHomeRun
  guide's once-a-day limit instead of showing "stale" and "HTTP 403".
- **Web guide search** also finds channels by name or number.
- Web: focus returns to where you were after closing a player; clearer
  sign-in and TV-code errors; Admin → Users form fields no longer overlap;
  Multiview explains that each channel uses a tuner; one request (not two)
  to stop a stream; screen readers hear "4 seconds behind live".

## [0.18.0] — 2026-10-04

### Added

- **Install the web app.** Phones, tablets and computers can add Bowtie to
  the home screen or install it as an app with its own icon and window
  (over HTTPS, or on `localhost`).
- **Guide filters on Roku** — All · Sports · Movies · News · Kids · New, like
  the other apps (Left/Right on the chip row above the channels).

### Fixed

- **Recording padding:** a recording's end padding now gives way only when
  that frees a tuner (not while another show on the same channel is still
  recording), and only one at a time.
- **Find ads again** restarts a scan that's already running, so edits to
  `comskip.ini` take effect; a recording with no ads no longer turns
  commercial detection off.
- Saving a playback position needs the same access as playing the
  recording.
- A recording deleted just as it finished could leave an empty folder.
- Notifications: a busy database no longer drops a notification.
- Web Multiview: the channel picker keeps keyboard focus inside it and gives
  it back when closed.
- Web: a background refresh on Recordings can't bring back something you
  just removed, and an open recording picks up its new breaks after **Find
  ads again**.

## [0.17.0] — 2026-10-04

### Added

- **Continue watching.** Recordings you've started show up in a row at the
  top of the guide and Recordings (web, iPhone/iPad, Mac Recordings, Apple
  TV home, Android, Android TV / Fire TV, Roku home) — most recently watched
  first, with
  how much is left. Pick one to carry on where you stopped; remove one to
  start it over. Recordings carry `positionUpdatedAt` in the API.

## [0.16.0] — 2026-10-04

### Added

- **Notifications (Admin → Settings → Notifications).** Get a message on
  your phone when a recording fails, the disk is nearly full, or the guide
  hasn't updated for a day (and optionally when a recording is ready). Paste
  an [ntfy](https://ntfy.sh) topic URL (free phone app), a Discord webhook,
  or any URL that accepts a JSON POST, and press **Send test**. See README →
  Notifications.

## [0.15.0] — 2026-10-04

### Added

- **Guide filters: All · Sports · Movies · News · Kids · New** on the web,
  iPhone/iPad, Apple TV, Mac, Android and Android TV / Fire TV. Programs
  outside the filter dim and channels with nothing matching in view are
  hidden ("No sports on in this time window" if nothing is). Your choice is
  remembered on each device. Bowtie now keeps every category the guide gives
  a program (it used to keep only the first), so filters catch more.
- **Recording quality (Admin → Recordings).** Keep recordings at 720p
  (about 1.7 GB an hour, as before) or up to 1080p (up to about 3.4 GB an
  hour; 1080i is deinterlaced, 720p broadcasts aren't upscaled). Applies to
  recordings made after the change.

### Changed

- The IPTV XMLTV feed lists each of a program's categories separately.

## [0.14.0] — 2026-10-04

### Added

- **Skip commercials.** When [Comskip](https://github.com/erikkaashoek/Comskip)
  is available (the Docker image includes it), Bowtie finds the commercial
  breaks in each finished recording in the background, and every recording
  player — web, iPhone/iPad, Apple TV, Mac, Android, Android TV/Fire TV and
  Roku — shows **Skip ad** while you're in one. Turn on **Skip ads
  automatically** to skip each break once. Older recordings are scanned too,
  newest first. Set `BOWTIE_COMSKIP_PATH=off` to turn it off. After tuning
  `comskip.ini`, admins can press **Find ads again** in the web recording
  player. See README → Commercial detection.
- **Sleep timer on Roku** (live TV and recordings), like the other apps.

### Changed

- **Roku:** Right in the live player now opens **Options** (quality and the
  sleep timer); Down in a recording opens the sleep timer; Settings can be
  moved through with Up/Down.

## [0.13.0] — 2026-10-04

### Added

- **Multiview (web).** Watch up to four live channels at once — 1, 2 or a
  2×2 grid (stacked on phones). One tile has sound: click a tile or press
  1–4 to move it. Each tile can change channel, go full screen or close, and
  shows its own error (tuners busy, stream limit, no signal) without stopping
  the others. Tiles without sound start at a lower quality to save bandwidth.
  "Restore last" brings back your last set (it never starts streams on its
  own). Open it from the Multiview button in the guide.
- **Sleep timer** on iPhone/iPad, Apple TV, Mac, Android and Android TV /
  Fire TV: 15 minutes to 2 hours, or "End of this program". A minute before,
  a "Still watching?" prompt lets you keep going; otherwise playback stops
  and the tuner is freed.
- **Recording storage and padding (Admin → Recordings).** A storage gauge
  (recordings, other files, free space), recording counts, a warning when the
  disk is almost full, and how early to start / how long to keep recording
  (were fixed at 1 and 3 minutes). End padding now gives way: if another
  recording needs the tuner when its show starts, a recording that is only
  in its end padding stops early.
- **Backup (Admin → Settings → Download backup).** A snapshot of accounts,
  channels, guide matches, series rules, the recording list and settings —
  see README → Backup and restore. Token-signing keys and sign-in sessions
  are left out, so restoring signs everyone out.
- **Roadmap** (`docs/roadmap.md`): what antenna viewers ask for most, what
  Bowtie covers, and what's next.

### Fixed

- **Apple apps:** playing a recording no longer stops live TV until the
  recording actually starts; if it can't, live TV keeps playing.

## [0.12.1] — 2026-10-04

### Fixed

- **Changing channels from an IPTV player at your stream limit.** Players
  like TiviMate and Kodi often open the next channel before closing the last;
  at an account's stream limit the new channel now replaces the old one
  instead of failing.
- **Deleting a recording while it converts** stops the conversion right away
  instead of letting FFmpeg finish into a deleted folder.
- **Turning off the free HDHomeRun guide** now removes its listings and the
  channel matches it made (matches you set by hand stay).
- **Guide search on restricted accounts** fills its results from allowed
  programs, and blocked programs no longer match on their descriptions.
- **TV sign-in codes** are limited to 10 per device every 10 minutes.

## [0.12.0] — 2026-10-04

### Added

- **Free TV guide from your HDHomeRun (no account needed).** Bowtie now
  fetches the guide SiliconDust gives every HDHomeRun owner (about 2-3 days
  ahead; 14 with an HDHomeRun DVR subscription) and matches it to your
  channels by number, so the guide fills in on its own. Channels you already
  mapped are left alone, and it refreshes once a day at a random time. It is
  on by default; turn it off with the `hdhomerun.enabled` admin setting.
  Episode and series IDs and new/repeat flags come along, so series
  recordings work with it too.

- **Mac app.** A native macOS app (sidebar with Favorites, Recent, Channels
  and Recordings; full screen, picture in picture; Space, L for live,
  ⌘↑/⌘↓ to change channel). Built in CI alongside iOS; see `ios/README.md`
  for adding it to App Store Connect or notarizing it.
- **Sign in with your phone on TVs.** Apple TV, Android TV / Fire TV and Roku
  open on a QR code: scan it, approve on your phone, and the TV is signed in —
  no typing a password with a remote. Or open `<server>/link` and enter the
  code. (Account → Enter a TV code in the web app.)
- **Record a series.** "Record series" next to Record (web, iPhone/iPad,
  Apple TV, Mac, Android, Fire TV, Roku) records every new episode on that
  channel (web: any channel, all episodes, keep the latest N). Shows you
  record are under Recordings → Shows. Skipping an upcoming episode keeps it
  skipped.
- **Search the guide.** Search titles, episodes and descriptions from the
  web, iPhone/iPad, Mac, Apple TV and Android, then watch or record (or
  record the series) from the results.
- **Parental controls.** In Admin → Users, limit an account to some channels,
  a maximum rating (TV-Y … TV-MA) and optionally block unrated programs.
  Blocked programs show 🔒 in the guide and recordings; starting one is
  refused, and a show that changes into a blocked rating stops. Ratings come
  from the guide (Schedules Direct has them; the free HDHomeRun guide
  doesn't). Admins are never limited.
- **Use Bowtie in other apps (Xbox via Kodi, VLC, TiviMate, Plex,
  Jellyfin).** Account → "Use Bowtie in other apps" gives you a personal M3U
  playlist and XMLTV guide link. Kodi's IPTV Simple Client on an Xbox, VLC,
  TiviMate, Plex and Jellyfin can then watch through Bowtie (with your
  account's limits and parental controls).
- **SharePlay on iPhone, iPad and Apple TV.** Watch a channel together on a
  FaceTime call: everyone joins the sharer's stream, and pause, rewind and
  Live stay in sync. Each person signs in to your server with their own
  account. (Needs the Group Activities capability on the App ID; test on
  real devices.)

### Fixed

- Clearing a channel's guide mapping now means "no guide" (automatic
  mapping won't fill it back in).
- Android: "Try again" on a recording gets a fresh link (it failed after the
  link expired).

### Changed

- **New logo.** The icon is now an old-school UHF bowtie TV antenna instead
  of a necktie bowtie, on every app: iPhone/iPad, Apple TV (layered icon and
  top shelf), Android (adaptive and themed icon, which replaces the stock
  Android icon), Android TV / Fire TV (icon and banner), Roku (channel poster
  and splash), and the web (favicon, home-screen icon, header and sign-in).
  Source SVGs are in `docs/brand/`.

## [0.11.0] — 2026-10-04

### Added

- **DVR: record shows.** Pick a program in the web guide (or long-press a
  channel on iPhone/iPad, Apple TV, Android and Fire TV) and choose
  **Record**. Recordings capture the broadcast from the antenna (a recording
  on a channel someone is watching shares their tuner), start a minute early
  and end three minutes late, and keep trying for the whole show if every
  tuner is busy. When the show ends Bowtie converts it for playback; then it
  appears under **Recordings** with seeking and resume where you left off.
  Missed recordings say why ("No tuner was free"). Scheduling more shows at
  once than you have tuners asks before going ahead. Mark a recording
  **Keep** so it's never deleted to free space. Recordings are stored in
  `/data/recordings` (`BOWTIE_RECORDINGS_DIR`); see the TrueNAS guide.

### Fixed

- **Signed out in a second tab.** Two tabs (or an app waking up twice)
  refreshing at the same moment no longer signs you out.

## [0.10.0] — 2026-10-04

### Added

- **Favorites.** Star a channel (☆ in the web guide; swipe or long-press on
  iPhone/iPad; click-and-hold Select on Apple TV; the star button or
  long-press on Android; hold OK or ☰ on Fire TV / Android TV; `*` on Roku).
  Favorites sit at the top everywhere, and channel up/down on TV visits them
  first. Favorites follow your account across devices.
- **Recent.** A row of the channels you watched lately (after 30 seconds of
  watching, so zapping past a channel doesn't count) on every app.

## [0.9.0] — 2026-10-03

### Added

- **Per-account limits.** In **Admin → Users**, set how many **Streams** an
  account may watch at once and how many **Tuners** it may use, so someone you
  share the antenna with can't take every tuner. Watching a channel another
  account is already watching never uses a tuner, so it doesn't count. Admins
  are never limited. A viewer over a limit sees, for example, "Your account
  can use 1 tuner at a time. Stop another channel first." (HTTP 429,
  `code: "user_limit"`).

### Fixed

- **Android/Fire TV: quick channel changes no longer leave a stream running
  on the server.** Changing channel again before the last one started now
  cancels that request outright, so it can't count against an account's
  limit (or hold a tuner) until it times out.

## [0.8.0] — 2026-10-03

### Added

- **Closed captions.** The broadcast's captions (CEA-608) become a separate
  caption track that works with every encoder, including Intel QSV. Turn
  them on with **CC** in the web and Android players, the system Subtitles
  menu on iPhone/iPad/Apple TV, or `*` on Roku.
- **Other audio languages and 5.1.** Every broadcast audio track is offered
  (e.g. FOX 9's Español): **Audio** in the web, iPhone/iPad and Android
  players, the system audio panel on Apple TV, `*` on Roku. The original
  Dolby 5.1 is also offered; surround-capable devices pick it automatically.
- **Choices are remembered** per device (audio language, captions on/off).
- **Shared rewind across accounts.** Viewers of a channel at the same quality
  share one transcode and one rewind window, whatever their account or audio
  format (AC-3 and AAC clients no longer split).
- **Adaptive quality (admin switch, off by default).** Admin → Settings →
  Streaming → *Adaptive quality*: one transcode per channel at
  1080/720/480/360 (never above the broadcast) that **every** viewer shares;
  players pick the quality for their connection, and a viewer's quality
  setting or account limit caps it. Check it on your GPU first:
  `docs/deploy/adaptive-quality-check.md`.
- **No more upscaling:** "Original" on a 720p channel now stays 720p.
- Quality pickers read as "the most this player will use".
- `BOWTIE_MULTITRACK=off` turns off captions, extra audio and 5.1.
- If a channel can't start with all its tracks, it falls back to one quality
  and its main audio automatically.
- **iPhone/iPad: "Live" button.** The player's top controls show **Live** with
  a red dot while you're at the live point. When you've rewound (or a channel
  you just tuned starts behind), it shows how far behind you are
  (e.g. "Live −0:20"); tap it to jump back to live.
- **Easy Android and Fire TV installs.** Open `https://<your-server>/android`
  on a phone, or type `https://<your-server>/tv` into the free Downloader app
  on a Fire TV, to get the app that matches your server
  ([guide](docs/install/android.md)). APKs now carry the release version, so
  each release installs over the last.

### Fixed

- **Android phone: the Bowtie controls (Back, Quality, Stats) never came back**
  after their first auto-hide; they now show with the player controls and sit
  under the channel name, clear of the scrubber.
- **iPhone/iPad: live rewind controls were unreachable.** Bowtie's own player
  chrome caught every tap, so the system scrubber, ±10 s skip and jump-to-live
  never appeared. Taps now reach the system controls, and Bowtie's quality,
  stats and Done buttons sit in the top row (AirPlay uses the system button).

## [0.7.0] — 2026-10-03

### Added

- **Channels the antenna can't receive are marked.** The server learns each
  channel's reception from real tunes (the HDHomeRun only reports signal for
  a channel it's tuned to): a "no signal" answer marks the channel, a working
  stream clears it. Web, iOS, Apple TV, Android and Fire TV dim those
  channels and label them "No signal"; they stay tappable since signal can
  return. API: `reception` and `receptionCheckedAt` on `/api/v1/channels`
  and `/api/v1/guide`.
- **"All tuners in use" says when another app holds them.** The 503 body
  has `otherInUse` (tuners the HDHomeRun reports busy minus the ones Bowtie
  holds), and every app adds e.g. "1 tuner is in use by another app (like
  Plex)."
- **Apple TV app is ready for TestFlight**: layered app icon, Top Shelf
  images, and the iOS bundle ID so it ships as a tvOS platform of the same
  App Store Connect app.

## [0.6.2] — 2026-10-03

### Fixed

- **Playback resumes within about 2 seconds of the signal coming back.**
  While the tuner keeps answering "no signal", Bowtie now retries at most
  every 2 seconds instead of backing off toward 30 seconds. After a
  40-second loss of signal, playback resumed 22 seconds sooner (45 s gap
  instead of 67 s).
- **A long loss of signal no longer restarts FFmpeg when the signal
  returns.** The 30-second "stuck transcoder" rule counted the quiet time
  with no input as FFmpeg being stuck, so the first data after an outage
  longer than 30 seconds cut FFmpeg off. It now counts only time that data
  actually waited.

## [0.6.1] — 2026-10-03

Roku release: first build verified on a real Roku TV against production.

### Fixed

- **The Roku channel installs.** A stray `bs_const=true` in the manifest made
  the firmware reject the whole package.
- **Roku screens receive API responses.** A hidden screen tearing down its
  listener removed every screen's listener, so Connect never saw the server
  answer. Listeners are now scoped per screen.
- **The Roku channel list loads.** It crashed on a misnamed date method.
- **Back on Roku always ends the session.** A request sent at the same moment
  as another one could be dropped, leaving the viewer on the server until the
  idle timeout.
- **Quality is reachable on Roku TVs.** Roku TVs keep `*` for their picture
  menu during playback; press **Right** to open the quality dialog.
- Roku request bodies use the API's camelCase keys; Connect and Login are
  centered; the on-device self-test passes 41/41.

## [0.6.0] — 2026-10-02

Reliability release: ordinary hiccups no longer freeze or end a stream.

### Fixed

- **Players no longer freeze when FFmpeg restarts.** A restarted FFmpeg
  continues the playlist's numbering with a discontinuity marker instead of
  starting over at segment 0, which players treated as going back in time.
- **A briefly slow FFmpeg is no longer restarted.** Each transcoder gets a
  16 MiB buffer (about 7 s of 1080i); if it falls further behind, the oldest
  data is dropped (with the stream tables re-sent so playback resyncs)
  instead of cutting FFmpeg off after 2 s. It is restarted only if it takes
  nothing for 30 s.
- **Dead device connections are detected.** If the tuner sends nothing for
  8 s, Bowtie reconnects (previously it waited forever).
- **Weak signal during playback is retried.** A reconnect answered with
  "no signal" (HDHomeRun 806/807) keeps retrying for up to 60 s instead of
  ending every viewer's session as if the tuner had been taken.
- **Device requests time out.** Connecting to the tuner gives up after 5 s
  and waiting for its answer after 12 s; a hung tuner no longer hangs
  session start.
- **The device stream outlives the start request**, so every new session no
  longer reconnects to the tuner one second in.
- **Restarts Bowtie triggers itself no longer end playback.** FFmpeg used to
  write "end of stream" to the playlist when Bowtie closed its input, so
  players stopped during the restart.
- **A restart waiting on a slow tuner no longer stalls every viewer** on
  every channel; the device wait now happens outside the session lock.
- **A truly hung FFmpeg is stopped and restarted**, not just cut off from
  its input.
- **The admin tuners view no longer blocks** (or blocks other channels'
  starts) while one channel is still connecting to the tuner.

### Added

- Server log lines for FFmpeg exits (session, channel, backend, uptime,
  FFmpeg's error), restarts, dropped data and reconnects.

## [0.5.5] — 2026-10-02

### Fixed

- QSV: sessions no longer fail with "ffmpeg exited before playlist ready".
  The `vpp_qsv` scaler was given `w=-1`, which FFmpeg 5.1 (the image's
  build) doesn't treat as "keep aspect", so it produced a 0-pixel-wide frame
  ("Picture size 0x1088 is invalid"). The width is now an explicit
  aspect-preserving expression.
- When FFmpeg exits during startup, the error now ends with FFmpeg's last
  error lines, so admins see the actual cause in the app.

### Added

- iOS / tvOS: saved servers. The Connect screen lists every server you've
  used; tap one to switch, long-press to remove it. Each server keeps its own
  login, and "Change server" no longer signs you out, so switching between
  servers doesn't require signing in again. Existing installs keep their
  server and login.

## [0.5.4] — 2026-10-02

### Fixed

- iOS / tvOS: live channels no longer fail with "Playback stalled" as soon as
  they start. AVPlayer begins every load waiting to buffer, which the apps
  treated as a stall; their retries then reloaded the stream before it could
  start. A stall now needs playback to have started and a wait longer than
  4 s (or no start within 20 s).
- VideoToolbox (Mac-hosted servers): H.264 streams play on Apple devices
  again. The encoder's closed-caption SEI was malformed and AVPlayer
  rejected the whole stream (CoreMediaErrorDomain -12971); captions are now
  off for that encoder.

### Added

- iOS UI test that plays a channel end to end against a live server
  (skipped unless `TEST_RUNNER_BOWTIE_UITEST_URL` is set).

## [0.5.3] — 2026-10-02

### Fixed

- "Failed to start session" now says why. The underlying cause is always
  logged, and admins see it in the error message (for example in the iOS
  app), so a failing channel can be diagnosed without digging through logs.
- A channel the tuner can't receive (HDHomeRun `806 Tune Failed` /
  `807 No Video Data`, weak or no signal) is reported as "no signal on this
  channel" (HTTP 502) instead of "all tuners in use".
- Any other non-2xx device response (for example an unknown channel) is
  now an error. Previously it was streamed into FFmpeg as if it were video,
  which surfaced as a generic "failed to start session".
- The ingest tail and stall timers start when their countdown begins, not
  when their goroutine is scheduled.

### Added

- `GET /api/v1/version` reports the running server version (public).

## [0.5.2] — 2026-10-02

### Fixed

- QSV streams no longer fail with "failed to start session". The `vpp_qsv`
  filter was given `scale_mode=hq`, which the image's FFmpeg 5.1 rejects, so
  every QSV session died on its first frame. Exposed by 0.5.1 making QSV
  available (and selected by `auto`) on Gen12+ iGPUs.
- Docker image now reports its release version in the startup log instead of
  `0.1.0-dev`.

## [0.5.1] — 2026-08-07

### Fixed

- Docker image now includes the Intel oneVPL GPU runtime (`libmfx-gen1.2` +
  `libvpl2`), enabling the `qsv` encoder path on Gen12+ iGPUs (12th/13th-gen
  Core, e.g. i3-13100). Previously only `vaapi` probed on those chips — same
  silicon, but now both API paths are available.

## [0.5.0] — 2026-08-07

### Added

- **Live pause / rewind (DVR buffer)** — settings-backed
  `streaming.bufferMinutes` (default **15**, range 2–60). HLS list size follows
  the buffer at session start. Web seek bar (LIVE badge, skip-back 30s,
  jump-to-live); native scrubbers on iOS/tvOS and Android/Fire TV (DPAD ±30s).
  Out-of-window positions clamp to live with notice:
  *"Jumped to live — paused longer than the buffer"*. Roku: pause/resume only
  this cycle (REW probe documented for a later seek UI).
- **Tuner reuse** — one HDHomeRun tuner per channel regardless of concurrent
  quality/profile variants. Per-channel ingest fan-out with single-flight dial,
  join buffer (PAT/PMT), 5s empty tail, and reconnect. **Verified on real
  hardware:** dual-profile sessions on one channel hold a single tuner.
- **Session heartbeats** — `POST /api/v1/sessions/{viewerId}/heartbeat` every
  15s from all clients while the player is open (playing or paused), authorized
  with the **stream token** query param (or Bearer). Web also beats on
  `visibilitychange` → hidden. Roku enqueues only when ApiTask `queueDepth` < 3.
- **Viewer idle timeout** 30s → **90s** so throttled background tabs and brief
  client hiccups survive between heartbeats. Session empty-grace remains 60s.
- Admin settings: **Streaming buffer (minutes)** with tmpfs sizing hint.
  Deploy docs: segment tmpfs guidance **2g → 4g** with buffer math
  (~60 MB/min/session at top profile).

### Changed

- FFmpeg ingest path uses stdin (`pipe:0`) with `+discardcorrupt` when the
  session is fed by the shared ingest (URL input retained as fallback).
- Admin tuners payload includes `ingestChannels` (active ingest channel IDs).

### Breaking

None — API is additive (`streaming` settings section optional on PUT;
heartbeat endpoint new; existing clients keep working).

## [0.4.0] — 2026-08-07

### Added

- **EPG-less watching** — channels are watchable with zero guide configured.
  Empty guide state splits by role (admin vs viewer copy). Program-less cells
  say "No guide data — press to watch". Admins can **▶ Preview** disabled
  channels from Admin → Channels (viewers still get 404 for disabled).
- **Admin → Settings** control plane (DB-backed, restart-free):
  - XMLTV source + refresh interval
  - Schedules Direct username/password + lineup picker (`Load lineups`)
  - Encoder selection (from probe `available` + `auto`) and Allow HEVC
  - Per-section Save with "Saved." feedback; EPG tab keeps status + Refresh only
- **Mobile-friendly web** — 640px breakpoint: admin tables card-collapse,
  scrollable nav pills, touch targets ≥44px, guide/player polish, player
  quality bottom sheet on narrow viewports.
- Settings API: `GET`/`PUT /api/v1/admin/settings`, `GET /api/v1/admin/epg/lineups`.

### Changed

- EPG supervisor always runs and re-reads settings each cycle (enable/disable
  sources and change intervals without restart).
- Stream manager and `/admin/transcode` `selected` read encoder/HEVC from the
  same settings provider per session.
- iOS/tvOS empty-now copy: "Nothing on now" → "No guide data".
- Deploy docs (README, Compose comments, TrueNAS) point product settings at
  Admin → Settings.

### Breaking-ish (ops)

**`BOWTIE_ENCODER` and yaml EPG/transcode keys are first-boot seeds, not live
overrides.** On first start after upgrade, absent DB keys are presence-seeded
from env/`config.yaml` (defaults: encoder `auto`, refreshHours `12`,
allowHevc `false`). After a key exists in the DB — including an intentional
empty string (e.g. XMLTV disabled) — Admin → Settings is the sole source of
truth; changing env/yaml for those product keys no longer overrides stored
values. Infra keys still apply every start: listen address, data dir, segment
dir, FFmpeg path, `devices` / `BOWTIE_DEVICES`.

Existing deployments: first boot after upgrade seeds from current config —
zero behavior change until you edit Admin → Settings.

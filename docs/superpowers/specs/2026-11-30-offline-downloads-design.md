# Offline downloads of recordings: design

Date: 2026-11-30. Status: phases 1 (#89) and 2 (#113) shipped; phase 3 (iPhone and iPad) in
progress. The Mac app is left for later.

## Goal

Let someone save a ready recording to a phone, tablet or laptop and watch it
with no connection to the server (a flight, a car trip, a cabin), with the
resume position and commercial markers they would have at home.

Plex and Channels DVR both offer this. In Bowtie it is cheap on the server,
because a ready recording is already H.264 + AAC; the work is mostly in the
apps.

## What gets downloaded

One **MP4 file** per recording: the recording's H.264 video and its first AAC
(stereo) track, **remuxed without re-encoding** (`-c copy`, `+faststart`).

Why one MP4 and not the HLS files the players stream:

- One file downloads with plain HTTP and resumes with `Range`. That is what
  Android's `DownloadManager`/WorkManager, iOS background `URLSession` and a
  browser's Save all do well.
- It plays in AVPlayer, ExoPlayer, a browser and any desktop player.
- Downloading HLS would need `AVAssetDownloadTask` on Apple and Media3's HLS
  downloader on Android, each with Bowtie's per-file stream token, and the
  result could only be played inside Bowtie.

Remuxing is disk-bound and fast: an hour at 720p (about 1.8 GB) takes seconds
to tens of seconds, and uses no encoder.

Left out in the first version:

- **AC-3 5.1 tracks.** Phones play stereo; 5.1 would add size and is not
  supported everywhere in MP4. It can be added as a second audio track later.
- **A smaller copy.** See phase 4.

## Server

### Endpoints

`POST /api/v1/recordings/{id}/download` (signed-in user)

Body `{"quality": "original"}` (optional; `original` is the only value for
now). Same checks as `POST /play`: the recording must be ready (409) and
allowed by the caller's parental controls (403, `code: parental`).

Starts preparing the MP4 if it isn't on disk, and answers with its state.
Clients call it again every couple of seconds until it is ready.

```json
{ "state": "preparing", "progress": 0.42 }
{ "state": "ready", "url": "/api/v1/recordings/12/download/original.mp4?token=…",
  "sizeBytes": 1834221568, "fileName": "Jeopardy! - 2026-11-28.mp4",
  "durationSec": 1800, "positionSec": 312 }
{ "state": "failed", "error": "…" }
```

A request after a failure tries again. 507 when the disk doesn't have room
for the copy (the recording's size plus the DVR's free-space floor).

`GET /api/v1/recordings/{id}/download/original.mp4?token=…`

Serves the file with `http.ServeFile` (so `Range`, `If-Range` and
`Content-Length` work and downloads resume) and
`Content-Disposition: attachment` with a readable file name. The token is the
recording's stream token from the POST (12 h, the same one HLS playback uses);
a client resuming later asks the POST again for a fresh URL.

### Preparing

In the `dvr` package, owned by `dvr.Service` so a recording's delete can stop
it, as it already does for conversion and commercial detection:

- The MP4 is written to `<recording>/download/original.mp4.tmp` and renamed
  when FFmpeg succeeds, so a half-written file is never served.
- One remux at a time; others wait their turn (they are disk-bound, and the
  live transcodes matter more).
- Progress comes from FFmpeg's `-progress` output (`out_time_us`) against the
  recording's duration.
- Deleting the recording stops its remux and removes the folder, as today.
- The copy is a cache. Every `GET` touches `original.used`; the DVR's tick
  deletes copies nobody has fetched for 3 days. The retention sweep, which runs
  when disk is low, also drops all copies first.

The copy is not counted in a recording's size (the admin storage gauge
already walks folders for in-progress recordings only); this is accepted,
since copies are short-lived.

### Access, and what offline means for it

Parental controls are checked when the download is prepared (as for play),
and the GET checks the recording still exists and is ready. Once a file is on a device it plays offline, so
a rating change or a server-side delete does not remove it. Apps remove all
downloads when the user signs out, so a shared device doesn't keep the
previous person's files.

## Apps

| App | Plan |
|---|---|
| Web | Phase 1. A Download button on a recording: prepares, shows progress, then hands the URL to the browser to save. |
| Android phone/tablet | Phase 2. |
| iPhone/iPad | Phase 3. |
| Mac | With phase 3 if the shared code allows it, else later. |
| Android TV / Fire TV, Apple TV, Roku, Windows/Xbox | Not planned: TVs sit on the home network and have little storage. |

What the phone and tablet apps do (phases 2 and 3):

1. A **Download** action on a ready recording (detail screen and long-press).
2. Prepare: call the POST until ready, showing "Preparing…" with progress.
3. Download in the background with the system's downloader, with a progress
   notification, resuming after a network drop or app restart. Wi-Fi only by
   default, with a setting to allow mobile data.
4. Check free space first, and say so when the file won't fit.
5. Save the recording's metadata with the file (title, episode, channel,
   duration, commercial breaks, artwork) as JSON.
6. A **Downloads** section in Recordings, which also works when the server
   can't be reached: each item shows size, plays the local file, and can be
   deleted.
7. The local player uses the same skip-ad markers and saves the position
   locally; when the server is reachable again it sends the newest position
   with `PUT /recordings/{id}/position`.
8. Signing out deletes downloads.

## Phases

1. **Server endpoints + web Download button** (this PR). Includes this design,
   OpenAPI, tests with FFmpeg.
2. **Android phone and tablet downloads.**
3. **iPhone and iPad downloads** (Mac if it comes along).
4. **A smaller copy** (`quality: "small"`, about 540p at 1.5 Mbps, roughly 0.7
   GB an hour) for phones with little storage. This re-encodes, so it uses the
   configured encoder and takes minutes, which the prepare-and-poll flow
   already handles. The apps get a quality choice. Worth doing once people
   use downloads.

## Open questions

- Should an admin be able to turn downloads off, or off per user? Not in phase
  1; easy to add as a setting checked by the POST.

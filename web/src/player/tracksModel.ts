export type TrackPrefs = { audioLang: string | null; captions: boolean | null }

const KEY = 'bowtie.trackPrefs'
const EMPTY: TrackPrefs = { audioLang: null, captions: null }

function defaultStorage(): Storage | undefined {
  try {
    return window.localStorage
  } catch {
    return undefined
  }
}

export function loadTrackPrefs(storage: Storage | undefined = defaultStorage()): TrackPrefs {
  try {
    const raw = storage?.getItem(KEY)
    if (!raw) return { ...EMPTY }
    const p = JSON.parse(raw) as Partial<TrackPrefs>
    return {
      audioLang: typeof p.audioLang === 'string' ? p.audioLang : null,
      captions: typeof p.captions === 'boolean' ? p.captions : null,
    }
  } catch {
    return { ...EMPTY }
  }
}

export function saveTrackPrefs(p: TrackPrefs, storage: Storage | undefined = defaultStorage()): void {
  try {
    storage?.setItem(KEY, JSON.stringify(p))
  } catch {
    /* private mode / quota: the preference just isn't remembered */
  }
}

const primary = (tag: string) => tag.toLowerCase().split('-')[0]

/** Index of the track matching the preferred language, or -1 to keep the default. */
export function pickAudioIndex(tracks: { lang?: string }[], preferred: string | null): number {
  if (!preferred) return -1
  const want = primary(preferred)
  return tracks.findIndex((t) => t.lang !== undefined && primary(t.lang) === want)
}

export function audioTrackLabel(t: { name?: string; lang?: string }, i: number): string {
  return t.name || t.lang || `Audio ${i + 1}`
}

/** The parts of a TextTrack the caption helpers use (tests pass plain objects). */
export type CaptionTrackLike = { kind: string; mode: string }

/**
 * Closed captions carried in the video (CEA-608, declared as CLOSED-CAPTIONS
 * in the master). hls.js adds them to the video element on the first caption
 * it decodes, and Safari's native player adds them itself; both use kind
 * "captions". WebVTT renditions are kind "subtitles" and go through
 * hls.subtitleTrack instead.
 */
export function inbandCaptionTracks<T extends CaptionTrackLike>(list: ArrayLike<T>): T[] {
  return Array.from(list).filter((t) => t.kind === 'captions')
}

/** Show (or turn off) every in-video caption track; returns how many there are. */
export function setInbandCaptions(list: ArrayLike<CaptionTrackLike>, on: boolean): number {
  const tracks = inbandCaptionTracks(list)
  for (const t of tracks) t.mode = on ? 'showing' : 'disabled'
  return tracks.length
}

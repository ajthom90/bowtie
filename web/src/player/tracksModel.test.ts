import { describe, expect, it } from 'vitest'
import {
  audioTrackLabel,
  inbandCaptionTracks,
  loadTrackPrefs,
  pickAudioIndex,
  saveTrackPrefs,
  setInbandCaptions,
} from './tracksModel'

function memStorage(): Storage {
  const m = new Map<string, string>()
  return {
    get length() { return m.size },
    clear: () => m.clear(),
    getItem: (k) => m.get(k) ?? null,
    key: (i) => [...m.keys()][i] ?? null,
    removeItem: (k) => void m.delete(k),
    setItem: (k, v) => void m.set(k, v),
  }
}

describe('tracksModel', () => {
  it('picks the preferred language by primary subtag', () => {
    const tracks = [{ lang: 'en' }, { lang: 'es' }]
    expect(pickAudioIndex(tracks, 'es')).toBe(1)
    expect(pickAudioIndex(tracks, 'es-MX')).toBe(1)
    expect(pickAudioIndex(tracks, 'fr')).toBe(-1)
    expect(pickAudioIndex(tracks, null)).toBe(-1)
  })
  it('labels tracks by name, then language, then number', () => {
    expect(audioTrackLabel({ name: 'Español', lang: 'es' }, 1)).toBe('Español')
    expect(audioTrackLabel({ lang: 'es' }, 1)).toBe('es')
    expect(audioTrackLabel({}, 1)).toBe('Audio 2')
  })
  it('round-trips prefs and survives broken storage', () => {
    const s = memStorage()
    expect(loadTrackPrefs(s)).toEqual({ audioLang: null, captions: null })
    saveTrackPrefs({ audioLang: 'es', captions: true }, s)
    expect(loadTrackPrefs(s)).toEqual({ audioLang: 'es', captions: true })
    s.setItem('bowtie.trackPrefs', '{bad json')
    expect(loadTrackPrefs(s)).toEqual({ audioLang: null, captions: null })
    const throwing = { getItem: () => { throw new Error('denied') }, setItem: () => { throw new Error('denied') } } as unknown as Storage
    expect(loadTrackPrefs(throwing)).toEqual({ audioLang: null, captions: null })
    expect(() => saveTrackPrefs({ audioLang: 'en', captions: false }, throwing)).not.toThrow()
  })
  it('finds and toggles only the in-video caption tracks', () => {
    const cc = { kind: 'captions', mode: 'hidden' }
    const vtt = { kind: 'subtitles', mode: 'disabled' }
    const meta = { kind: 'metadata', mode: 'hidden' }
    const list = [vtt, cc, meta]
    expect(inbandCaptionTracks(list)).toEqual([cc])
    expect(setInbandCaptions(list, true)).toBe(1)
    expect(cc.mode).toBe('showing')
    expect(setInbandCaptions(list, false)).toBe(1)
    expect(cc.mode).toBe('disabled')
    expect(vtt.mode).toBe('disabled')
    expect(meta.mode).toBe('hidden')
    expect(setInbandCaptions([vtt, meta], true)).toBe(0)
    expect(vtt.mode).toBe('disabled')
  })
})

import Hls from 'hls.js'
import { useEffect, useRef, useState, type MouseEvent as ReactMouseEvent } from 'react'
import { ApiError } from '../api/client'
import { CANT_PLAY_HERE, STREAM_STOPPED } from '../api/errorText'
import { useAuth } from '../auth/AuthContext'
import { canPlayNativeHls, detectCaps } from '../player/caps'
import { isParentalBlock, startErrorFrom, type StartError } from '../player/errorModel'
import { RECONNECTING, createRecoveryPolicy, type FailureKind } from '../player/recoveryModel'
import { createHeartbeatController } from '../player/seekModel'
import { bestEffortDelete, streamTokenFromPlaylist } from '../player/sessionStop'
import { startingText, useSlowStart } from '../player/startingNote'
import type { Tile } from './multiviewModel'
import styles from './Multiview.module.css'

type Props = {
  tile: Tile
  /** Position (0-based); keys 1–4 pick tiles by position. */
  index: number
  audio: boolean
  programTitle?: string
  onAudio: () => void
  onChange: () => void
  onRemove: () => void
}

type WebkitVideo = HTMLVideoElement & { webkitEnterFullscreen?: () => void }

const PLAYBACK_FAILED: StartError = {
  message: 'The picture stopped playing. Try again.',
  tunerBusy: false,
  retry: true,
}

/** One live channel: its own viewer, heartbeat and hls.js instance. */
export function MultiviewTile({ tile, index, audio, programTitle, onAudio, onChange, onRemove }: Props) {
  const { client } = useAuth()
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const videoRef = useRef<HTMLVideoElement | null>(null)
  const audioRef = useRef(audio)
  audioRef.current = audio
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<StartError | null>(null)
  /** The browser refused to play this tile with sound until a tap. */
  const [soundBlocked, setSoundBlocked] = useState(false)
  const [epoch, setEpoch] = useState(0)
  /** Automatic recovery budget; kept across the sessions it opens. */
  const recoveryRef = useRef(createRecoveryPolicy())
  /** An automatic restart is opening a new session. */
  const [reconnecting, setReconnecting] = useState(false)

  const { channelId } = tile.channel
  const { profile } = tile
  const slowStart = useSlowStart(loading && !error, `${channelId}|${profile}|${epoch}`)

  useEffect(() => {
    let cancelled = false
    let released = false
    let viewerId: string | null = null
    let playlistUrl: string | null = null
    let hls: Hls | null = null
    const heartbeatSend = () => {
      const token = playlistUrl ? streamTokenFromPlaylist(playlistUrl) : null
      if (!viewerId || !token) return
      const id = viewerId
      void client.heartbeat(viewerId, token).catch((err: unknown) => {
        if (cancelled || viewerId !== id) return
        if (isParentalBlock(err)) {
          viewerId = null
          release()
          setError(startErrorFrom(err))
        } else if (err instanceof ApiError && err.status === 404) {
          // The server no longer knows this viewer (reaped while the page
          // slept, or a server restart): open a new one.
          viewerId = null
          fail('other', STREAM_STOPPED)
        }
      })
    }
    const heartbeat = createHeartbeatController({ send: () => heartbeatSend() })

    let attached = false
    // Stops the viewer (keepalive, so it survives navigation and tab close).
    // Safe to call again: a session that resolves after cleanup is stopped too.
    const release = () => {
      released = true
      heartbeat.stop()
      if (hls) {
        hls.destroy()
        hls = null
      }
      // Only reset the element if this run attached to it: a later run (a
      // new channel, or StrictMode's remount) may own it by now.
      const video = videoRef.current
      if (video && attached) {
        attached = false
        video.onerror = null
        video.onplaying = null
        video.removeAttribute('src')
        video.load()
      }
      if (viewerId) {
        const token = playlistUrl ? streamTokenFromPlaylist(playlistUrl) : null
        bestEffortDelete(viewerId, localStorage.getItem('bowtie.accessToken'), token)
        viewerId = null
      }
    }

    // A playback error: recover by itself first, and only show the error (and
    // let go of the tuner) once that fails.
    const fail = (kind: FailureKind, message: string) => {
      if (cancelled) return
      const action = recoveryRef.current.next(kind, Date.now())
      if (action === 'reload' && hls && hls.levels.length > 0) {
        hls.startLoad()
        return
      }
      if (action === 'recoverMedia' && hls) {
        hls.recoverMediaError()
        return
      }
      release()
      if (action === 'giveUp') {
        setReconnecting(false)
        setError({ ...PLAYBACK_FAILED, message })
      } else {
        setReconnecting(true)
        setEpoch((n) => n + 1)
      }
    }

    const play = (video: HTMLVideoElement) => {
      video.muted = !audioRef.current
      void video.play().catch(() => {
        if (cancelled || video.muted) return
        // Autoplay with sound refused: play muted until the tile is tapped.
        video.muted = true
        setSoundBlocked(true)
        void video.play().catch(() => {})
      })
    }

    const attach = (url: string) => {
      const video = videoRef.current
      if (!video) return
      attached = true
      if (Hls.isSupported()) {
        hls = new Hls({ enableWorker: true, lowLatencyMode: false })
        hls.loadSource(url)
        hls.attachMedia(video)
        hls.on(Hls.Events.MANIFEST_PARSED, () => play(video))
        hls.on(Hls.Events.ERROR, (_e, data) => {
          if (!data.fatal || cancelled) return
          console.warn('Playback error:', data.type, data.details, data.error)
          if (data.type === Hls.ErrorTypes.NETWORK_ERROR) fail('network', STREAM_STOPPED)
          else if (data.type === Hls.ErrorTypes.MEDIA_ERROR) fail('media', PLAYBACK_FAILED.message)
          else fail('other', PLAYBACK_FAILED.message)
        })
        hls.on(Hls.Events.FRAG_BUFFERED, () => setReconnecting(false))
        video.onplaying = () => recoveryRef.current.healthy(Date.now())
      } else if (canPlayNativeHls()) {
        video.onerror = () => fail('other', STREAM_STOPPED)
        video.onplaying = () => {
          setReconnecting(false)
          recoveryRef.current.healthy(Date.now())
        }
        video.src = url
        play(video)
      } else {
        release()
        setError({ ...PLAYBACK_FAILED, message: CANT_PLAY_HERE })
      }
    }

    setLoading(true)
    setError(null)
    client.createSession(channelId, detectCaps(profile)).then(
      (res) => {
        viewerId = res.viewerId
        playlistUrl = res.playlistUrl
        // Unmounted or the page is unloading: stop it straight away.
        if (cancelled || released) {
          release()
          return
        }
        setLoading(false)
        recoveryRef.current.sessionStarted()
        attach(res.playlistUrl)
        if (!released) heartbeat.start()
      },
      (err: unknown) => {
        if (cancelled) return
        setLoading(false)
        setReconnecting(false)
        setError(startErrorFrom(err))
      },
    )

    const onVis = () => {
      heartbeat.handleVisibilityChange(document.visibilityState)
      // Back on the page: check the viewer is still there now, not 15 s later.
      if (document.visibilityState === 'visible' && heartbeat.isRunning()) heartbeatSend()
    }
    // Back from the back/forward cache after pagehide stopped the viewer: start again.
    const onShow = (e: PageTransitionEvent) => {
      if (e.persisted && released && !cancelled) setEpoch((n) => n + 1)
    }
    document.addEventListener('visibilitychange', onVis)
    window.addEventListener('pagehide', release)
    window.addEventListener('beforeunload', release)
    window.addEventListener('pageshow', onShow)
    return () => {
      cancelled = true
      document.removeEventListener('visibilitychange', onVis)
      window.removeEventListener('pageshow', onShow)
      window.removeEventListener('pagehide', release)
      window.removeEventListener('beforeunload', release)
      release()
    }
  }, [client, channelId, profile, epoch])

  useEffect(() => {
    const video = videoRef.current
    if (!video) return
    if (!audio) {
      video.muted = true
      setSoundBlocked(false)
      return
    }
    video.muted = false
    if (video.paused && !video.currentSrc) return
    void video.play().catch(() => {
      video.muted = true
      setSoundBlocked(true)
      void video.play().catch(() => {})
    })
  }, [audio])

  const takeAudio = () => {
    onAudio()
    const video = videoRef.current
    if (video && (soundBlocked || !audio)) {
      video.muted = false
      setSoundBlocked(false)
      void video.play().catch(() => {})
    }
  }

  const stop = (e: ReactMouseEvent) => e.stopPropagation()

  const toggleFullscreen = (e: ReactMouseEvent) => {
    e.stopPropagation()
    takeAudio()
    if (document.fullscreenElement) {
      void document.exitFullscreen?.()
      return
    }
    const wrap = wrapRef.current
    if (wrap?.requestFullscreen) {
      void wrap.requestFullscreen().catch(() => {})
    } else {
      ;(videoRef.current as WebkitVideo | null)?.webkitEnterFullscreen?.()
    }
  }

  const { guideNumber, name } = tile.channel
  const label = `Tile ${index + 1}: channel ${guideNumber} ${name}`

  return (
    <div
      ref={wrapRef}
      className={`${styles.tile}${audio ? ` ${styles.tileAudio}` : ''}`}
      onClick={takeAudio}
      role="group"
      aria-label={audio ? `${label}, playing sound` : label}
    >
      <video ref={videoRef} className={styles.video} playsInline autoPlay muted />

      {(loading || reconnecting) && !error ? (
        <div className={styles.tileStatus}>{reconnecting ? RECONNECTING : startingText(slowStart)}</div>
      ) : null}

      {error ? (
        <div className={styles.tileError} role="alert">
          <p className={styles.tileErrorMsg}>{error.message}</p>
          <div className={styles.tileErrorActions} onClick={stop}>
            {error.retry ? (
              <button
                type="button"
                className={`${styles.btn} ${styles.btnPrimary}`}
                onClick={() => {
                  recoveryRef.current.reset()
                  setEpoch((n) => n + 1)
                }}
              >
                Try again
              </button>
            ) : null}
            <button type="button" className={styles.btn} onClick={onChange}>
              Change channel
            </button>
            <button type="button" className={styles.btn} onClick={onRemove}>
              Remove
            </button>
          </div>
        </div>
      ) : null}

      <div className={styles.tileTop}>
        <span className={styles.tileIndex} aria-hidden>
          {index + 1}
        </span>
        <span className={styles.tileNum}>{guideNumber}</span>
        <span className={styles.tileMeta}>
          <span className={styles.tileName}>{name}</span>
          {programTitle ? <span className={styles.tileProgram}>{programTitle}</span> : null}
        </span>
        {audio ? (
          <span className={styles.soundBadge}>{soundBlocked ? 'Tap for sound' : 'Sound'}</span>
        ) : null}
      </div>

      <div className={styles.tileControls} onClick={stop}>
        <button
          type="button"
          className={`${styles.ctl}${audio ? ` ${styles.ctlOn}` : ''}`}
          onClick={takeAudio}
          aria-pressed={audio}
          aria-label={`Sound from channel ${guideNumber}`}
          title={`Sound (${index + 1})`}
        >
          Sound
        </button>
        <button
          type="button"
          className={styles.ctl}
          onClick={onChange}
          aria-label={`Change channel ${guideNumber}`}
        >
          Change
        </button>
        <button
          type="button"
          className={styles.ctl}
          onClick={toggleFullscreen}
          aria-label={`Full screen channel ${guideNumber}`}
        >
          Full screen
        </button>
        <button
          type="button"
          className={styles.ctl}
          onClick={onRemove}
          aria-label={`Remove channel ${guideNumber}`}
        >
          Remove
        </button>
      </div>
    </div>
  )
}

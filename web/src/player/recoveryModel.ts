/**
 * Automatic recovery after a playback error, so a hiccup doesn't end on an
 * error screen that keeps a tuner held.
 *
 * Each failure gets, in order: one in-place recovery of its kind (reload the
 * playlist for a network error, re-init the decoder for a media error), then
 * up to MAX_RESTARTS fresh server sessions. Only after that is the error
 * shown, and the player then lets go of its session. RECOVERY_RESET_MS of
 * healthy playback (the picture playing, see `healthy`) refills the budget,
 * so a stream that hiccups once an hour recovers every time, while a channel
 * that never plays reaches the error after MAX_RESTARTS however slow each
 * attempt is.
 */

export type FailureKind = 'network' | 'media' | 'other'

/**
 * reload: hls.startLoad() on the same session. recoverMedia:
 * hls.recoverMediaError(). restart: stop this viewer and open a new one.
 * giveUp: show the error and stop the viewer.
 */
export type RecoveryAction = 'reload' | 'recoverMedia' | 'restart' | 'giveUp'

export const MAX_RESTARTS = 2
export const RECOVERY_RESET_MS = 60_000

export type RecoveryPolicy = {
  /** What to do about a failure at `now` (ms). */
  next: (kind: FailureKind, now: number) => RecoveryAction
  /** A new session started: in-place recovery may be tried again on it. */
  sessionStarted: () => void
  /** The picture is playing at `now` (ms); call it whenever playback is seen playing. */
  healthy: (now: number) => void
  /** Start over (the viewer pressed Try again, or changed channel/quality). */
  reset: () => void
}

export function createRecoveryPolicy(opts?: {
  maxRestarts?: number
  resetMs?: number
  /** Whether in-place recovery is possible (false for native HLS). */
  inPlace?: boolean
}): RecoveryPolicy {
  const maxRestarts = opts?.maxRestarts ?? MAX_RESTARTS
  const resetMs = opts?.resetMs ?? RECOVERY_RESET_MS
  const inPlace = opts?.inPlace ?? true
  let restarts = 0
  let tried = { network: false, media: false }
  // When playback was first seen playing since the last failure.
  let healthySince: number | null = null

  const reset = () => {
    restarts = 0
    tried = { network: false, media: false }
    healthySince = null
  }

  return {
    next(kind, now) {
      if (healthySince != null && now - healthySince >= resetMs) reset()
      healthySince = null
      if (inPlace && kind === 'network' && !tried.network) {
        tried.network = true
        return 'reload'
      }
      if (inPlace && kind === 'media' && !tried.media) {
        tried.media = true
        return 'recoverMedia'
      }
      if (restarts < maxRestarts) {
        restarts++
        return 'restart'
      }
      return 'giveUp'
    },
    sessionStarted() {
      tried = { network: false, media: false }
    },
    healthy(now) {
      if (healthySince == null) healthySince = now
    },
    reset,
  }
}

/** Status line while an automatic recovery runs. */
export const RECONNECTING = 'Reconnecting…'

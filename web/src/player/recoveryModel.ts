/**
 * Automatic recovery after a playback error, so a hiccup doesn't end on an
 * error screen that keeps a tuner held.
 *
 * Each failure gets, in order: one in-place recovery of its kind (reload the
 * playlist for a network error, re-init the decoder for a media error), then
 * up to MAX_RESTARTS fresh server sessions. Only after that is the error
 * shown, and the player then lets go of its session. A quiet spell of
 * RECOVERY_RESET_MS (no failures) refills the budget, so a stream that
 * hiccups once an hour recovers every time.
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
  let lastFailure: number | null = null

  const reset = () => {
    restarts = 0
    tried = { network: false, media: false }
    lastFailure = null
  }

  return {
    next(kind, now) {
      if (lastFailure != null && now - lastFailure >= resetMs) reset()
      lastFailure = now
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
    reset,
  }
}

/** Status line while an automatic recovery runs. */
export const RECONNECTING = 'Reconnecting…'

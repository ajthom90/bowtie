/**
 * "Still watching?": a live player nobody is using lets its tuner go.
 *
 * - Paused for PAUSED_PROMPT_MS with no input → ask.
 * - Playing for PLAYING_PROMPT_MS with no input → ask.
 * - No answer within PROMPT_GRACE_MS → stop the stream and free the tuner.
 *
 * Any input (or "Keep watching") counts as activity and starts the clock over.
 * The same numbers are used by every Bowtie app.
 */

export const PAUSED_PROMPT_MS = 15 * 60_000
export const PLAYING_PROMPT_MS = 4 * 60 * 60_000
export const PROMPT_GRACE_MS = 60_000

export type IdleState =
  | { kind: 'active' }
  /** Show "Still watching?"; stop at `stopAt` (ms) unless answered. */
  | { kind: 'prompt'; stopAt: number }
  | { kind: 'stop' }

export type IdleInput = {
  now: number
  /** Last user input (ms). */
  lastActivity: number
  /** When playback was paused (ms), or null while playing. */
  pausedSince: number | null
}

/** When the prompt appears for this input (ms). */
export function idlePromptAt({ lastActivity, pausedSince }: Omit<IdleInput, 'now'>): number {
  if (pausedSince != null) return Math.max(pausedSince, lastActivity) + PAUSED_PROMPT_MS
  return lastActivity + PLAYING_PROMPT_MS
}

export function idleState(input: IdleInput): IdleState {
  const promptAt = idlePromptAt(input)
  if (input.now < promptAt) return { kind: 'active' }
  const stopAt = promptAt + PROMPT_GRACE_MS
  if (input.now < stopAt) return { kind: 'prompt', stopAt }
  return { kind: 'stop' }
}

/** Countdown copy for the prompt. */
export function idlePromptText(state: IdleState, now: number): string {
  if (state.kind !== 'prompt') return ''
  const s = Math.max(0, Math.ceil((state.stopAt - now) / 1000))
  return `Stopping in ${s} s to free the tuner.`
}

export const IDLE_PROMPT_TITLE = 'Still watching?'
export const IDLE_STOPPED =
  'Playback stopped because nobody seemed to be watching, so the tuner is free for others.'

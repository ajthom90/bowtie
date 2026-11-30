import type { RecordingDownload } from '../api/client'

/** How often to ask again while the server prepares the file. */
export const DOWNLOAD_POLL_MS = 1500

export type ReadyDownload = Extract<RecordingDownload, { state: 'ready' }>

/**
 * Asks the server to prepare a recording's MP4 until it is ready, reporting
 * progress (0..1). Rejects with the server's reason when preparing fails, and
 * with an AbortError when `signal` aborts.
 */
export async function prepareDownload(
  prepare: () => Promise<RecordingDownload>,
  onProgress: (progress: number) => void,
  signal: AbortSignal,
  sleep: (ms: number) => Promise<void> = (ms) => new Promise((r) => setTimeout(r, ms)),
): Promise<ReadyDownload> {
  for (;;) {
    if (signal.aborted) throw new DOMException('Download cancelled', 'AbortError')
    const d = await prepare()
    if (signal.aborted) throw new DOMException('Download cancelled', 'AbortError')
    if (d.state === 'ready') return d
    if (d.state === 'failed') throw new Error(d.error || 'Preparing the download failed. Try again.')
    onProgress(Math.min(Math.max(d.progress ?? 0, 0), 1))
    await sleep(DOWNLOAD_POLL_MS)
  }
}

/** Button text while preparing: "Preparing 42%". */
export function preparingLabel(progress: number): string {
  const pct = Math.floor(Math.min(Math.max(progress, 0), 1) * 100)
  return pct > 0 ? `Preparing ${pct}%` : 'Preparing…'
}

/** Starts the browser's own download of a ready file. */
export function saveFile(url: string, fileName: string, doc: Document = document): void {
  const a = doc.createElement('a')
  a.href = url
  a.download = fileName
  a.rel = 'noopener'
  a.style.display = 'none'
  doc.body.appendChild(a)
  a.click()
  a.remove()
}

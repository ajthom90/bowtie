import { describe, expect, it, vi } from 'vitest'
import type { RecordingDownload } from '../api/client'
import { prepareDownload, preparingLabel, saveFile } from './downloadModel'

const ready: RecordingDownload = {
  state: 'ready',
  quality: 'original',
  url: '/api/v1/recordings/7/download/original.mp4?token=t',
  sizeBytes: 10,
  fileName: 'Show (2026-11-28).mp4',
  durationSec: 60,
  positionSec: 0,
}

function sequence(...answers: RecordingDownload[]) {
  let i = 0
  return vi.fn(async () => answers[Math.min(i++, answers.length - 1)])
}

describe('prepareDownload', () => {
  it('asks again until ready, reporting progress', async () => {
    const prepare = sequence(
      { state: 'preparing', quality: 'original', progress: 0 },
      { state: 'preparing', quality: 'original', progress: 0.5 },
      ready,
    )
    const progress: number[] = []
    const sleep = vi.fn(async () => {})
    const out = await prepareDownload(prepare, (p) => progress.push(p), new AbortController().signal, sleep)
    expect(out).toEqual(ready)
    expect(progress).toEqual([0, 0.5])
    expect(prepare).toHaveBeenCalledTimes(3)
    expect(sleep).toHaveBeenCalledTimes(2)
  })

  it("rejects with the server's reason on failure", async () => {
    const prepare = sequence({ state: 'failed', quality: 'original', error: 'preparing the download failed' })
    await expect(prepareDownload(prepare, () => {}, new AbortController().signal, async () => {})).rejects.toThrow(
      'preparing the download failed',
    )
  })

  it('stops when aborted', async () => {
    const ctl = new AbortController()
    const prepare = sequence({ state: 'preparing', quality: 'original', progress: 0.1 })
    const sleep = vi.fn(async () => ctl.abort())
    await expect(prepareDownload(prepare, () => {}, ctl.signal, sleep)).rejects.toMatchObject({ name: 'AbortError' })
    expect(prepare).toHaveBeenCalledTimes(1)
  })
})

describe('preparingLabel', () => {
  it('shows a percentage once there is one', () => {
    expect(preparingLabel(0)).toBe('Preparing…')
    expect(preparingLabel(0.427)).toBe('Preparing 42%')
    expect(preparingLabel(2)).toBe('Preparing 100%')
  })
})

describe('saveFile', () => {
  it('clicks a temporary download link', () => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    saveFile('/x.mp4?token=t', 'Show.mp4')
    expect(click).toHaveBeenCalledTimes(1)
    const a = click.mock.instances[0] as unknown as HTMLAnchorElement
    expect(a.getAttribute('href')).toBe('/x.mp4?token=t')
    expect(a.download).toBe('Show.mp4')
    expect(document.querySelector('a[download]')).toBeNull()
    click.mockRestore()
  })
})

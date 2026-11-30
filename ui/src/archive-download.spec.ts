import { afterEach, expect, it, vi } from 'vitest'
import { downloadArchive } from './archive-download'
afterEach(() => {vi.unstubAllGlobals();vi.restoreAllMocks();vi.useRealTimers();delete (window as Window & {showSaveFilePicker?:unknown}).showSaveFilePicker})
it('streams an archive to the selected file without buffering it', async () => {
  const chunks:Uint8Array[] = []
  const createWritable = vi.fn(async () => new WritableStream<Uint8Array>({write(chunk){chunks.push(chunk)}}))
  const picker = vi.fn(async () => ({createWritable}))
  Object.assign(window,{showSaveFilePicker:picker})
  const request = vi.fn(async () => new Response('data'))
  await downloadArchive(request,'photos.tar.zst')
  expect(picker).toHaveBeenCalledWith({suggestedName:'photos.tar.zst'})
  expect(picker.mock.invocationCallOrder[0]).toBeLessThan(request.mock.invocationCallOrder[0]!)
  expect(new TextDecoder().decode(chunks[0])).toBe('data')
})
it('does not request an archive after cancelling the file picker', async () => {
  Object.assign(window,{showSaveFilePicker:vi.fn().mockRejectedValue(new DOMException('Cancelled','AbortError'))})
  const request = vi.fn()
  await expect(downloadArchive(request,'photos.tar.gz')).rejects.toThrow('Cancelled')
  expect(request).not.toHaveBeenCalled()
})
it('downloads through a temporary object URL when streaming file access is unavailable', async () => {
  vi.useFakeTimers()
  const createObjectURL = vi.fn<(blob: Blob) => string>(() => 'blob:test')
  const revokeObjectURL = vi.fn()
  Object.assign(URL,{createObjectURL,revokeObjectURL})
  const click = vi.spyOn(HTMLAnchorElement.prototype,'click').mockImplementation(() => {})
  await downloadArchive(async () => new Response('data'),'photos.tar.bz2')
  expect(createObjectURL).toHaveBeenCalledOnce()
  expect(await createObjectURL.mock.calls[0]![0].text()).toBe('data')
  expect(click).toHaveBeenCalledOnce()
  expect(document.querySelector('a[download]')).toBeNull()
  await vi.advanceTimersByTimeAsync(60_000)
  expect(revokeObjectURL).toHaveBeenCalledWith('blob:test')
})

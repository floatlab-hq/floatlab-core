type FilePickerWindow = Window & { showSaveFilePicker?: (options: { suggestedName: string }) => Promise<{ createWritable(): Promise<WritableStream<Uint8Array>> }> }

export async function downloadArchive(request: () => Promise<Response>, filename: string): Promise<void> {
  const picker = (window as FilePickerWindow).showSaveFilePicker
  // Open the picker during the user gesture; requesting the archive can take time.
  const handle = picker ? await picker.call(window, { suggestedName: filename }) : undefined
  const response = await request()
  if (handle && response.body) {
    await response.body.pipeTo(await handle.createWritable())
    return
  }
  const url = URL.createObjectURL(await response.blob())
  const link = document.createElement('a')
  link.href = url; link.download = filename
  document.body.append(link); link.click(); link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

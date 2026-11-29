const storageUnits = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
const storageNumber = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })
export function formatStorage(bytes: number) {
  let unit = 0
  while (bytes >= 1024 && unit < storageUnits.length - 1) {
    bytes /= 1024
    unit++
  }
  return `${storageNumber.format(bytes)} ${storageUnits[unit]}`
}

export const MB = 1048576
export const GB = 1073741824

export function formatHours(seconds: number): string {
  const minutes = Math.floor(seconds / 60)
  return `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, '0')}`
}

export function formatGB(bytes: number): string {
  return (bytes / GB).toFixed(2)
}

export function mbToBytes(mb: number): number {
  return Math.round(mb * MB)
}

// Rounded to 6 decimals so a value saved from MB (and rounded to whole bytes)
// reads back as the number the user typed, e.g. 0.1 instead of 0.10000038.
export function bytesToMb(bytes: number): number {
  return Number((bytes / MB).toFixed(6))
}

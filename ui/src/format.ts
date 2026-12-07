export function percent(value: number | null): string {
  if (value === null) return '–'
  const rounded = Math.floor(value * 10000) / 100 // round down: 99.996% must not show as 100%
  return `${rounded.toFixed(rounded === 100 ? 0 : 2)}%`
}

export function ms(value: number | null): string {
  return value === null ? '–' : `${value} ms`
}

export function duration(seconds: number): string {
  const units: [string, number][] = [
    ['d', 86400],
    ['h', 3600],
    ['m', 60],
    ['s', 1],
  ]
  const parts: string[] = []
  let rest = Math.max(0, Math.round(seconds))
  for (const [name, size] of units) {
    const count = Math.floor(rest / size)
    rest -= count * size
    if (count > 0 || (parts.length === 0 && size === 1)) parts.push(`${count}${name}`)
    if (parts.length === 2) break
  }
  return parts.join(' ')
}

export function ago(iso: string | null, now = Date.now()): string {
  if (iso === null) return 'never'
  return `${duration((now - Date.parse(iso)) / 1000)} ago`
}

export function dateTime(iso: string | null): string {
  if (iso === null) return '–'
  return new Date(iso).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export function date(iso: string | null): string {
  if (iso === null) return '–'
  return new Date(iso).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
}

export function daysLeft(iso: string, now = Date.now()): number {
  return Math.trunc((Date.parse(iso) - now) / 86_400_000)
}

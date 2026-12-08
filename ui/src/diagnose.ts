import type { Heartbeat, Monitor, MonitorType } from './api'
import { duration } from './format'

export const typeNames: Record<MonitorType, string> = {
  http: 'Website',
  tcp: 'Port',
  ping: 'Device',
}

// Check messages come from Go's net and crypto packages. These are the ones a
// home lab sees most; each gets one plain sentence about the likely cause.
const hints: { match: RegExp; hint: (type: MonitorType) => string }[] = [
  {
    match: /no such host|no address for|server misbehaving/i,
    hint: () =>
      'We Up cannot find this name in DNS. In Docker, the container can use a different DNS server than your computer, ' +
      'and many routers block public names that point to a private IP. Use the IP address, or set dns: in docker-compose.yml.',
  },
  {
    match: /connection refused/i,
    hint: () => 'The machine answers, but nothing listens on this port. Check that the service runs and the port is correct.',
  },
  {
    match: /i\/o timeout|deadline exceeded|Client\.Timeout|no reply/i,
    hint: (type) =>
      type === 'ping'
        ? 'No reply before the timeout. The device is off, or it or a firewall ignores ping.'
        : 'No answer before the timeout. The machine is off, or a firewall drops the connection.',
  },
  {
    match: /no route to host|network is unreachable|host is down/i,
    hint: () => 'There is no network path to this address from where We Up runs. Check the IP address and the network of the container.',
  },
  {
    match: /x509|certificate|tls:/i,
    hint: () =>
      'The certificate is not valid. For a self-signed certificate, edit the monitor and turn on "Accept any certificate".',
  },
  {
    match: /operation not permitted|permission denied|socket: /i,
    hint: (type) =>
      type === 'ping'
        ? 'We Up is not allowed to send ping. In Docker, keep the sysctls line from docker-compose.yml.'
        : 'The system did not allow the connection.',
  },
  {
    match: /keyword .* not found/i,
    hint: () => 'The page loaded, but the text to look for is not on it. The page may show an error or a login screen.',
  },
]

export function hintFor(message: string, type: MonitorType): string | null {
  return hints.find((entry) => entry.match.test(message))?.hint(type) ?? null
}

export interface Condition {
  status: Monitor['status']
  title: string
}

function trailing(beats: Heartbeat[], status: Heartbeat['status']): Heartbeat[] {
  let start = beats.length
  while (start > 0 && beats[start - 1]!.status === status) start--
  return beats.slice(start)
}

export function failedChecks(monitor: Monitor, beats: Heartbeat[]): number {
  return Math.min(Math.max(trailing(beats, 'pending').length, 1), monitor.retries)
}

// A short title for the state of a monitor. "Pending" alone told the user
// nothing, so it is split into "waiting for the first check" and "failing".
export function condition(monitor: Monitor, beats: Heartbeat[], now = Date.now()): Condition {
  const status = monitor.status
  if (status === 'paused') return { status, title: 'Paused' }
  if (monitor.last_check_at === null) return { status, title: 'Waiting for first check' }
  if (status === 'up') return { status, title: 'Up' }
  if (status === 'pending') {
    return { status, title: `Failing: ${failedChecks(monitor, beats)} of ${monitor.retries + 1} checks` }
  }
  const since = trailing(beats, 'down')[0]?.time
  return { status, title: since ? `Down for ${duration((now - Date.parse(since)) / 1000)}` : 'Down' }
}

export function downSince(beats: Heartbeat[]): string | null {
  return trailing(beats, 'down')[0]?.time ?? null
}

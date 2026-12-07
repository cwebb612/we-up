import { reactive } from 'vue'
import { api, errorText, type Heartbeat, type Monitor } from './api'

const POLL_MS = 10_000
const HISTORY = 100

// Ask again for the last minute of heartbeats: a check that started before the
// previous poll can save its heartbeat with an earlier time after that poll.
const OVERLAP_MS = 60_000

export const live = reactive({
  monitors: [] as Monitor[],
  beats: {} as Record<number, Heartbeat[]>,
  loaded: false,
  error: '',
})

let newest = ''
let timer: ReturnType<typeof setInterval> | undefined

let queue: Promise<void> = Promise.resolve()
let pending = 0

export function refresh(): Promise<void> {
  pending++
  queue = queue.then(poll).finally(() => pending--)
  return queue
}

async function poll() {
  try {
    const since = newest ? new Date(Date.parse(newest) - OVERLAP_MS).toISOString() : undefined
    const [monitors, recent] = await Promise.all([api.monitors(), api.recentHeartbeats(since)])

    const beats: Record<number, Heartbeat[]> = {}
    for (const monitor of monitors) {
      const have = since ? (live.beats[monitor.id] ?? []) : []
      const last = have.at(-1)?.time ?? ''
      const added = (recent[monitor.id] ?? []).filter((beat) => beat.time > last)
      beats[monitor.id] = have.concat(added).slice(-HISTORY)
      for (const beat of added) if (beat.time > newest) newest = beat.time
    }
    live.monitors = monitors
    live.beats = beats
    live.loaded = true
    live.error = ''
  } catch (err) {
    live.error = errorText(err)
  }
}

export function startPolling() {
  stopPolling()
  newest = ''
  void refresh()
  timer = setInterval(() => pending === 0 && refresh(), POLL_MS)
}

export function stopPolling() {
  clearInterval(timer)
  timer = undefined
}

export function findMonitor(id: number): Monitor | undefined {
  return live.monitors.find((monitor) => monitor.id === id)
}

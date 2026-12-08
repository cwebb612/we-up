<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import type { MonitorStatus } from '../api'
import { percent } from '../format'
import { live } from '../live'
import HeartbeatBar from './HeartbeatBar.vue'

const statuses: MonitorStatus[] = ['up', 'down', 'pending', 'paused']
const listOrder: MonitorStatus[] = ['down', 'pending', 'up', 'paused']

const sortedMonitors = computed(() =>
  [...live.monitors].sort(
    (first, second) =>
      listOrder.indexOf(first.status) - listOrder.indexOf(second.status) || first.name.localeCompare(second.name),
  ),
)

const counts = computed(() => {
  const byStatus: Record<MonitorStatus, number> = { up: 0, down: 0, pending: 0, paused: 0 }
  for (const monitor of live.monitors) byStatus[monitor.status]++
  return byStatus
})
</script>

<template>
  <nav class="list card" aria-label="Monitors">
    <div class="head">
      <div class="counts">
        <span v-for="status in statuses" :key="status" :title="status"><span class="dot" :class="status" /> {{ counts[status] }}</span>
      </div>
      <RouterLink to="/monitors/new" class="btn primary">Add monitor</RouterLink>
    </div>

    <p v-if="live.error" class="error">{{ live.error }}</p>
    <p v-if="live.loaded && live.monitors.length === 0" class="muted">No monitors yet.</p>

    <RouterLink v-for="monitor in sortedMonitors" :key="monitor.id" :to="`/monitors/${monitor.id}`" class="item">
      <div class="row">
        <span class="dot" :class="monitor.status" :title="monitor.status" />
        <span class="name">{{ monitor.name }}</span>
        <span class="uptime muted" title="Uptime, last 24 h">{{ percent(monitor.uptime_24h) }}</span>
      </div>
      <HeartbeatBar :beats="live.beats[monitor.id] ?? []" />
    </RouterLink>
  </nav>
</template>

<style scoped>
.list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 12px;
}

.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 4px 4px 12px;
}

.counts {
  display: flex;
  gap: 12px;
  font-weight: 600;
}

.item {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px;
  border-radius: 8px;
  color: var(--text);
  text-decoration: none;
}
.item:hover { background: var(--bg); }
.item.router-link-active { background: var(--bg); outline: 1px solid var(--border); }

.row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.name {
  flex: 1;
  overflow: hidden;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}
</style>

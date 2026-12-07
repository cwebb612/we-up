<script setup lang="ts">
import type { Heartbeat } from '../api'
import { dateTime, ms } from '../format'

defineProps<{ beats: Heartbeat[] }>()
</script>

<template>
  <div class="beats" role="img" :aria-label="`Last ${beats.length} checks`">
    <span
      v-for="beat in beats"
      :key="beat.time"
      class="beat"
      :class="beat.status"
      :title="`${dateTime(beat.time)} · ${beat.status} · ${ms(beat.latency_ms)}${beat.message ? ' · ' + beat.message : ''}`"
    />
  </div>
</template>

<style scoped>
.beats {
  display: flex;
  justify-content: flex-end;
  gap: 2px;
  height: 22px;
  overflow: hidden;
}

.beat {
  flex: 0 0 5px;
  border-radius: 3px;
  background: var(--paused);
}
.beat.up { background: var(--up); }
.beat.down { background: var(--down); }
.beat.pending { background: var(--pending); }
</style>

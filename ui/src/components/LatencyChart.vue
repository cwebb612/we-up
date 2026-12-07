<script setup lang="ts">
import { computed } from 'vue'
import type { LatencyPoint } from '../api'
import { dateTime } from '../format'

const props = defineProps<{ points: LatencyPoint[]; from: number; to: number }>()

const WIDTH = 600
const HEIGHT = 160

const maxMs = computed(() => Math.max(1, ...props.points.map((point) => point.latency_ms)))

const line = computed(() =>
  props.points
    .map((point) => {
      const x = ((Date.parse(point.time) - props.from) / (props.to - props.from)) * WIDTH
      const y = HEIGHT - (point.latency_ms / maxMs.value) * (HEIGHT - 10)
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' '),
)
</script>

<template>
  <div class="chart">
    <point v-if="points.length === 0" class="muted empty">No latency data in this period.</point>
    <template v-else>
      <span class="label top">{{ maxMs }} ms</span>
      <svg :viewBox="`0 0 ${WIDTH} ${HEIGHT}`" preserveAspectRatio="none" role="img" aria-label="Latency chart">
        <polyline :points="line" fill="none" stroke="var(--up)" stroke-width="2" vector-effect="non-scaling-stroke" />
      </svg>
      <div class="axis muted">
        <span>{{ dateTime(new Date(from).toISOString()) }}</span>
        <span>now</span>
      </div>
    </template>
  </div>
</template>

<style scoped>
.chart {
  position: relative;
}

svg {
  display: block;
  width: 100%;
  height: 160px;
  border-bottom: 1px solid var(--border);
}

.label.top {
  position: absolute;
  top: 0;
  left: 0;
  font-size: 0.8rem;
  color: var(--text-muted);
}

.axis {
  display: flex;
  justify-content: space-between;
  font-size: 0.8rem;
}

.empty {
  padding: 40px 0;
  text-align: center;
}
</style>

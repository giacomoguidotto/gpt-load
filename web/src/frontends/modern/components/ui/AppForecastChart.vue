<script setup lang="ts">
import { computed, ref } from 'vue'

/**
 * A week-ahead forecast: one bar per hour for expected traffic, split into
 * what is served and what is not, over a strip showing how many accounts are
 * available that hour. Ticks mark the start of each day.
 */
const props = defineProps<{
  label: string
  points: readonly { at: number; demand: number; served: number; available: number }[]
  /** Accounts the pool has, to scale the availability strip. */
  accounts: number
  ticks: readonly { index: number; label: string }[]
  readout: (index: number) => string
  legend: { served: string; unserved: string; available: string }
}>()

const hovered = ref<number>()
const peak = computed(() => Math.max(1e-9, ...props.points.map((point) => point.demand)))
const width = computed(() => 100 / Math.max(props.points.length, 1))
const bars = computed(() =>
  props.points.map((point, index) => {
    const served = (Math.min(point.served, point.demand) / peak.value) * 100
    const unserved = (Math.max(point.demand - point.served, 0) / peak.value) * 100
    return { index, served, unserved }
  }),
)
function availabilityTone(available: number): string {
  if (available <= 0) return 'danger'
  if (available === 1 && props.accounts > 1) return 'warning'
  return 'success'
}
function availabilityOpacity(available: number): number {
  return available <= 0 ? 1 : 0.35 + 0.65 * Math.min(available / Math.max(props.accounts, 1), 1)
}
</script>

<template>
  <figure class="modern-forecast-chart" :aria-label="label">
    <div class="modern-forecast-chart__plot" @mouseleave="hovered = undefined">
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" role="img" :aria-label="label">
        <g
          v-for="bar in bars"
          :key="bar.index"
          class="modern-forecast-chart__bar"
          :class="{ 'is-dimmed': hovered !== undefined && hovered !== bar.index }"
          :style="{ '--i': bar.index }"
          @mouseenter="hovered = bar.index"
        >
          <rect
            class="modern-forecast-chart__hit"
            :x="bar.index * width"
            y="0"
            :width="width"
            height="100"
          />
          <rect
            class="tone-served"
            :x="bar.index * width + width * 0.12"
            :y="100 - bar.served"
            :width="width * 0.76"
            :height="bar.served"
          />
          <rect
            class="tone-unserved"
            :x="bar.index * width + width * 0.12"
            :y="100 - bar.served - bar.unserved"
            :width="width * 0.76"
            :height="bar.unserved"
          />
        </g>
        <line
          v-for="tick in ticks"
          :key="'tick-' + tick.index"
          class="modern-forecast-chart__tick"
          :x1="tick.index * width"
          :x2="tick.index * width"
          y1="0"
          y2="100"
        />
      </svg>
      <svg
        class="modern-forecast-chart__strip"
        viewBox="0 0 100 10"
        preserveAspectRatio="none"
        aria-hidden="true"
      >
        <rect
          v-for="(point, index) in points"
          :key="index"
          :class="`tone-${availabilityTone(point.available)}`"
          :x="index * width"
          y="0"
          :width="width + 0.02"
          height="10"
          :opacity="availabilityOpacity(point.available)"
          @mouseenter="hovered = index"
        />
      </svg>
      <div class="modern-forecast-chart__ticks" aria-hidden="true">
        <span
          v-for="tick in ticks"
          :key="tick.index"
          :style="{ '--x': (tick.index / Math.max(points.length, 1)) * 100 + '%' }"
          >{{ tick.label }}</span
        >
      </div>
    </div>
    <figcaption class="modern-forecast-chart__caption">
      <span class="modern-forecast-chart__readout">{{
        hovered !== undefined ? readout(hovered) : ''
      }}</span>
      <span class="modern-forecast-chart__key"><i class="tone-served" />{{ legend.served }}</span>
      <span class="modern-forecast-chart__key"
        ><i class="tone-unserved" />{{ legend.unserved }}</span
      >
      <span class="modern-forecast-chart__key"
        ><i class="tone-success" />{{ legend.available }}</span
      >
    </figcaption>
  </figure>
</template>

<style scoped>
.modern-forecast-chart {
  display: grid;
  gap: var(--modern-space-2);
  margin: 0;
}
.modern-forecast-chart__plot {
  display: grid;
  gap: var(--modern-space-1);
}
.modern-forecast-chart__plot > svg:first-child {
  width: 100%;
  height: var(--modern-chart-height);
  overflow: visible;
}
.modern-forecast-chart__strip {
  width: 100%;
  height: var(--modern-space-2);
  border-radius: var(--modern-radius-small);
}
.modern-forecast-chart__bar {
  transform-box: fill-box;
  transform-origin: bottom;
  animation: modern-forecast-chart-grow var(--modern-motion-slow) var(--modern-motion-ease-out) both;
  animation-delay: calc(var(--i, 0) * var(--modern-motion-stagger) / 12);
  transition: opacity var(--modern-motion-fast) var(--modern-motion-ease-out);
}
.modern-forecast-chart__bar.is-dimmed {
  opacity: var(--modern-dimmed-opacity);
}
.modern-forecast-chart__hit {
  fill: transparent;
}
.modern-forecast-chart__tick {
  stroke: var(--modern-border);
  stroke-width: var(--modern-line-width);
  vector-effect: non-scaling-stroke;
}
rect.tone-served,
i.tone-served {
  fill: var(--modern-info);
  background: var(--modern-info);
}
rect.tone-unserved,
i.tone-unserved {
  fill: var(--modern-status-danger);
  background: var(--modern-status-danger);
}
rect.tone-danger {
  fill: var(--modern-status-danger);
}
rect.tone-warning {
  fill: var(--modern-status-warning);
}
rect.tone-success,
i.tone-success {
  fill: var(--modern-status-success);
  background: var(--modern-status-success);
}
.modern-forecast-chart__ticks {
  position: relative;
  height: var(--modern-control-xxs);
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
}
.modern-forecast-chart__ticks span {
  position: absolute;
  left: var(--x);
  white-space: nowrap;
}
.modern-forecast-chart__caption {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--modern-space-3);
  min-height: var(--modern-control-xxs);
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
}
.modern-forecast-chart__readout {
  margin-right: auto;
  color: var(--modern-text);
  font-variant-numeric: tabular-nums;
}
.modern-forecast-chart__key {
  display: inline-flex;
  align-items: center;
  gap: var(--modern-space-1);
}
.modern-forecast-chart__key i {
  width: var(--modern-space-2);
  height: var(--modern-space-2);
  border-radius: var(--modern-radius-small);
}
@keyframes modern-forecast-chart-grow {
  from {
    transform: scaleY(0);
  }
}
</style>

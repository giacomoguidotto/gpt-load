<script setup lang="ts">
import { ArrowUpRight, UserRound } from '@lucide/vue'
import { computed, nextTick, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'

import {
  AppBadge,
  AppChannelIcon,
  AppForecastChart,
  AppIcon,
  AppPressable,
  AppTooltip,
} from '@modern/components/ui'
import { dateFormatter } from '@modern/components/ui/intl-formatters'
import { useAccessMapFormat } from './access-map-format'
import { accountName, type MapAccount, type MapPool, type MapUser } from './access-map-model'

const props = defineProps<{
  pool: MapPool
  accounts: MapAccount[]
  users: MapUser[]
  highlight?: string
  readOnly?: boolean
}>()
const emit = defineEmits<{ selectUser: [id: number]; selectAccount: [key: string] }>()
const { t, locale } = useI18n()
const format = useAccessMapFormat()

// The scheduler tries the highest priority first, then the heaviest weight.
const ordered = computed(() =>
  [...props.accounts].sort(
    (a, b) =>
      b.source.credential.priority - a.source.credential.priority ||
      b.source.credential.weight - a.source.credential.weight ||
      a.id - b.id,
  ),
)
const forecast = computed(() => props.pool.forecast)
const week = 7 * 24 * 60 * 60

// How much traffic the week leaves unserved, and how many more accounts of
// the kind the pool already has would cover it.
const shortfall = computed(() => {
  const points = forecast.value?.timeline ?? []
  const short = points.filter(
    (point) => point.demandUSD > 0 && point.demandUSD - point.servedUSD > point.demandUSD * 0.02,
  )
  const unserved = short.reduce((sum, point) => sum + point.demandUSD - point.servedUSD, 0)
  if (!short.length || unserved < 1) return null
  const capacities = props.accounts
    .map((account) => {
      const weekly = account.windows
        .filter((window) => window.quota.scope === 'account' && window.quota.windowSeconds)
        .map((window) => {
          const calibration = account.projection?.windows.find(
            (item) => item.windowId === window.quota.id,
          )
          if (!calibration || calibration.bpPerUSD <= 0) return Infinity
          return (10_000 / calibration.bpPerUSD) * (week / window.quota.windowSeconds!)
        })
      return weekly.length ? Math.min(...weekly) : Infinity
    })
    .filter(Number.isFinite)
    .sort((a, b) => a - b)
  const typical = capacities.length ? capacities[Math.floor(capacities.length / 2)]! : 0
  return {
    hours: short.length,
    cost: unserved,
    accounts: typical > 0 ? Math.ceil(unserved / typical) : 0,
  }
})
const status = computed(() => {
  const value = forecast.value
  const runway = props.pool.runway
  if (!value) return format.runwayText(runway)
  switch (value.status) {
    case 'lasts':
      return t('accessMap.forecast.lasts')
    case 'runs_out':
      return value.outageEnd
        ? t('accessMap.forecast.runsShortUntil', {
            time: format.duration(value.outageStart!),
            when: format.when(value.outageStart!),
            back: format.duration(value.outageEnd),
          })
        : t('accessMap.forecast.runsShort', {
            time: format.duration(value.outageStart!),
            when: format.when(value.outageStart!),
          })
    case 'out':
      return value.outageEnd
        ? t('accessMap.forecast.outUntil', { time: format.duration(value.outageEnd) })
        : t('accessMap.forecast.outWeek')
    case 'unmetered':
      return t('accessMap.forecast.unmetered')
    case 'offline':
      return t('accessMap.forecast.offline')
    default:
      return format.runwayText(runway)
  }
})
const basis = computed(() => {
  const value = forecast.value
  if (!value || value.pattern === 'none') return t('accessMap.forecast.noHistory')
  const days = Math.max(1, Math.round(value.historyHours / 24))
  return t(`accessMap.forecast.pattern.${value.pattern}`, { days }, days)
})
const trend = computed(() => {
  const scale = forecast.value?.trendScale ?? 1
  if (Math.abs(scale - 1) < 0.05) return ''
  return t(scale > 1 ? 'accessMap.forecast.busier' : 'accessMap.forecast.quieter', {
    percent: format.percent(Math.abs(scale - 1) * 100),
  })
})
const timeline = computed(() =>
  (forecast.value?.timeline ?? []).map((point) => ({
    at: point.at,
    demand: point.demandUSD,
    served: point.servedUSD,
    available: point.available,
  })),
)
const ticks = computed(() => {
  const weekday = dateFormatter(locale.value, { weekday: 'short' })
  return timeline.value
    .map((point, index) => ({ index, date: new Date(point.at) }))
    .filter(({ date, index }) => index > 0 && date.getHours() === 0)
    .map(({ index, date }) => ({ index, label: weekday.format(date) }))
})
function readout(index: number): string {
  const point = timeline.value[index]
  if (!point) return ''
  const parts = [
    format.when(point.at),
    t('accessMap.forecast.expected', { cost: format.usd(point.demand) }),
    t('accessMap.forecast.available', { count: point.available }, point.available),
  ]
  if (point.demand - point.served > point.demand * 0.02 && point.demand > 0) {
    parts.push(
      t('accessMap.forecast.unservedCost', { cost: format.usd(point.demand - point.served) }),
    )
  }
  return parts.join(' · ')
}

function windowCapacity(account: MapAccount, windowId: string): string {
  const calibration = account.projection?.windows.find((window) => window.windowId === windowId)
  if (!calibration || calibration.bpPerUSD <= 0) return ''
  const text = t('accessMap.account.capacity', { cost: format.usd(10_000 / calibration.bpPerUSD) })
  return calibration.source === 'peers' ? `${text} · ${t('accessMap.account.estimated')}` : text
}
function outlook(account: MapAccount): string {
  const projection = account.projection
  if (!projection || !account.serving) return ''
  if (projection.exhaustsAt === null) return t('accessMap.account.coveredWeek')
  return projection.returnsAt && projection.returnsAt > projection.exhaustsAt
    ? t('accessMap.account.outThenBack', {
        out: format.duration(projection.exhaustsAt),
        back: format.duration(projection.returnsAt),
      })
    : t('accessMap.account.outIn', { out: format.duration(projection.exhaustsAt) })
}

watch(
  () => props.highlight,
  async (key) => {
    if (!key) return
    await nextTick()
    document
      .querySelector(`[data-account="${CSS.escape(key)}"]`)
      ?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  },
  { immediate: true },
)
</script>

<template>
  <article class="modern-map-pool" :data-pool="pool.id">
    <header class="modern-map-pool-head">
      <AppChannelIcon
        :icon="pool.group.channelIcon"
        :mark="pool.group.channelMark"
        :name="pool.group.channelName"
        size="md"
        surface
      />
      <span class="modern-map-pool-title">
        <strong>{{ pool.group.name }}</strong>
        <span>{{ pool.group.channelName }}</span>
      </span>
      <AppBadge v-if="!pool.group.enabled" tone="neutral" size="xs">{{
        t('accessMap.pool.paused')
      }}</AppBadge>
      <RouterLink v-if="!readOnly" class="modern-map-pool-open" :to="`/groups/${pool.id}`"
        >{{ t('accessMap.pool.open') }}<AppIcon :icon="ArrowUpRight" size="xs"
      /></RouterLink>
    </header>

    <p class="modern-map-pool-status" :class="`tone-${format.runwayTone(pool.runway)}`">
      {{ status }}
    </p>
    <p v-if="shortfall" class="modern-map-pool-shortfall">
      {{
        t('accessMap.forecast.shortfall', {
          cost: format.usd(shortfall.cost),
          hours: shortfall.hours,
        })
      }}
      <strong v-if="shortfall.accounts">{{
        t('accessMap.forecast.moreAccounts', { count: shortfall.accounts }, shortfall.accounts)
      }}</strong>
    </p>

    <dl class="modern-map-pool-stats">
      <div>
        <dt>{{ t('accessMap.pool.availableNow') }}</dt>
        <dd>
          {{ pool.available }}<small>/{{ pool.accountKeys.length }}</small>
        </dd>
      </div>
      <div v-if="forecast">
        <dt>{{ t('accessMap.forecast.demand') }}</dt>
        <dd>
          {{ format.usd(forecast.demandUSDPerHour)
          }}<small>{{ t('accessMap.forecast.perHour') }}</small>
        </dd>
      </div>
      <div v-if="forecast">
        <dt>{{ t('accessMap.forecast.basis') }}</dt>
        <dd class="modern-map-pool-basis">
          {{ basis }}<small v-if="trend"> · {{ trend }}</small>
        </dd>
      </div>
    </dl>

    <AppForecastChart
      v-if="timeline.length && forecast?.status !== 'unmetered'"
      :label="t('accessMap.forecast.chart', { name: pool.group.name })"
      :points="timeline"
      :accounts="pool.accountKeys.length"
      :ticks="ticks"
      :readout="readout"
      :legend="{
        served: t('accessMap.forecast.legendServed'),
        unserved: t('accessMap.forecast.legendUnserved'),
        available: t('accessMap.forecast.legendAvailable'),
      }"
    />

    <div v-if="!readOnly" class="modern-map-pool-users">
      <span class="modern-map-muted">{{ t('accessMap.pool.whoCanUse') }}</span>
      <span v-if="!users.length" class="modern-map-muted">{{ t('accessMap.pool.nobody') }}</span>
      <AppPressable
        v-for="user in users"
        :key="user.id"
        class="modern-map-user-chip"
        @click="emit('selectUser', user.id)"
      >
        <AppIcon :icon="UserRound" size="xs" />{{ user.key.name }}
      </AppPressable>
    </div>

    <div class="modern-map-accounts" role="table" :aria-label="t('accessMap.columns.accounts')">
      <div class="modern-map-accounts-row modern-map-accounts-head" role="row">
        <span role="columnheader">{{ t('accessMap.table.account') }}</span>
        <span role="columnheader">{{ t('accessMap.table.priority') }}</span>
        <span role="columnheader">{{ t('accessMap.table.quota') }}</span>
        <span role="columnheader">{{ t('accessMap.table.share') }}</span>
        <span role="columnheader">{{ t('accessMap.table.outlook') }}</span>
      </div>
      <AppPressable
        v-for="(account, index) in ordered"
        :key="account.key"
        class="modern-map-accounts-row"
        :class="{ 'is-highlighted': highlight === account.key, 'is-idle': !account.serving }"
        :style="{ '--i': index }"
        :data-account="account.key"
        role="row"
        @click="emit('selectAccount', account.key)"
      >
        <span class="modern-map-account-name" role="cell">
          <span class="modern-map-dot" :class="`tone-${format.runwayTone(account.runway)}`" />
          <strong>{{ accountName(account) }}</strong>
          <AppBadge
            v-if="account.source.credential.observation?.plan"
            tone="brand"
            variant="outline"
            size="xs"
            >{{ account.source.credential.observation.plan }}</AppBadge
          >
        </span>
        <span class="modern-map-num" role="cell">{{ account.source.credential.priority }}</span>
        <span class="modern-map-windows" role="cell">
          <span v-if="!account.windows.length" class="modern-map-muted">{{
            t('accessMap.account.noWindows')
          }}</span>
          <AppTooltip
            v-for="window in account.windows.filter((item) => item.quota.scope === 'account')"
            :key="window.quota.id"
            :label="
              [format.windowDetail(window), windowCapacity(account, window.quota.id)]
                .filter(Boolean)
                .join(' · ') || format.windowTitle(window)
            "
          >
            <span class="modern-map-window" tabindex="0">
              <span class="modern-map-window-label">{{ format.windowTitle(window) }}</span>
              <span
                class="modern-map-meter"
                :class="`tone-${window.forecast?.exhausted ? 'danger' : format.remainingTone(window.remaining)}`"
                ><span :style="{ '--fill': (window.remaining ?? 0) / 100 }"
              /></span>
              <span class="modern-map-num">{{
                t('accessMap.account.left', { percent: format.percent(window.remaining) })
              }}</span>
              <span class="modern-map-muted">{{ format.resetIn(window) }}</span>
            </span>
          </AppTooltip>
        </span>
        <span class="modern-map-num" role="cell">{{
          account.projection && account.serving
            ? format.percent(account.projection.shareNext24h * 100)
            : '—'
        }}</span>
        <span
          class="modern-map-outlook"
          :class="`tone-${account.serving ? 'neutral' : format.runwayTone(account.runway)}`"
          role="cell"
          >{{ outlook(account) || format.runwayText(account.runway) }}</span
        >
      </AppPressable>
    </div>
  </article>
</template>

<style scoped>
.modern-map-pool {
  display: grid;
  gap: var(--modern-space-4);
  border: var(--modern-line-width) solid var(--modern-border);
  border-radius: var(--modern-radius-panel);
  background: var(--modern-surface);
  padding: var(--modern-space-4) var(--modern-space-5);
  animation: modern-rise var(--modern-motion-medium) var(--modern-motion-ease-out) both;
}
.modern-map-pool-head {
  display: flex;
  align-items: center;
  gap: var(--modern-space-3);
  min-width: 0;
}
.modern-map-pool-title {
  display: grid;
  flex: 1;
  min-width: 0;
  color: var(--modern-muted);
  font-size: var(--modern-font-size-small);
}
.modern-map-pool-title strong {
  color: var(--modern-text);
  font-size: var(--modern-font-size-section);
  font-weight: var(--modern-weight-semibold);
}
.modern-map-pool-open {
  display: inline-flex;
  align-items: center;
  gap: var(--modern-space-1);
  font-size: var(--modern-font-size-small);
}
.modern-map-pool-status {
  margin: 0;
  font-size: var(--modern-font-size-body);
  font-weight: var(--modern-weight-medium);
}
.modern-map-pool-status.tone-success {
  color: var(--modern-status-success);
}
.modern-map-pool-status.tone-warning {
  color: var(--modern-status-warning);
}
.modern-map-pool-status.tone-danger {
  color: var(--modern-status-danger);
}
.modern-map-pool-shortfall {
  margin: calc(var(--modern-space-3) * -1) 0 0;
  color: var(--modern-muted);
  font-size: var(--modern-font-size-small);
}
.modern-map-pool-shortfall strong {
  color: var(--modern-text);
  font-weight: var(--modern-weight-medium);
}
.modern-map-pool-stats {
  display: flex;
  flex-wrap: wrap;
  gap: var(--modern-space-6);
  margin: 0;
}
.modern-map-pool-stats div {
  display: grid;
  gap: var(--modern-space-1);
}
.modern-map-pool-stats dt {
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
}
.modern-map-pool-stats dd {
  margin: 0;
  color: var(--modern-text);
  font-size: var(--modern-font-size-section);
  font-weight: var(--modern-weight-semibold);
  font-variant-numeric: tabular-nums;
}
.modern-map-pool-stats small {
  color: var(--modern-muted);
  font-size: var(--modern-font-size-small);
  font-weight: var(--modern-weight-regular);
}
.modern-map-pool-basis {
  font-size: var(--modern-font-size-secondary);
}
.modern-map-pool-users {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--modern-space-2);
  font-size: var(--modern-font-size-small);
}
.modern-map-user-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--modern-space-1);
  border: var(--modern-line-width) solid var(--modern-border);
  border-radius: var(--modern-radius-control);
  padding: var(--modern-space-1) var(--modern-space-2);
  color: var(--modern-text);
  transition: border-color var(--modern-motion-fast) var(--modern-motion-ease-out);
}
.modern-map-user-chip:hover {
  border-color: var(--modern-accent);
}

.modern-map-accounts {
  display: grid;
  gap: var(--modern-space-1);
}
.modern-map-accounts-row {
  display: grid;
  grid-template-columns:
    minmax(0, 2.2fr) minmax(var(--modern-space-8), 0.4fr) minmax(0, 3fr)
    minmax(var(--modern-space-10), 0.5fr) minmax(0, 1.4fr);
  align-items: center;
  gap: var(--modern-space-3);
  border: var(--modern-line-width) solid transparent;
  border-radius: var(--modern-radius-control);
  padding: var(--modern-space-2) var(--modern-space-3);
  font-size: var(--modern-font-size-small);
  text-align: left;
  animation: modern-rise var(--modern-motion-medium) var(--modern-motion-ease-out) both;
  animation-delay: calc(var(--i, 0) * var(--modern-motion-stagger) / 2);
  transition:
    background var(--modern-motion-fast) var(--modern-motion-ease-out),
    border-color var(--modern-motion-fast) var(--modern-motion-ease-out);
}
.modern-map-accounts-row:not(.modern-map-accounts-head):hover {
  background: var(--modern-control-hover);
}
.modern-map-accounts-row.is-highlighted {
  border-color: var(--modern-accent);
  background: var(--modern-key-card-tint);
}
.modern-map-accounts-row.is-idle .modern-map-windows {
  opacity: var(--modern-dimmed-opacity);
}
.modern-map-accounts-head {
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
  animation: none;
}
.modern-map-account-name {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--modern-space-1) var(--modern-space-2);
  min-width: 0;
}
.modern-map-account-name strong {
  overflow: hidden;
  color: var(--modern-text);
  font-weight: var(--modern-weight-medium);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.modern-map-windows {
  display: grid;
  gap: var(--modern-space-1);
  min-width: 0;
}
.modern-map-window {
  display: grid;
  grid-template-columns:
    calc(var(--modern-space-12) * 1.5) minmax(var(--modern-space-8), 1fr)
    calc(var(--modern-space-12) * 1.5) calc(var(--modern-space-12) * 2);
  align-items: center;
  gap: var(--modern-space-2);
  white-space: nowrap;
}
.modern-map-window > * {
  overflow: hidden;
  text-overflow: ellipsis;
}
.modern-map-window-label {
  color: var(--modern-muted);
  white-space: nowrap;
}
.modern-map-meter {
  overflow: hidden;
  height: var(--modern-space-1);
  border-radius: var(--modern-line-width);
  background: var(--modern-border);
}
.modern-map-meter > span {
  display: block;
  width: calc(var(--fill) * 100%);
  height: 100%;
  border-radius: inherit;
  background: currentColor;
  transition: width var(--modern-motion-slow) var(--modern-motion-ease-out);
}
.modern-map-meter.tone-success {
  color: var(--modern-status-success);
}
.modern-map-meter.tone-warning {
  color: var(--modern-status-warning);
}
.modern-map-meter.tone-danger {
  color: var(--modern-status-danger);
}
.modern-map-meter.tone-neutral {
  color: var(--modern-status-neutral);
}
.modern-map-num {
  color: var(--modern-text);
  font-variant-numeric: tabular-nums;
  text-align: right;
}
.modern-map-muted {
  color: var(--modern-muted);
}
.modern-map-outlook {
  font-size: var(--modern-font-size-small);
}
.modern-map-outlook.tone-neutral {
  color: var(--modern-muted);
}
.modern-map-dot {
  width: var(--modern-space-2);
  height: var(--modern-space-2);
  border-radius: var(--modern-radius-round);
  background: currentColor;
}
.modern-map-chip {
  border-radius: var(--modern-radius-small);
  padding: 0 var(--modern-space-2);
  font-size: var(--modern-font-size-caption);
  line-height: var(--modern-control-xxs);
  white-space: nowrap;
}
.tone-success {
  color: var(--modern-status-success);
}
.tone-warning {
  color: var(--modern-status-warning);
}
.tone-danger {
  color: var(--modern-status-danger);
}
.tone-info {
  color: var(--modern-info);
}
.tone-neutral {
  color: var(--modern-status-neutral);
}
.modern-map-chip.tone-success {
  background: var(--modern-success-soft);
}
.modern-map-chip.tone-warning {
  background: var(--modern-warning-soft);
}
.modern-map-chip.tone-danger {
  background: var(--modern-danger-soft);
}
.modern-map-chip.tone-info {
  background: var(--modern-info-soft);
}
.modern-map-chip.tone-neutral {
  background: var(--modern-subtle);
}
@container (max-width: 760px) {
  .modern-map-accounts-head {
    display: none;
  }
  .modern-map-accounts-row {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .modern-map-windows,
  .modern-map-accounts-row > :last-child {
    grid-column: 1 / -1;
  }
}
</style>

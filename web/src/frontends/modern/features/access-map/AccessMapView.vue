<script setup lang="ts">
import { KeyRound, Search, TriangleAlert, Waypoints } from '@lucide/vue'
import { useQuery } from '@tanstack/vue-query'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

import { accessKeysKey, getAccessKeys, type AccessKeyRow } from '@modern/api/access-keys'
import { capacityKey, getCapacity } from '@modern/api/capacity'
import { getGroupWorkspace } from '@modern/api/groups'
import { usePageRefresh } from '@modern/app/page-refresh'
import { useReadOnlySession } from '@modern/app/use-read-only'
import {
  AppBadge,
  AppButton,
  AppChannelIcon,
  AppCollectionState,
  AppIcon,
  AppPressable,
  AppSegmentedControl,
  AppTextField,
} from '@modern/components/ui'
import { ApiError } from '@shared/http/errors'
import { useApiClient } from '@shared/http/client-context'
import AccessMapPool from './AccessMapPool.vue'
import { useAccessMapFormat } from './access-map-format'
import {
  accountName,
  buildAccessMap,
  runwayUrgency,
  searchAccessMap,
  type MapAccount,
  type MapPool,
  type MapUser,
} from './access-map-model'

const { t } = useI18n()
const client = useApiClient()
const readOnly = useReadOnlySession()
const format = useAccessMapFormat()
const route = useRoute()
const router = useRouter()

const groupsQuery = useQuery({
  queryKey: ['modern', 'groups'],
  queryFn: ({ signal }) => getGroupWorkspace(client, signal),
})
const capacityQuery = useQuery({
  queryKey: capacityKey,
  queryFn: ({ signal }) => getCapacity(client, signal),
})
const keysQuery = useQuery({
  queryKey: [...accessKeysKey, 'access-map'],
  enabled: computed(() => !readOnly.value),
  queryFn: async ({ signal }) => {
    const items: AccessKeyRow[] = []
    for (let page = 1; ; page++) {
      const result = await getAccessKeys(
        client,
        {
          q: '',
          status: '',
          sort: 'updated_desc',
          page,
          pageSize: 100,
          group: '',
          expiry: '',
        },
        signal,
      )
      items.push(...result.items)
      if (page >= result.pagination.total_pages) return items
    }
  },
})

const queries = [groupsQuery, capacityQuery, keysQuery]
const pending = computed(
  () =>
    groupsQuery.isPending.value ||
    capacityQuery.isPending.value ||
    (!readOnly.value && keysQuery.isPending.value),
)
const failure = computed(
  () => groupsQuery.error.value ?? capacityQuery.error.value ?? keysQuery.error.value,
)
const failureIsServer = computed(
  () => failure.value instanceof ApiError && failure.value.status >= 500,
)
const map = computed(() =>
  groupsQuery.data.value && capacityQuery.data.value
    ? buildAccessMap(
        groupsQuery.data.value.items,
        keysQuery.data.value ?? [],
        capacityQuery.data.value,
      )
    : undefined,
)

async function refresh(): Promise<void> {
  await Promise.all(queries.map((query) => query.refetch()))
}
usePageRefresh({
  refresh,
  pending: () => queries.some((query) => query.isFetching.value),
  updatedAt: () => capacityQuery.data.value?.observedAt,
  autoRefresh: async () => {
    const results = await Promise.all(queries.map((query) => query.refetch()))
    return results.every((result) => !result.isError)
  },
})

const accountsByPool = computed(() => {
  const result = new Map<number, MapAccount[]>()
  for (const account of map.value?.accounts ?? []) {
    result.set(account.poolId, [...(result.get(account.poolId) ?? []), account])
  }
  return result
})
const usersByPool = computed(() => {
  const result = new Map<number, MapUser[]>()
  for (const user of map.value?.users ?? []) {
    for (const poolId of user.poolIds) result.set(poolId, [...(result.get(poolId) ?? []), user])
  }
  return result
})
const byUrgency = (a: MapPool, b: MapPool) =>
  runwayUrgency(a.runway) - runwayUrgency(b.runway) || a.group.name.localeCompare(b.group.name)
const pools = computed(() => [...(map.value?.pools ?? [])].sort(byUrgency))
const users = computed(() =>
  [...(map.value?.users ?? [])].sort(
    (a, b) =>
      Number(a.key.status !== 'active') - Number(b.key.status !== 'active') ||
      a.key.name.localeCompare(b.key.name),
  ),
)

// The selection lives in the URL so back, forward and shared links work.
type Selection =
  | { kind: 'user'; user: MapUser }
  | { kind: 'pool'; pool: MapPool }
  | { kind: 'account'; account: MapAccount; pool: MapPool }
const selection = computed<Selection | null>(() => {
  const value = map.value
  if (!value) return null
  const { user, pool, account } = route.query
  if (typeof user === 'string') {
    const found = value.users.find((item) => String(item.id) === user)
    if (found) return { kind: 'user', user: found }
  }
  if (typeof pool === 'string') {
    const found = value.pools.find((item) => String(item.id) === pool)
    if (found) return { kind: 'pool', pool: found }
  }
  if (typeof account === 'string') {
    const found = value.accounts.find((item) => item.key === account)
    const owner = found && value.pools.find((item) => item.id === found.poolId)
    if (found && owner) return { kind: 'account', account: found, pool: owner }
  }
  return null
})
function select(query: Record<string, string> | null): void {
  void router.replace({ query: query ?? {} })
}
const selectUser = (id: number) => select({ user: String(id) })
const selectPool = (id: number) => select({ pool: String(id) })
const selectAccount = (key: string) => select({ account: key })
const isSelected = (kind: 'user' | 'pool' | 'account', id: string | number) => {
  const value = selection.value
  if (!value || value.kind !== kind) return false
  if (value.kind === 'user') return value.user.id === id
  if (value.kind === 'pool') return value.pool.id === id
  return value.account.key === id
}

const tab = ref<'pools' | 'users'>('pools')
watch(
  readOnly,
  (value) => {
    if (value) tab.value = 'pools'
  },
  { immediate: true },
)
const search = ref('')
const results = computed(() =>
  map.value && search.value.trim() ? searchAccessMap(map.value, search.value) : null,
)

// Arrow keys walk the visible navigator list; / jumps to search.
const navigatorEntries = computed<{ kind: 'user' | 'pool' | 'account'; id: string }[]>(() => {
  if (results.value) {
    return [
      ...(readOnly.value ? [] : results.value.users).map((user) => ({
        kind: 'user' as const,
        id: String(user.id),
      })),
      ...results.value.pools.map((pool) => ({ kind: 'pool' as const, id: String(pool.id) })),
      ...results.value.accounts.map((account) => ({ kind: 'account' as const, id: account.key })),
    ]
  }
  return tab.value === 'users'
    ? users.value.map((user) => ({ kind: 'user' as const, id: String(user.id) }))
    : pools.value.map((pool) => ({ kind: 'pool' as const, id: String(pool.id) }))
})
const searchField = ref<InstanceType<typeof AppTextField>>()
function onKeydown(event: KeyboardEvent): void {
  const target = event.target as HTMLElement | null
  const typing = target?.closest('input, textarea, [contenteditable="true"]')
  if (event.key === '/' && !typing) {
    event.preventDefault()
    searchField.value?.focus()
    return
  }
  if (event.key === 'Escape') {
    if (search.value) search.value = ''
    else select(null)
    return
  }
  if (
    (event.key === 'ArrowDown' || event.key === 'ArrowUp') &&
    (!typing || target?.closest('.modern-map-nav'))
  ) {
    const entries = navigatorEntries.value
    if (!entries.length) return
    event.preventDefault()
    const current = entries.findIndex((entry) =>
      isSelected(entry.kind, entry.kind === 'account' ? entry.id : Number(entry.id)),
    )
    const next =
      entries[
        current < 0
          ? 0
          : (current + (event.key === 'ArrowDown' ? 1 : -1) + entries.length) % entries.length
      ]!
    select({ [next.kind]: next.id })
    void nextTick(() =>
      document
        .querySelector(`[data-nav="${next.kind}:${CSS.escape(next.id)}"]`)
        ?.scrollIntoView({ block: 'nearest' }),
    )
  }
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))

const summary = computed(() => {
  const value = map.value
  if (!value) return undefined
  const metered = value.pools.filter(
    (pool) => pool.runway.kind !== 'offline' && pool.runway.kind !== 'unmetered',
  )
  return {
    users: value.users.filter((user) => user.key.status === 'active' && !user.key.expired).length,
    covered: metered.filter((pool) => pool.runway.kind === 'lasts').length,
    metered: metered.length,
    out: metered.filter((pool) => pool.runway.kind === 'exhausted').length,
    accounts: value.accounts.filter((account) => account.serving).length,
    accountsTotal: value.accounts.length,
    next: value.nextPoolShort,
  }
})
// With nothing selected, the pools that will not last the week come first.
const attention = computed(() =>
  pools.value.filter((pool) => pool.runway.kind === 'runs-out' || pool.runway.kind === 'exhausted'),
)

function initials(name: string): string {
  const words = name
    .trim()
    .split(/[\s@.]+/u)
    .filter(Boolean)
  return (
    words.length > 1 && !name.includes('@') ? words[0]![0]! + words[1]![0]! : name.slice(0, 2)
  ).toUpperCase()
}
function poolOf(account: MapAccount): MapPool | undefined {
  return map.value?.pools.find((pool) => pool.id === account.poolId)
}
function userPools(user: MapUser): MapPool[] {
  return pools.value.filter((pool) => user.poolIds.includes(pool.id))
}
</script>

<template>
  <div class="modern-map">
    <AppCollectionState
      v-if="pending && !map"
      :title="t('collection.loading')"
      loading
      :on-retry="refresh"
    />
    <AppCollectionState
      v-else-if="!map"
      :title="t('accessMap.loadFailed')"
      :description="
        t(failureIsServer ? 'collection.serverFailedHelp' : 'collection.loadFailedHelp')
      "
      :icon="TriangleAlert"
      error
      ><AppButton @click="refresh">{{ t('collection.retry') }}</AppButton></AppCollectionState
    >
    <AppCollectionState
      v-else-if="!map.pools.length"
      :title="t('accessMap.empty')"
      :description="t('accessMap.emptyHelp')"
      :icon="Waypoints"
    />
    <template v-else>
      <section v-if="summary" class="modern-map-summary">
        <div v-if="!readOnly" class="modern-map-stat">
          <span>{{ t('accessMap.summary.users') }}</span>
          <strong>{{ summary.users }}</strong>
        </div>
        <div class="modern-map-stat">
          <span>{{ t('accessMap.summary.covered') }}</span>
          <strong
            >{{ summary.covered }}<small>/{{ summary.metered }}</small></strong
          >
          <em v-if="summary.out" class="tone-danger">{{
            t('accessMap.summary.outNow', { count: summary.out }, summary.out)
          }}</em>
        </div>
        <div class="modern-map-stat">
          <span>{{ t('accessMap.summary.accounts') }}</span>
          <strong
            >{{ summary.accounts }}<small>/{{ summary.accountsTotal }}</small></strong
          >
        </div>
        <AppPressable
          v-if="summary.next"
          class="modern-map-stat modern-map-stat--next"
          :pressed="isSelected('pool', summary.next.pool.id)"
          @click="selectPool(summary.next.pool.id)"
        >
          <span>{{ t('accessMap.summary.next') }}</span>
          <strong
            >{{ summary.next.pool.group.name }} · {{ summary.next.pool.group.channelName }}</strong
          >
          <em>{{ format.runwayText(summary.next.pool.runway) }}</em>
        </AppPressable>
        <div v-else class="modern-map-stat modern-map-stat--next">
          <span>{{ t('accessMap.summary.next') }}</span>
          <em>{{ t('accessMap.summary.nextNone') }}</em>
        </div>
      </section>

      <div class="modern-map-layout">
        <aside class="modern-map-nav" :aria-label="t('accessMap.nav.label')">
          <AppTextField
            ref="searchField"
            v-model="search"
            :label="t('accessMap.nav.search')"
            label-hidden
            :placeholder="t('accessMap.nav.searchPlaceholder')"
            :icon="Search"
            size="sm"
            type="search"
          />
          <AppSegmentedControl
            v-if="!readOnly && !results"
            v-model="tab"
            :label="t('accessMap.nav.label')"
            size="sm"
            :options="[
              { value: 'pools', label: t('accessMap.columns.pools'), count: map.pools.length },
              { value: 'users', label: t('accessMap.columns.users'), count: map.users.length },
            ]"
          />

          <div class="modern-map-nav-list">
            <template v-if="results">
              <p
                v-if="!results.users.length && !results.pools.length && !results.accounts.length"
                class="modern-map-muted"
              >
                {{ t('accessMap.nav.noMatches') }}
              </p>
              <template v-if="results.users.length && !readOnly">
                <h3 class="modern-map-nav-heading">{{ t('accessMap.columns.users') }}</h3>
                <AppPressable
                  v-for="user in results.users"
                  :key="'u' + user.id"
                  class="modern-map-nav-row"
                  :class="{ 'is-selected': isSelected('user', user.id) }"
                  :data-nav="`user:${user.id}`"
                  @click="selectUser(user.id)"
                >
                  <span class="modern-map-avatar">{{ initials(user.key.name) }}</span>
                  <span class="modern-map-nav-text"
                    ><strong>{{ user.key.name }}</strong
                    ><span>{{ user.key.masked_key }}</span></span
                  >
                </AppPressable>
              </template>
              <template v-if="results.pools.length">
                <h3 class="modern-map-nav-heading">{{ t('accessMap.columns.pools') }}</h3>
                <AppPressable
                  v-for="pool in results.pools"
                  :key="'p' + pool.id"
                  class="modern-map-nav-row"
                  :class="{ 'is-selected': isSelected('pool', pool.id) }"
                  :data-nav="`pool:${pool.id}`"
                  @click="selectPool(pool.id)"
                >
                  <AppChannelIcon
                    :icon="pool.group.channelIcon"
                    :name="pool.group.channelName"
                    size="sm"
                  />
                  <span class="modern-map-nav-text"
                    ><strong>{{ pool.group.name }}</strong
                    ><span>{{ pool.group.channelName }}</span></span
                  >
                  <span class="modern-map-dot" :class="`tone-${format.runwayTone(pool.runway)}`" />
                </AppPressable>
              </template>
              <template v-if="results.accounts.length">
                <h3 class="modern-map-nav-heading">{{ t('accessMap.columns.accounts') }}</h3>
                <AppPressable
                  v-for="account in results.accounts"
                  :key="'a' + account.key"
                  class="modern-map-nav-row"
                  :class="{ 'is-selected': isSelected('account', account.key) }"
                  :data-nav="`account:${account.key}`"
                  @click="selectAccount(account.key)"
                >
                  <span
                    class="modern-map-dot"
                    :class="`tone-${format.runwayTone(account.runway)}`"
                  />
                  <span class="modern-map-nav-text"
                    ><strong>{{ accountName(account) }}</strong
                    ><span
                      >{{ poolOf(account)?.group.name }} ·
                      {{ poolOf(account)?.group.channelName }}</span
                    ></span
                  >
                </AppPressable>
              </template>
            </template>

            <template v-else-if="tab === 'users'">
              <AppPressable
                v-for="user in users"
                :key="user.id"
                class="modern-map-nav-row"
                :class="{
                  'is-selected': isSelected('user', user.id),
                  'is-idle': user.key.status !== 'active',
                }"
                :data-nav="`user:${user.id}`"
                @click="selectUser(user.id)"
              >
                <span class="modern-map-avatar">{{ initials(user.key.name) }}</span>
                <span class="modern-map-nav-text">
                  <strong>{{ user.key.name }}</strong>
                  <span v-if="user.key.status === 'disabled'">{{
                    t('accessMap.user.disabled')
                  }}</span>
                  <span v-else-if="!user.channels.length">{{ t('accessMap.user.noPools') }}</span>
                  <span v-else class="modern-map-nav-channels">
                    <span
                      v-for="channel in user.channels"
                      :key="channel.channelId"
                      class="modern-map-nav-channel"
                      :class="`tone-${format.runwayTone(channel.runway)}`"
                    >
                      <AppChannelIcon
                        :icon="channel.channelIcon"
                        :name="channel.channelName"
                        size="sm"
                      />
                      {{ channel.available }}/{{ channel.total }}
                    </span>
                  </span>
                </span>
              </AppPressable>
            </template>

            <template v-else>
              <AppPressable
                v-for="pool in pools"
                :key="pool.id"
                class="modern-map-nav-row"
                :class="{
                  'is-selected': isSelected('pool', pool.id),
                  'is-idle': !pool.group.enabled,
                }"
                :data-nav="`pool:${pool.id}`"
                @click="selectPool(pool.id)"
              >
                <AppChannelIcon
                  :icon="pool.group.channelIcon"
                  :name="pool.group.channelName"
                  size="sm"
                />
                <span class="modern-map-nav-text">
                  <strong>{{ pool.group.name }}</strong>
                  <span
                    >{{ pool.group.channelName }} · {{ pool.available }}/{{
                      pool.accountKeys.length
                    }}</span
                  >
                </span>
                <span
                  class="modern-map-nav-runway"
                  :class="`tone-${format.runwayTone(pool.runway)}`"
                  >{{ format.runwayShort(pool.runway) }}</span
                >
              </AppPressable>
            </template>
          </div>
          <p class="modern-map-nav-hint">{{ t('accessMap.nav.keys') }}</p>
        </aside>

        <section class="modern-map-detail">
          <template v-if="selection?.kind === 'user'">
            <header class="modern-map-detail-head">
              <span class="modern-map-avatar modern-map-avatar--lg">{{
                initials(selection.user.key.name)
              }}</span>
              <span class="modern-map-nav-text">
                <strong>{{ selection.user.key.name }}</strong>
                <span
                  ><AppIcon :icon="KeyRound" size="xs" /> {{ selection.user.key.masked_key }}</span
                >
              </span>
              <AppBadge v-if="selection.user.key.status === 'disabled'" tone="neutral" size="xs">{{
                t('accessMap.user.disabled')
              }}</AppBadge>
              <AppBadge v-else tone="brand" variant="plain" size="xs">{{
                selection.user.allPools
                  ? t('accessMap.user.allPools')
                  : t(
                      'accessMap.user.pools',
                      { count: selection.user.poolIds.length },
                      selection.user.poolIds.length,
                    )
              }}</AppBadge>
              <AppButton size="sm" variant="ghost" @click="select(null)">{{
                t('accessMap.clearFocus')
              }}</AppButton>
            </header>
            <p v-if="!userPools(selection.user).length" class="modern-map-muted">
              {{ t('accessMap.user.noPools') }}
            </p>
            <AccessMapPool
              v-for="pool in userPools(selection.user)"
              :key="pool.id"
              :pool="pool"
              :accounts="accountsByPool.get(pool.id) ?? []"
              :users="usersByPool.get(pool.id) ?? []"
              :read-only="readOnly"
              @select-user="selectUser"
              @select-account="selectAccount"
            />
          </template>

          <template v-else-if="selection">
            <header class="modern-map-detail-head modern-map-detail-head--plain">
              <AppButton size="sm" variant="ghost" @click="select(null)">{{
                t('accessMap.clearFocus')
              }}</AppButton>
            </header>
            <AccessMapPool
              :pool="selection.pool"
              :accounts="accountsByPool.get(selection.pool.id) ?? []"
              :users="usersByPool.get(selection.pool.id) ?? []"
              :highlight="selection.kind === 'account' ? selection.account.key : undefined"
              :read-only="readOnly"
              @select-user="selectUser"
              @select-account="selectAccount"
            />
          </template>

          <template v-else>
            <h2 class="modern-map-detail-title">
              {{
                attention.length
                  ? t('accessMap.overview.attention', { count: attention.length }, attention.length)
                  : t('accessMap.overview.allCovered')
              }}
            </h2>
            <p class="modern-map-muted">{{ t('accessMap.overview.help') }}</p>
            <AccessMapPool
              v-for="pool in attention"
              :key="pool.id"
              :pool="pool"
              :accounts="accountsByPool.get(pool.id) ?? []"
              :users="usersByPool.get(pool.id) ?? []"
              :read-only="readOnly"
              @select-user="selectUser"
              @select-account="selectAccount"
            />
          </template>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.modern-map {
  display: grid;
  gap: var(--modern-space-5);
  padding: var(--modern-page-toolbar-top) 0 var(--modern-content-bottom);
}

.modern-map-summary {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
  gap: var(--modern-space-3);
}
.modern-map-stat {
  display: grid;
  align-content: start;
  gap: var(--modern-space-1);
  border: var(--modern-line-width) solid var(--modern-border);
  border-radius: var(--modern-radius-panel);
  background: var(--modern-surface);
  padding: var(--modern-space-3) var(--modern-space-4);
  color: var(--modern-muted);
  font: inherit;
  font-size: var(--modern-font-size-small);
  text-align: left;
  animation: modern-rise var(--modern-motion-slow) var(--modern-motion-ease-out) both;
}
.modern-map-stat strong {
  color: var(--modern-text);
  font-size: var(--modern-font-size-title);
  font-weight: var(--modern-weight-semibold);
  line-height: var(--modern-leading-title);
  font-variant-numeric: tabular-nums;
}
.modern-map-stat small {
  color: var(--modern-muted);
  font-size: var(--modern-font-size-section);
  font-weight: var(--modern-weight-regular);
}
.modern-map-stat em {
  font-style: normal;
}
.modern-map-stat--next {
  background: var(--modern-key-card-tint);
  border-color: var(--modern-tooltip-border);
}
.modern-map-stat--next.modern-pressable {
  cursor: pointer;
  transition:
    transform var(--modern-motion-medium) var(--modern-motion-ease-spring),
    box-shadow var(--modern-motion-medium) var(--modern-motion-ease-out);
}
.modern-map-stat--next.modern-pressable:hover {
  transform: translateY(var(--modern-motion-lift));
  box-shadow: var(--modern-shadow-lift);
}
.modern-map-stat--next strong {
  overflow: hidden;
  font-size: var(--modern-font-size-section);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.modern-map-stat--next em {
  color: var(--modern-accent);
  font-weight: var(--modern-weight-medium);
}

.modern-map-layout {
  display: grid;
  grid-template-columns: var(--modern-access-map-users) minmax(0, 1fr);
  align-items: start;
  gap: var(--modern-space-5);
}
.modern-map-nav {
  position: sticky;
  top: var(--modern-space-3);
  display: grid;
  grid-template-rows: auto auto minmax(0, 1fr) auto;
  gap: var(--modern-space-2);
  max-height: calc(100dvh - var(--modern-topbar-height) - var(--modern-space-8));
  border: var(--modern-line-width) solid var(--modern-border);
  border-radius: var(--modern-radius-panel);
  background: var(--modern-surface);
  padding: var(--modern-space-3);
}
.modern-map-nav-list {
  display: grid;
  align-content: start;
  gap: var(--modern-space-1);
  overflow-y: auto;
  margin-inline: calc(var(--modern-space-1) * -1);
  padding-inline: var(--modern-space-1);
}
.modern-map-nav-heading {
  margin: var(--modern-space-2) 0 0;
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
  font-weight: var(--modern-weight-medium);
  text-transform: uppercase;
}
.modern-map-nav-row {
  display: flex;
  align-items: center;
  gap: var(--modern-space-2);
  min-width: 0;
  border: var(--modern-line-width) solid transparent;
  border-radius: var(--modern-radius-control);
  padding: var(--modern-space-2);
  color: var(--modern-text);
  text-align: left;
  transition:
    background var(--modern-motion-fast) var(--modern-motion-ease-out),
    border-color var(--modern-motion-fast) var(--modern-motion-ease-out);
}
.modern-map-nav-row:hover {
  background: var(--modern-control-hover);
}
.modern-map-nav-row.is-selected {
  border-color: var(--modern-accent);
  background: var(--modern-key-card-tint);
}
.modern-map-nav-row.is-idle {
  opacity: var(--modern-dimmed-opacity);
}
.modern-map-nav-text {
  display: grid;
  flex: 1;
  min-width: 0;
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
}
.modern-map-nav-text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.modern-map-nav-text strong {
  color: var(--modern-text);
  font-size: var(--modern-font-size-small);
  font-weight: var(--modern-weight-medium);
}
.modern-map-nav-channels {
  display: flex;
  gap: var(--modern-space-2);
}
.modern-map-nav-channel {
  display: inline-flex;
  align-items: center;
  gap: var(--modern-space-1);
  font-variant-numeric: tabular-nums;
}
.modern-map-nav-runway {
  flex-shrink: 0;
  font-size: var(--modern-font-size-caption);
  white-space: nowrap;
}
.modern-map-nav-hint {
  margin: 0;
  color: var(--modern-muted);
  font-size: var(--modern-font-size-caption);
}
.modern-map-avatar {
  display: grid;
  flex-shrink: 0;
  place-items: center;
  width: var(--modern-control-sm);
  height: var(--modern-control-sm);
  border-radius: var(--modern-radius-round);
  background: var(--modern-accent-soft);
  color: var(--modern-accent);
  font-size: var(--modern-font-size-caption);
  font-weight: var(--modern-weight-semibold);
}
.modern-map-avatar--lg {
  width: var(--modern-control-md);
  height: var(--modern-control-md);
  font-size: var(--modern-font-size-small);
}
.modern-map-dot {
  flex-shrink: 0;
  width: var(--modern-space-2);
  height: var(--modern-space-2);
  border-radius: var(--modern-radius-round);
  background: currentColor;
}

.modern-map-detail {
  display: grid;
  align-content: start;
  gap: var(--modern-space-4);
  min-width: 0;
  container-type: inline-size;
}
.modern-map-detail-head {
  display: flex;
  align-items: center;
  gap: var(--modern-space-3);
  animation: modern-rise var(--modern-motion-medium) var(--modern-motion-ease-out) both;
}
.modern-map-detail-head .modern-map-nav-text strong {
  font-size: var(--modern-font-size-section);
}
.modern-map-detail-head--plain {
  justify-content: flex-end;
}
.modern-map-detail-title {
  margin: 0;
  font-size: var(--modern-font-size-section);
  font-weight: var(--modern-weight-semibold);
}
.modern-map-muted {
  margin: 0;
  color: var(--modern-muted);
  font-size: var(--modern-font-size-small);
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

@media (max-width: 1150px) {
  .modern-map-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .modern-map-nav {
    position: static;
    max-height: none;
  }
  .modern-map-nav-list {
    max-height: 40vh;
  }
}
</style>

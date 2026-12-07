import type { ApiClient } from '@shared/http/client'
import { InvalidResponseError } from '@shared/http/errors'
import { readCredential, type CredentialRow } from './group-detail'
import { boolean, integer, list, oneOf, record, text } from './response'

export const capacityKey = ['modern', 'capacity'] as const

export interface QuotaForecast {
  windowId: string
  /** Share of the window already used, in basis points (10,000 = 100%). */
  usedBasisPoints: number
  resetAt: number | null
  /** Basis points used per hour at the current pace; 0 when unknown. */
  pacePerHour: number
  paceSource: 'recent' | 'window_average' | 'none'
  /** When the window runs out, if that happens before it resets. */
  exhaustsAt: number | null
  exhausted: boolean
  resetPassed: boolean
}

export interface CapacityAccount {
  groupId: number
  credential: CredentialRow
  forecasts: QuotaForecast[]
}

export type PoolForecastStatus = 'lasts' | 'runs_out' | 'out' | 'unmetered' | 'offline'

export interface PoolForecastPoint {
  at: number
  demandUSD: number
  servedUSD: number
  available: number
  headroomUSD: number
}

export interface AccountProjection {
  credentialId: number
  exhaustsAt: number | null
  returnsAt: number | null
  shareNext24h: number
  windows: { windowId: string; bpPerUSD: number; source: 'measured' | 'peers' | 'none' }[]
}

/** The pool's simulated next week; see the capacity endpoint for the model. */
export interface PoolForecast {
  groupId: number
  status: PoolForecastStatus
  outageStart: number | null
  outageEnd: number | null
  horizonEnd: number
  demandUSDPerHour: number
  trendScale: number
  pattern: 'hour_of_week' | 'hour_of_day' | 'flat' | 'none'
  historyHours: number
  timeline: PoolForecastPoint[]
  accounts: AccountProjection[]
}

export interface Capacity {
  observedAt: number
  accounts: CapacityAccount[]
  pools: PoolForecast[]
}

const optionalTime = (value: unknown) => (value == null ? null : integer(value))

function readForecast(value: unknown): QuotaForecast {
  const row = record(value)
  const pace = row.pace_basis_points_per_hour
  if (typeof pace !== 'number' || !Number.isFinite(pace) || pace < 0) {
    throw new InvalidResponseError()
  }
  return {
    windowId: text(row.window_id),
    usedBasisPoints: integer(row.used_basis_points),
    resetAt: optionalTime(row.reset_at_ms),
    pacePerHour: pace,
    paceSource: oneOf(row.pace_source, ['recent', 'window_average', 'none'] as const),
    exhaustsAt: optionalTime(row.exhausts_at_ms),
    exhausted: boolean(row.exhausted),
    resetPassed: boolean(row.reset_passed),
  }
}

function amount(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
    throw new InvalidResponseError()
  }
  return value
}

function readPoolForecast(value: unknown): PoolForecast {
  const row = record(value)
  return {
    groupId: integer(row.group_id, 1),
    status: oneOf(row.status, ['lasts', 'runs_out', 'out', 'unmetered', 'offline'] as const),
    outageStart: optionalTime(row.outage_start_ms),
    outageEnd: optionalTime(row.outage_end_ms),
    horizonEnd: integer(row.horizon_end_ms),
    demandUSDPerHour: amount(row.demand_usd_per_hour),
    trendScale: amount(row.trend_scale),
    pattern: oneOf(row.pattern, ['hour_of_week', 'hour_of_day', 'flat', 'none'] as const),
    historyHours: integer(row.history_hours),
    timeline: list(row.timeline).map((item) => {
      const point = record(item)
      return {
        at: integer(point.at_ms),
        demandUSD: amount(point.demand_usd),
        servedUSD: amount(point.served_usd),
        available: integer(point.available),
        headroomUSD: amount(point.headroom_usd),
      }
    }),
    accounts: list(row.accounts).map((item) => {
      const account = record(item)
      return {
        credentialId: integer(account.credential_id, 1),
        exhaustsAt: optionalTime(account.exhausts_at_ms),
        returnsAt: optionalTime(account.returns_at_ms),
        shareNext24h: amount(account.share_next_24h),
        windows: list(account.windows).map((entry) => {
          const window = record(entry)
          return {
            windowId: text(window.window_id),
            bpPerUSD: amount(window.basis_points_per_usd),
            source: oneOf(window.source, ['measured', 'peers', 'none'] as const),
          }
        }),
      }
    }),
  }
}

export async function getCapacity(client: ApiClient, signal: AbortSignal): Promise<Capacity> {
  const data = record(await client.request('/api/modern/capacity', { signal }))
  return {
    observedAt: integer(data.observed_at_ms),
    accounts: list(data.accounts).map((value): CapacityAccount => {
      const account = record(value)
      return {
        groupId: integer(account.group_id, 1),
        credential: readCredential(account.credential),
        forecasts: list(account.forecasts).map(readForecast),
      }
    }),
    // Older servers do not forecast pools; the map then falls back to
    // per-account runways.
    pools: data.pools == null ? [] : list(data.pools).map(readPoolForecast),
  }
}

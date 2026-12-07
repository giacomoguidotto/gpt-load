import { useI18n } from 'vue-i18n'

import { useClock } from '@modern/components/ui/clock'
import { formatRemainingDuration } from '@modern/components/ui/format'
import { dateFormatter, numberFormatter } from '@modern/components/ui/intl-formatters'
import type { SemanticTone } from '@modern/components/ui'
import { quotaWindowTitle } from '@modern/features/groups/credential-presentation'
import type { MapWindow, Runway } from './access-map-model'

const hour = 60 * 60 * 1000

/** Shared wording for runways, durations, money and quota windows on the access map. */
export function useAccessMapFormat() {
  const { t, te, locale } = useI18n()
  const now = useClock()

  function duration(at: number): string {
    return formatRemainingDuration(Math.max(at - now.value, 0), locale.value)
  }
  function when(at: number): string {
    return dateFormatter(locale.value, {
      weekday: 'short',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    }).format(at)
  }
  function percent(value: number | undefined): string {
    return value === undefined
      ? '—'
      : numberFormatter(locale.value, { style: 'percent', maximumFractionDigits: 0 }).format(
          value / 100,
        )
  }
  function usd(value: number): string {
    return numberFormatter(locale.value, {
      style: 'currency',
      currency: 'USD',
      notation: value >= 10_000 ? 'compact' : 'standard',
      maximumFractionDigits: value >= 100 ? 0 : value >= 1 ? 1 : 2,
    }).format(value)
  }
  function runwayText(runway: Runway): string {
    switch (runway.kind) {
      case 'lasts':
        return t('accessMap.runway.lasts')
      case 'runs-out':
        if (runway.at <= now.value) return t('accessMap.runway.runsOutNow')
        return runway.backAt
          ? t('accessMap.runway.runsOutBack', {
              time: duration(runway.at),
              back: duration(runway.backAt),
            })
          : t('accessMap.runway.runsOut', { time: duration(runway.at) })
      case 'exhausted':
        return runway.at && runway.at > now.value
          ? t('accessMap.runway.exhaustedUntil', { time: duration(runway.at) })
          : t('accessMap.runway.exhausted')
      case 'offline':
        return t('accessMap.runway.offline')
      case 'unmetered':
        return t('accessMap.runway.unmetered')
    }
  }
  /** A short form for dense lists. */
  function runwayShort(runway: Runway): string {
    switch (runway.kind) {
      case 'runs-out':
        return runway.at <= now.value
          ? t('accessMap.runway.runsOutNow')
          : t('accessMap.short.runsOut', { time: duration(runway.at) })
      case 'exhausted':
        return runway.at && runway.at > now.value
          ? t('accessMap.short.exhaustedUntil', { time: duration(runway.at) })
          : t('accessMap.runway.exhausted')
      case 'lasts':
        return t('accessMap.short.lasts')
      default:
        return runwayText(runway)
    }
  }
  function runwayTone(runway: Runway): SemanticTone {
    switch (runway.kind) {
      case 'lasts':
        return 'success'
      case 'runs-out':
        return runway.at - now.value < 6 * hour ? 'danger' : 'warning'
      case 'exhausted':
        return 'danger'
      case 'offline':
        return 'neutral'
      case 'unmetered':
        return 'info'
    }
  }
  function remainingTone(value: number | undefined): SemanticTone {
    if (value === undefined) return 'neutral'
    return value < 30 ? 'danger' : value < 60 ? 'warning' : 'success'
  }
  function windowTitle(window: MapWindow): string {
    const key = 'credentialCards.quotaLabels.' + window.quota.labelKey
    return quotaWindowTitle(
      window.quota,
      window.quota.labelKey && te(key) ? t(key) : window.quota.label,
    )
  }
  function resetIn(window: MapWindow): string {
    if (window.forecast?.resetPassed) return t('accessMap.account.resetPassed')
    const resetAt = window.forecast?.resetAt ?? window.quota.resetsAt
    return resetAt && resetAt > now.value
      ? t('accessMap.account.resetsIn', { time: duration(resetAt) })
      : ''
  }
  function windowDetail(window: MapWindow): string {
    const parts = [resetIn(window)]
    const pace = window.forecast?.pacePerHour ?? 0
    if (pace > 0) parts.push(t('accessMap.account.pace', { percent: percent(pace / 100) }))
    return parts.filter(Boolean).join(' · ')
  }
  return {
    now,
    duration,
    when,
    percent,
    usd,
    runwayText,
    runwayShort,
    runwayTone,
    remainingTone,
    windowTitle,
    resetIn,
    windowDetail,
  }
}

package control

import (
	"math"
	"sort"
)

// A pool forecast replays the pool's usual traffic against its accounts:
// demand follows the pool's hour-of-week usage pattern, the scheduler's
// routing (highest priority first, split by weight within a tier) decides
// which account absorbs it, an account drops out when any of its quota
// windows fills, and comes back when that window resets.
const (
	poolForecastHorizonMS = 7 * 24 * 60 * 60 * 1000
	poolForecastStepMS    = 10 * 60 * 1000
	poolDemandLookbackMS  = 14 * 24 * 60 * 60 * 1000
	msPerHour             = 60 * 60 * 1000
	hoursPerWeek          = 7 * 24
	// A window's quota cost per dollar is only measured from enough traffic.
	quotaCalibrationMinUSD = 1.0
	quotaCalibrationMinBP  = 100
	// Demand a pool fails to serve below this share of a step is rounding.
	poolOutageUnservedShare = 0.02
)

// Pool forecast states.
const (
	poolForecastLasts     = "lasts"
	poolForecastRunsOut   = "runs_out"
	poolForecastOut       = "out"
	poolForecastUnmetered = "unmetered"
	poolForecastOffline   = "offline"
)

// Demand pattern sources, from most to least specific.
const (
	demandPatternHourOfWeek = "hour_of_week"
	demandPatternHourOfDay  = "hour_of_day"
	demandPatternFlat       = "flat"
	demandPatternNone       = "none"
)

// Calibration sources for a window's quota cost per dollar.
const (
	calibrationMeasured = "measured"
	calibrationPeers    = "peers"
	calibrationNone     = "none"
)

// PoolForecast is the simulated outlook for one pool over the next week.
type PoolForecast struct {
	GroupID uint   `json:"group_id"`
	Status  string `json:"status"`
	// OutageStartMS is the first moment the pool can no longer serve its
	// traffic; OutageEndMS is when an account comes back, if within the
	// horizon.
	OutageStartMS *int64 `json:"outage_start_ms"`
	OutageEndMS   *int64 `json:"outage_end_ms"`
	HorizonEndMS  int64  `json:"horizon_end_ms"`
	// DemandUSDPerHour is the expected average over the next 24 hours.
	DemandUSDPerHour float64 `json:"demand_usd_per_hour"`
	// TrendScale is how much busier (above 1) or quieter the last day ran
	// than the pattern predicts; it is already applied to the demand.
	TrendScale   float64             `json:"trend_scale"`
	Pattern      string              `json:"pattern"`
	HistoryHours int                 `json:"history_hours"`
	Timeline     []PoolForecastPoint `json:"timeline"`
	Accounts     []AccountProjection `json:"accounts"`
}

// PoolForecastPoint summarizes one simulated hour.
type PoolForecastPoint struct {
	AtMS      int64   `json:"at_ms"`
	DemandUSD float64 `json:"demand_usd"`
	ServedUSD float64 `json:"served_usd"`
	Available int     `json:"available"`
	// HeadroomUSD is how much traffic, in dollars, the accounts available
	// at the start of the hour can still take before their windows fill.
	HeadroomUSD float64 `json:"headroom_usd"`
}

// AccountProjection is one account's simulated outlook inside its pool.
type AccountProjection struct {
	CredentialID uint `json:"credential_id"`
	// ExhaustsAtMS is when the account first runs out in the simulation;
	// ReturnsAtMS is when it next serves after being out.
	ExhaustsAtMS *int64 `json:"exhausts_at_ms"`
	ReturnsAtMS  *int64 `json:"returns_at_ms"`
	// ShareNext24h is the account's share of the traffic it serves over the
	// next day.
	ShareNext24h float64             `json:"share_next_24h"`
	Windows      []WindowCalibration `json:"windows"`
}

// WindowCalibration is how much of a window one dollar of traffic uses.
type WindowCalibration struct {
	WindowID string  `json:"window_id"`
	BPPerUSD float64 `json:"basis_points_per_usd"`
	Source   string  `json:"source"`
}

type simWindow struct {
	ID        string
	Used      float64
	ResetAtMS int64
	PeriodMS  int64
	BPPerUSD  float64
	Source    string
}

type simAccount struct {
	CredentialID   uint
	Priority       int32
	Weight         int
	Offline        bool
	BlockedUntilMS int64
	Windows        []simWindow
}

type demandProfile struct {
	HourOfWeek   [hoursPerWeek]float64
	Pattern      string
	HistoryHours int
}

// hourOfWeek numbers UTC hours from Monday 00:00. The Unix epoch fell on a
// Thursday, 72 hours after a Monday midnight.
func hourOfWeek(ms int64) int {
	hour := ms / msPerHour
	return int(((hour+72)%hoursPerWeek + hoursPerWeek) % hoursPerWeek)
}

func (profile demandProfile) at(ms int64) float64 { return profile.HourOfWeek[hourOfWeek(ms)] }

// buildDemandProfile learns a pool's usual traffic from hourly cost buckets.
// With a week or more of history it uses the hour of the week, weighting the
// latest week double; with a day or more, the hour of the day; otherwise a
// flat average.
func buildDemandProfile(hourly map[int64]float64, nowMS int64) demandProfile {
	end := nowMS - nowMS%msPerHour // the current hour is still filling
	start := end - poolDemandLookbackMS
	first := int64(math.MaxInt64)
	for bucket, cost := range hourly {
		if bucket >= start && bucket < end && cost > 0 && bucket < first {
			first = bucket
		}
	}
	profile := demandProfile{Pattern: demandPatternNone}
	if first == math.MaxInt64 {
		return profile
	}
	hours := int((end - first) / msPerHour)
	profile.HistoryHours = hours
	switch {
	case hours >= hoursPerWeek:
		profile.Pattern = demandPatternHourOfWeek
		var sums, weights [hoursPerWeek]float64
		for bucket := first; bucket < end; bucket += msPerHour {
			weight := 1.0
			if bucket >= end-hoursPerWeek*msPerHour {
				weight = 2
			}
			slot := hourOfWeek(bucket)
			sums[slot] += hourly[bucket] * weight
			weights[slot] += weight
		}
		for slot := range profile.HourOfWeek {
			if weights[slot] > 0 {
				profile.HourOfWeek[slot] = sums[slot] / weights[slot]
			}
		}
	case hours >= 24:
		profile.Pattern = demandPatternHourOfDay
		var sums, counts [24]float64
		for bucket := first; bucket < end; bucket += msPerHour {
			slot := int((bucket / msPerHour) % 24)
			sums[slot] += hourly[bucket]
			counts[slot]++
		}
		for slot := range profile.HourOfWeek {
			// Hour-of-week slot 0 is Monday 00:00 UTC, so slot%24 is the UTC hour.
			if day := slot % 24; counts[day] > 0 {
				profile.HourOfWeek[slot] = sums[day] / counts[day]
			}
		}
	default:
		profile.Pattern = demandPatternFlat
		total := 0.0
		for bucket := first; bucket < end; bucket += msPerHour {
			total += hourly[bucket]
		}
		flat := total / float64(max(hours, 1))
		for slot := range profile.HourOfWeek {
			profile.HourOfWeek[slot] = flat
		}
	}
	return profile
}

// demandTrend compares the last day's traffic with what the pattern expects
// and returns a damped scale, so a busier week moves the forecast without a
// single odd day swinging it.
func demandTrend(profile demandProfile, hourly map[int64]float64, nowMS int64) float64 {
	if profile.HistoryHours < 48 {
		return 1
	}
	end := nowMS - nowMS%msPerHour
	actual, expected := 0.0, 0.0
	for bucket := end - 24*msPerHour; bucket < end; bucket += msPerHour {
		actual += hourly[bucket]
		expected += profile.at(bucket)
	}
	if expected <= 0 {
		return 1
	}
	ratio := min(max(actual/expected, 0.5), 2)
	return 1 + (ratio-1)/2
}

// windowCostUSD sums a credential's traffic cost inside [startMS, nowMS),
// prorating the hour the window opened in.
func windowCostUSD(hourly map[int64]float64, startMS, nowMS int64) float64 {
	total := 0.0
	for bucket := startMS - startMS%msPerHour; bucket < nowMS; bucket += msPerHour {
		cost := hourly[bucket]
		if cost == 0 {
			continue
		}
		if bucket < startMS {
			cost *= float64(bucket+msPerHour-startMS) / msPerHour
		}
		total += cost
	}
	return total
}

// measureBPPerUSD returns how much of a window one dollar of this account's
// traffic used, from the window's current fill and the traffic since it
// opened. Light traffic leaves it unmeasured.
func measureBPPerUSD(usedBP float64, windowStartMS, nowMS int64, hourly map[int64]float64) (float64, bool) {
	if usedBP < quotaCalibrationMinBP || windowStartMS >= nowMS {
		return 0, false
	}
	cost := windowCostUSD(hourly, windowStartMS, nowMS)
	if cost < quotaCalibrationMinUSD {
		return 0, false
	}
	return usedBP / cost, true
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 0 {
		return (sorted[middle-1] + sorted[middle]) / 2
	}
	return sorted[middle]
}

func (window *simWindow) full() bool { return window.Used >= quotaFullBasisPoints-0.5 }

func (account *simAccount) metered() bool {
	for _, window := range account.Windows {
		if window.BPPerUSD > 0 {
			return true
		}
	}
	return false
}

func (account *simAccount) serving(nowMS int64) bool {
	if account.Offline || account.BlockedUntilMS > nowMS {
		return false
	}
	for index := range account.Windows {
		if account.Windows[index].full() {
			return false
		}
	}
	return true
}

// headroomUSD is how many dollars of traffic the account takes before its
// tightest calibrated window fills.
func (account *simAccount) headroomUSD() float64 {
	headroom := math.Inf(1)
	for _, window := range account.Windows {
		if window.BPPerUSD > 0 {
			headroom = min(headroom, (quotaFullBasisPoints-window.Used)/window.BPPerUSD)
		}
	}
	return max(headroom, 0)
}

func (account *simAccount) consume(usd float64) {
	for index := range account.Windows {
		window := &account.Windows[index]
		if window.BPPerUSD > 0 {
			window.Used = min(window.Used+usd*window.BPPerUSD, quotaFullBasisPoints)
		}
	}
}

func (account *simAccount) resetDue(atMS int64) {
	for index := range account.Windows {
		window := &account.Windows[index]
		for window.ResetAtMS > 0 && window.ResetAtMS <= atMS {
			window.Used = 0
			if window.PeriodMS <= 0 {
				window.ResetAtMS = 0
				break
			}
			window.ResetAtMS += window.PeriodMS
		}
	}
}

// routeDemand spreads one step's demand the way the scheduler would: the
// highest priority tier first, split by weight, spilling to the next tier
// when its accounts fill. It returns the dollars each account served.
func routeDemand(accounts []simAccount, demand float64, atMS int64) []float64 {
	served := make([]float64, len(accounts))
	remaining := demand
	for round := 0; round <= len(accounts) && remaining > 1e-12; round++ {
		tier, found := int32(0), false
		for index := range accounts {
			account := &accounts[index]
			if account.serving(atMS) && (!found || account.Priority > tier) {
				tier, found = account.Priority, true
			}
		}
		if !found {
			break
		}
		totalWeight := 0
		for index := range accounts {
			if accounts[index].Priority == tier && accounts[index].serving(atMS) {
				totalWeight += max(accounts[index].Weight, 1)
			}
		}
		used := 0.0
		for index := range accounts {
			account := &accounts[index]
			if account.Priority != tier || !account.serving(atMS) {
				continue
			}
			share := remaining * float64(max(account.Weight, 1)) / float64(totalWeight)
			take := min(share, account.headroomUSD())
			account.consume(take)
			served[index] += take
			used += take
		}
		remaining -= used
		if used <= 1e-12 {
			break
		}
	}
	return served
}

// simulatePool runs the pool forward from nowMS and reports when it first
// fails to serve its traffic and how each account fares.
func simulatePool(groupID uint, nowMS int64, source []simAccount, profile demandProfile, trend float64) PoolForecast {
	accounts := make([]simAccount, len(source))
	for index, account := range source {
		accounts[index] = account
		accounts[index].Windows = append([]simWindow(nil), account.Windows...)
	}
	result := PoolForecast{
		GroupID: groupID, HorizonEndMS: nowMS + poolForecastHorizonMS,
		Pattern: profile.Pattern, HistoryHours: profile.HistoryHours, TrendScale: trend,
		Timeline: []PoolForecastPoint{}, Accounts: make([]AccountProjection, len(accounts)),
	}
	for index, account := range accounts {
		projection := AccountProjection{CredentialID: account.CredentialID, Windows: []WindowCalibration{}}
		for _, window := range account.Windows {
			projection.Windows = append(projection.Windows, WindowCalibration{
				WindowID: window.ID, BPPerUSD: window.BPPerUSD, Source: window.Source,
			})
		}
		result.Accounts[index] = projection
	}

	live, metered := 0, 0
	for index := range accounts {
		if !accounts[index].Offline {
			live++
			if accounts[index].metered() {
				metered++
			}
		}
	}
	switch {
	case live == 0:
		result.Status = poolForecastOffline
		return result
	case metered == 0:
		result.Status = poolForecastUnmetered
		return result
	}

	stepHours := float64(poolForecastStepMS) / msPerHour
	wasServing := make([]bool, len(accounts))
	servedDay := make([]float64, len(accounts))
	dayDemand := 0.0
	var point *PoolForecastPoint
	for at := nowMS; at < result.HorizonEndMS; at += poolForecastStepMS {
		available := 0
		for index := range accounts {
			account := &accounts[index]
			account.resetDue(at)
			serving := account.serving(at)
			if serving {
				available++
			}
			projection := &result.Accounts[index]
			if at > nowMS && serving && !wasServing[index] && !account.Offline && projection.ReturnsAtMS == nil {
				returns := at
				projection.ReturnsAtMS = &returns
			}
			if at > nowMS && !serving && wasServing[index] && projection.ExhaustsAtMS == nil {
				exhausts := at
				projection.ExhaustsAtMS = &exhausts
			}
			wasServing[index] = serving
		}

		hour := at - at%msPerHour
		if point == nil || point.AtMS != hour {
			headroom := 0.0
			for index := range accounts {
				if accounts[index].serving(at) {
					headroom += min(accounts[index].headroomUSD(), 1e9)
				}
			}
			result.Timeline = append(result.Timeline, PoolForecastPoint{AtMS: hour, Available: available, HeadroomUSD: headroom})
			point = &result.Timeline[len(result.Timeline)-1]
		}

		demand := profile.at(at) * trend * stepHours
		served := routeDemand(accounts, demand, at)
		total := 0.0
		for index, value := range served {
			total += value
			if at < nowMS+24*msPerHour {
				servedDay[index] += value
			}
		}
		if at < nowMS+24*msPerHour {
			dayDemand += demand
		}
		point.DemandUSD += demand
		point.ServedUSD += total

		short := available == 0 || (demand > 0 && demand-total > demand*poolOutageUnservedShare)
		switch {
		case result.OutageStartMS == nil && short:
			start := at
			result.OutageStartMS = &start
		case result.OutageStartMS != nil && result.OutageEndMS == nil && !short && available > 0:
			end := at
			result.OutageEndMS = &end
		}
	}

	result.DemandUSDPerHour = dayDemand / 24
	daySum := 0.0
	for _, value := range servedDay {
		daySum += value
	}
	if daySum > 0 {
		for index, value := range servedDay {
			result.Accounts[index].ShareNext24h = value / daySum
		}
	}
	switch {
	case result.OutageStartMS == nil:
		result.Status = poolForecastLasts
	case *result.OutageStartMS == nowMS:
		result.Status = poolForecastOut
	default:
		result.Status = poolForecastRunsOut
	}
	return result
}

package control

import (
	"math"
	"testing"
)

func flatProfile(usdPerHour float64) demandProfile {
	profile := demandProfile{Pattern: demandPatternFlat, HistoryHours: 24}
	for slot := range profile.HourOfWeek {
		profile.HourOfWeek[slot] = usdPerHour
	}
	return profile
}

// weekly builds a weekly window where 1 USD uses 100 bp (1%).
func weekly(used float64, resetAt int64) simWindow {
	return simWindow{ID: "seven_day", Used: used, ResetAtMS: resetAt, PeriodMS: 7 * 24 * hourMS, BPPerUSD: 100, Source: calibrationMeasured}
}

func TestPoolForecastCountsAccountsReturningAtReset(t *testing.T) {
	now := int64(10_000) * hourMS
	// One live account with 10 h of traffic left, and an exhausted one that
	// resets in 8 h: the pool should not run out at +10 h.
	accounts := []simAccount{
		{CredentialID: 1, Windows: []simWindow{weekly(9_000, now+100*hourMS)}},
		{CredentialID: 2, Windows: []simWindow{weekly(10_000, now+8*hourMS)}},
	}
	forecast := simulatePool(7, now, accounts, flatProfile(1), 1)

	// Account 1 lasts 10 h, account 2 (back at +8 h) carries the next 100 h,
	// and account 1 resets at +100 h: the pool never runs dry. Counting each
	// account alone would have said it runs out at +10 h.
	if forecast.Status != poolForecastLasts {
		t.Fatalf("status = %s from %v, want lasts", forecast.Status, forecast.OutageStartMS)
	}
	if returns := forecast.Accounts[1].ReturnsAtMS; returns == nil || *returns != now+8*hourMS {
		t.Fatalf("account 2 returns at %v, want +8h", returns)
	}
}

func TestPoolForecastRoutesHighestPriorityFirst(t *testing.T) {
	now := int64(10_000) * hourMS
	accounts := []simAccount{
		{CredentialID: 1, Priority: 0, Windows: []simWindow{weekly(0, now+500*hourMS)}},
		{CredentialID: 2, Priority: 5, Windows: []simWindow{weekly(9_500, now+500*hourMS)}},
	}
	forecast := simulatePool(7, now, accounts, flatProfile(0.5), 1)

	// Account 2 takes all traffic until it fills after 10 h, then account 1.
	if exhausts := forecast.Accounts[1].ExhaustsAtMS; exhausts == nil || *exhausts > now+11*hourMS {
		t.Fatalf("priority account exhausts at %v, want within 11h", exhausts)
	}
	if forecast.Status != poolForecastLasts {
		t.Fatalf("status = %s, want lasts: the second account covers the week", forecast.Status)
	}
}

func TestPoolForecastIsOutWhenNoAccountServesNow(t *testing.T) {
	now := int64(10_000) * hourMS
	accounts := []simAccount{{CredentialID: 1, Windows: []simWindow{weekly(10_000, now+3*hourMS)}}}
	forecast := simulatePool(7, now, accounts, flatProfile(1), 1)

	if forecast.Status != poolForecastOut || forecast.OutageEndMS == nil || *forecast.OutageEndMS != now+3*hourMS {
		t.Fatalf("forecast = %s until %v, want out until +3h", forecast.Status, forecast.OutageEndMS)
	}
}

func TestDemandProfileFollowsHourOfWeek(t *testing.T) {
	now := int64(20_000) * hourMS
	hourly := map[int64]float64{}
	// Two weeks where only one hour of the week is busy.
	for bucket := now - 14*24*hourMS; bucket < now; bucket += hourMS {
		if hourOfWeek(bucket) == 10 {
			hourly[bucket] = 7
		} else {
			hourly[bucket] = 0.1
		}
	}
	profile := buildDemandProfile(hourly, now)

	if profile.Pattern != demandPatternHourOfWeek || math.Abs(profile.HourOfWeek[10]-7) > 1e-9 || math.Abs(profile.HourOfWeek[11]-0.1) > 1e-9 {
		t.Fatalf("profile = %s %.2f/%.2f, want hour-of-week 7/0.1", profile.Pattern, profile.HourOfWeek[10], profile.HourOfWeek[11])
	}
}

func TestMeasureBPPerUSDUsesTrafficSinceTheWindowOpened(t *testing.T) {
	now := int64(1_000) * hourMS
	hourly := map[int64]float64{now - 3*hourMS: 10, now - 2*hourMS: 10, now - 10*hourMS: 1_000}
	// The window opened halfway through the -3h bucket: 5 + 10 = 15 USD.
	got, ok := measureBPPerUSD(1_500, now-3*hourMS+hourMS/2, now, hourly)
	if !ok || got != 100 {
		t.Fatalf("bp per USD = %v (%v), want 100", got, ok)
	}
}

func TestBorrowCalibrationPrefersSamePlanInPool(t *testing.T) {
	period := int64(7 * 24 * hourMS)
	inputs := []poolSimulationInput{{
		channel: "claude", plans: []string{"Max", "Max", "Pro"},
		accounts: []simAccount{
			{Windows: []simWindow{{PeriodMS: period, BPPerUSD: 50, Source: calibrationMeasured}}},
			{Windows: []simWindow{{PeriodMS: period, Source: calibrationNone}}},
			{Windows: []simWindow{{PeriodMS: period, BPPerUSD: 400, Source: calibrationMeasured}}},
		},
	}}
	borrowCalibration(inputs)

	if window := inputs[0].accounts[1].Windows[0]; window.BPPerUSD != 50 || window.Source != calibrationPeers {
		t.Fatalf("borrowed = %+v, want 50 from the other Max account", window)
	}
}

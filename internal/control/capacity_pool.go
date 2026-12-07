package control

import (
	"context"
	"fmt"

	app_errors "gpt-load/internal/platform/errors"
)

// poolSimulationInput is one pool's accounts and traffic, gathered before
// any pool is simulated so uncalibrated windows can borrow from peers.
type poolSimulationInput struct {
	groupID  uint
	channel  string
	accounts []simAccount
	plans    []string
	profile  demandProfile
	trend    float64
}

type usageCostRow struct {
	CredentialID  uint
	BucketStartMS int64
	CostNanoUSD   int64
}

// poolHourlyCost reads the pool's traffic cost per hour, overall and per
// credential, over the demand lookback.
func (s *Service) poolHourlyCost(ctx context.Context, groupID uint, nowMS int64) (map[int64]float64, map[uint]map[int64]float64, error) {
	var rows []usageCostRow
	if err := s.db.WithContext(ctx).
		Table("usage_stats").
		Select("credential_id, bucket_start_ms, SUM(estimated_cost_nano_usd) AS cost_nano_usd").
		Where("group_id = ? AND bucket_start_ms >= ?", groupID, nowMS-poolDemandLookbackMS-msPerHour).
		Group("credential_id, bucket_start_ms").
		Scan(&rows).Error; err != nil {
		return nil, nil, app_errors.ParseDBError(err)
	}
	pool := make(map[int64]float64)
	perCredential := make(map[uint]map[int64]float64)
	for _, row := range rows {
		usd := float64(row.CostNanoUSD) / 1e9
		pool[row.BucketStartMS] += usd
		if perCredential[row.CredentialID] == nil {
			perCredential[row.CredentialID] = make(map[int64]float64)
		}
		perCredential[row.CredentialID][row.BucketStartMS] += usd
	}
	return pool, perCredential, nil
}

// simulationAccount turns a credential into the simulator's view: whether it
// serves at all, until when it is blocked, and each account-wide percent
// window with its measured quota cost per dollar.
func simulationAccount(item CredentialItemResponse, hourly map[int64]float64, nowMS int64) (simAccount, string) {
	account := simAccount{
		CredentialID: item.CredentialID, Priority: item.Priority, Weight: item.Weight,
		Offline: item.ConfiguredStatus != "active" || item.EffectiveStatus == "blacklisted" ||
			item.EffectiveStatus == "disabled" || item.AuthState == "reauthorization_required",
	}
	if item.EffectiveStatus == "cooldown" && item.CooldownUntilMS != nil {
		account.BlockedUntilMS = *item.CooldownUntilMS
	}
	plan := ""
	if item.Observation == nil || item.Observation.Snapshot == nil {
		return account, plan
	}
	plan = item.Observation.Snapshot.Plan.Name
	for _, window := range item.Observation.Snapshot.QuotaWindows {
		used, ok := quotaWindowUsedBasisPoints(window)
		if !ok || window.Scope != "account" {
			continue
		}
		simulated := simWindow{ID: window.ID, Used: float64(used), Source: calibrationNone}
		if window.WindowSeconds != nil && *window.WindowSeconds > 0 {
			simulated.PeriodMS = *window.WindowSeconds * 1000
		}
		if window.ResetAtMS != nil {
			simulated.ResetAtMS = *window.ResetAtMS
			if simulated.ResetAtMS <= nowMS {
				// The window reset since it was observed, so it is empty again.
				simulated.Used = 0
			} else if simulated.PeriodMS > 0 {
				if bpPerUSD, measured := measureBPPerUSD(simulated.Used, simulated.ResetAtMS-simulated.PeriodMS, nowMS, hourly); measured {
					simulated.BPPerUSD, simulated.Source = bpPerUSD, calibrationMeasured
				}
			}
		}
		account.Windows = append(account.Windows, simulated)
	}
	return account, plan
}

func calibrationKey(channel, plan string, periodMS int64) string {
	return fmt.Sprintf("%s\x00%s\x00%d", channel, plan, periodMS)
}

// borrowCalibration fills unmeasured windows with the median of measured
// windows of the same length: first from the same plan in the same pool,
// then the same plan on the same channel, then any plan on the channel.
func borrowCalibration(inputs []poolSimulationInput) {
	byChannelPlan := make(map[string][]float64)
	byChannel := make(map[string][]float64)
	for _, input := range inputs {
		for index, account := range input.accounts {
			for _, window := range account.Windows {
				if window.Source != calibrationMeasured {
					continue
				}
				byChannelPlan[calibrationKey(input.channel, input.plans[index], window.PeriodMS)] = append(
					byChannelPlan[calibrationKey(input.channel, input.plans[index], window.PeriodMS)], window.BPPerUSD)
				byChannel[calibrationKey(input.channel, "", window.PeriodMS)] = append(
					byChannel[calibrationKey(input.channel, "", window.PeriodMS)], window.BPPerUSD)
			}
		}
	}
	for inputIndex := range inputs {
		input := &inputs[inputIndex]
		local := make(map[string][]float64)
		for index, account := range input.accounts {
			for _, window := range account.Windows {
				if window.Source == calibrationMeasured {
					key := calibrationKey("", input.plans[index], window.PeriodMS)
					local[key] = append(local[key], window.BPPerUSD)
				}
			}
		}
		for index := range input.accounts {
			for windowIndex := range input.accounts[index].Windows {
				window := &input.accounts[index].Windows[windowIndex]
				if window.Source == calibrationMeasured || window.PeriodMS <= 0 {
					continue
				}
				for _, peers := range [][]float64{
					local[calibrationKey("", input.plans[index], window.PeriodMS)],
					byChannelPlan[calibrationKey(input.channel, input.plans[index], window.PeriodMS)],
					byChannel[calibrationKey(input.channel, "", window.PeriodMS)],
				} {
					if len(peers) > 0 {
						window.BPPerUSD, window.Source = median(peers), calibrationPeers
						break
					}
				}
			}
		}
	}
}

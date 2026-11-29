package main

import (
	"math"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	defaultCoinIntervalSeconds int64 = 5
	defaultCoinMaxPending            = 10
)

// PlantCoinState is the response-only snapshot of coins waiting under a pot.
// Pending coin ids are Collected+1 … Collected+Available.
type PlantCoinState struct {
	Available       int   `json:"available"`
	NextAt          int64 `json:"nextAt"`
	Value           int   `json:"value"`
	Max             int   `json:"max"`
	IntervalSeconds int64 `json:"intervalSeconds"`
	Collected       int   `json:"collected"`
}

func plantReadyAt(plant *PotPlant, def FlowerDefinition) float64 {
	return float64(plant.GrowthStartedAt+def.GrowSeconds) - plant.GrowthReductionSeconds
}

// coinAccrual returns the pending count, the start of the current cycle and whether coins accrue at all.
func coinAccrual(plant *PotPlant, def FlowerDefinition, now int64) (available int, start int64, ok bool) {
	if def.CoinValue < 1 || def.CoinIntervalSeconds < 1 || def.CoinMaxPending < 1 {
		return 0, 0, false
	}
	if plant.GrowthStartedAt < 1 || plant.Health < 1 {
		return 0, 0, false
	}
	start = plant.CoinAccrualAt
	if start < 1 {
		start = int64(math.Ceil(plantReadyAt(plant, def)))
	}
	if now < start {
		if plant.CoinAccrualAt < 1 {
			// Not ready yet: nothing pending, but the first coin time is known.
			return 0, start, true
		}
		// Clock went backwards (node skew / NTP step): keep what is already banked.
		banked := plant.CoinBanked
		if banked > def.CoinMaxPending {
			banked = def.CoinMaxPending
		}
		return banked, now, true
	}
	n := int64(plant.CoinBanked) + (now-start)/def.CoinIntervalSeconds
	if n > int64(def.CoinMaxPending) {
		n = int64(def.CoinMaxPending)
	}
	return int(n), start, true
}

func computeCoinState(plant *PotPlant, def FlowerDefinition, now int64) PlantCoinState {
	state := PlantCoinState{
		Value:           def.CoinValue,
		Max:             def.CoinMaxPending,
		IntervalSeconds: def.CoinIntervalSeconds,
		Collected:       plant.CoinCollected,
	}
	available, start, ok := coinAccrual(plant, def, now)
	if !ok {
		return state
	}
	state.Available = available
	if available < def.CoinMaxPending {
		cycles := int64(available - plant.CoinBanked)
		state.NextAt = start + (cycles+1)*def.CoinIntervalSeconds
	}
	return state
}

// collectOneCoin removes one pending coin. Collecting from a full pot starts a fresh cycle;
// otherwise the current spawn schedule is kept.
func collectOneCoin(plant *PotPlant, def FlowerDefinition, now int64) error {
	available, start, ok := coinAccrual(plant, def, now)
	if !ok || available < 1 {
		return runtime.NewError("no coin available", 9)
	}
	if available >= def.CoinMaxPending {
		plant.CoinAccrualAt = now
	} else {
		plant.CoinAccrualAt = now - (now-start)%def.CoinIntervalSeconds
	}
	plant.CoinBanked = available - 1
	plant.CoinCollected++
	return nil
}

// collectAllCoins takes every pending coin; used right before the plant is harvested.
func collectAllCoins(plant *PotPlant, def FlowerDefinition, now int64) int {
	available, _, ok := coinAccrual(plant, def, now)
	if !ok || available < 1 {
		return 0
	}
	plant.CoinBanked = 0
	plant.CoinAccrualAt = now
	plant.CoinCollected += available
	return available
}

func flowerDefinitionsNeedCoinRefresh(storageDefs []FlowerDefinition, fileDefs []FlowerDefinition) bool {
	fileHasCoins := make(map[string]bool, len(fileDefs))
	for _, def := range fileDefs {
		if def.CoinValue > 0 {
			fileHasCoins[def.SeedItemID] = true
		}
	}
	for _, def := range storageDefs {
		if def.CoinValue < 1 && fileHasCoins[def.SeedItemID] {
			return true
		}
	}
	return false
}

// decorateGardenCoins returns a deep copy of g with Plant.Coins filled for responses.
// Call it only after the garden has been persisted: Coins must never reach storage.
func decorateGardenCoins(g PlayerGarden, now int64) PlayerGarden {
	out := PlayerGarden{Placements: make([]SlotPlacement, len(g.Placements))}
	for i, placement := range g.Placements {
		out.Placements[i] = placement
		if placement.Plant == nil {
			continue
		}
		plant := *placement.Plant
		plant.Coins = nil
		if def, err := flowerDefinitionForSeed(plant.SeedItemID); err == nil {
			state := computeCoinState(&plant, def, now)
			plant.Coins = &state
		}
		out.Placements[i].Plant = &plant
	}
	return out
}

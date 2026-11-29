package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

func coinTestDef() FlowerDefinition {
	return FlowerDefinition{SeedItemID: "seed_rose", GrowSeconds: 60, CoinValue: 3, CoinIntervalSeconds: 5, CoinMaxPending: 10}
}

// readyAt = 1000 + 60 = 1060
func coinTestPlant() *PotPlant {
	return &PotPlant{SeedItemID: "seed_rose", PlantedAt: 990, GrowthStartedAt: 1000, Health: 100}
}

func TestComputeCoinState(t *testing.T) {
	cases := []struct {
		name     string
		now      int64
		mutate   func(*PotPlant)
		def      func(*FlowerDefinition)
		want     int
		wantNext int64
	}{
		{"not ready", 1059, nil, nil, 0, 1065},
		{"just ready", 1060, nil, nil, 0, 1065},
		{"one", 1065, nil, nil, 1, 1070},
		{"eight", 1104, nil, nil, 8, 1105},
		{"full", 1110, nil, nil, 10, 0},
		{"capped", 99999, nil, nil, 10, 0},
		{"dead", 1110, func(p *PotPlant) { p.Health = 0 }, nil, 0, 0},
		{"unwatered", 1110, func(p *PotPlant) { p.GrowthStartedAt = 0 }, nil, 0, 0},
		{"no coin flower", 1110, nil, func(d *FlowerDefinition) { d.CoinValue = 0 }, 0, 0},
		{"fertilized rounds up", 1050, func(p *PotPlant) { p.GrowthReductionSeconds = 14.5 }, nil, 0, 1051},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plant := coinTestPlant()
			def := coinTestDef()
			if tc.mutate != nil {
				tc.mutate(plant)
			}
			if tc.def != nil {
				tc.def(&def)
			}
			got := computeCoinState(plant, def, tc.now)
			if got.Available != tc.want || got.NextAt != tc.wantNext {
				t.Fatalf("got available=%d nextAt=%d, want %d/%d", got.Available, got.NextAt, tc.want, tc.wantNext)
			}
			if got.Value != def.CoinValue || got.Max != def.CoinMaxPending || got.IntervalSeconds != def.CoinIntervalSeconds {
				t.Fatalf("config not echoed: %#v", got)
			}
		})
	}
}

func TestCollectOneCoinKeepsScheduleWhenNotFull(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	if err := collectOneCoin(plant, def, 1072); err != nil {
		t.Fatal(err)
	}
	got := computeCoinState(plant, def, 1072)
	if got.Available != 1 || got.NextAt != 1075 || plant.CoinCollected != 1 || got.Collected != 1 {
		t.Fatalf("got %#v collected=%d", got, plant.CoinCollected)
	}
}

func TestFlowerCoinLifetimeLimit(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	for i := 1; i <= 10; i++ {
		now := int64(1060 + 5*i)
		if err := collectOneCoin(plant, def, now); err != nil {
			t.Fatalf("collect %d: %v", i, err)
		}
	}
	if got := computeCoinState(plant, def, 99999); got.Available != 0 || got.NextAt != 0 || got.Collected != 10 {
		t.Fatalf("exhausted plant: %#v", got)
	}
	if err := collectOneCoin(plant, def, 99999); err == nil {
		t.Fatal("collected beyond the lifetime limit")
	}
}

func TestHarvestCoinLimitIncludesPreviouslyCollectedCoins(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	if err := collectOneCoin(plant, def, 2000); err != nil {
		t.Fatal(err)
	}
	if got := computeCoinState(plant, def, 99999); got.Available != 9 || got.NextAt != 0 {
		t.Fatalf("capped plant: %#v", got)
	}
	if n := collectAllCoins(plant, def, 99999); n != 9 || plant.CoinCollected != 10 {
		t.Fatalf("harvested %d, lifetime collected %d", n, plant.CoinCollected)
	}
}

func TestCoinLimitAppliesToExistingPlants(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	plant.CoinCollected, plant.CoinBanked, plant.CoinAccrualAt = 12, 9, 2000
	if got := computeCoinState(plant, def, 99999); got.Available != 0 || got.NextAt != 0 || got.Collected != 12 {
		t.Fatalf("existing plant: %#v", got)
	}
}

func TestCollectOneCoinRejectsEmpty(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	before := *plant
	if err := collectOneCoin(plant, def, 1062); err == nil {
		t.Fatal("expected error")
	}
	if *plant != before {
		t.Fatal("plant mutated on failed collect")
	}
}

func TestCollectAllCoins(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	if n := collectAllCoins(plant, def, 1110); n != 10 || plant.CoinCollected != 10 {
		t.Fatalf("got %d collected=%d", n, plant.CoinCollected)
	}
	plant = coinTestPlant()
	if n := collectAllCoins(plant, def, 1062); n != 0 || plant.CoinCollected != 0 {
		t.Fatalf("got %d collected=%d", n, plant.CoinCollected)
	}
}

func TestValidateFlowerCoinFields(t *testing.T) {
	base := FlowerDefinition{SeedItemID: "seed_x", FlowerItemID: "flower_x", GrowSeconds: 10, RewardItemID: "flower_x", RewardQuantity: 1}

	def := base
	def.CoinValue = 2
	out, err := validateFlowerDefinitions([]FlowerDefinition{def})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].CoinIntervalSeconds != 5 || out[0].CoinMaxPending != 10 {
		t.Fatalf("defaults not applied: %#v", out[0])
	}

	for name, mutate := range map[string]func(*FlowerDefinition){
		"value":    func(d *FlowerDefinition) { d.CoinValue = -1 },
		"interval": func(d *FlowerDefinition) { d.CoinIntervalSeconds = -1 },
		"max":      func(d *FlowerDefinition) { d.CoinMaxPending = -1 },
	} {
		d := base
		mutate(&d)
		if _, err := validateFlowerDefinitions([]FlowerDefinition{d}); err == nil {
			t.Fatalf("negative %s accepted", name)
		}
	}
}

func TestFlowerDefinitionsNeedCoinRefresh(t *testing.T) {
	storage := []FlowerDefinition{{SeedItemID: "seed_rose"}}
	file := []FlowerDefinition{{SeedItemID: "seed_rose", CoinValue: 1}}
	if !flowerDefinitionsNeedCoinRefresh(storage, file) {
		t.Fatal("expected refresh when file adds coins")
	}
	storage[0].CoinValue = 1
	if flowerDefinitionsNeedCoinRefresh(storage, file) {
		t.Fatal("unexpected refresh")
	}
}

func TestBundledFlowerCatalogHasCoins(t *testing.T) {
	for _, def := range listFlowerDefinitions() {
		if def.CoinValue < 1 {
			t.Fatalf("%s has no coinValue", def.SeedItemID)
		}
	}
}

func TestDecorateGardenCoinsDoesNotMutate(t *testing.T) {
	now := nowUnixSeconds()
	g := fertilizerGarden(now)
	g.Placements[0].Plant.GrowthStartedAt = now - 1000
	out := decorateGardenCoins(g, now)
	if out.Placements[0].Plant.Coins == nil || out.Placements[0].Plant.Coins.Available != 10 {
		t.Fatalf("missing coins: %#v", out.Placements[0].Plant.Coins)
	}
	if g.Placements[0].Plant.Coins != nil {
		t.Fatal("decorate mutated the source garden")
	}
}

func TestGetPlayerGardenRPCIncludesCoins(t *testing.T) {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")
	now := nowUnixSeconds()
	g := fertilizerGarden(now)
	g.Placements[0].Plant.GrowthStartedAt = now - 1000
	g.Placements[0].Plant.LastCalculatedAt = now - 1000
	gr, _ := json.Marshal(g)
	store := &harvestBugStorage{fertilizerStorage{objects: []*api.StorageObject{{Key: playerGardenKey, Value: string(gr), Version: "g1"}}}}
	raw, err := GetPlayerGardenRPC(ctx, fertilizerLogger{}, nil, store, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"coins":{"available":10`) {
		t.Fatalf("response lacks coins: %s", raw)
	}
	if len(store.writes) == 0 {
		t.Fatal("expected disease tick write to exercise persistence path")
	}
	for _, w := range store.writes {
		if strings.Contains(w.Value, `"coins"`) {
			t.Fatalf("coins persisted: %s", w.Value)
		}
	}
}

func TestCoinAccrualKeepsBankedCoinsWhenClockGoesBack(t *testing.T) {
	plant, def := coinTestPlant(), coinTestDef()
	plant.CoinBanked, plant.CoinAccrualAt = 9, 2000
	if got := computeCoinState(plant, def, 1999).Available; got != 9 {
		t.Fatalf("available %d want 9", got)
	}
	if n := collectAllCoins(plant, def, 1999); n != 9 {
		t.Fatalf("collected %d want 9", n)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// coinStore records MultiUpdate calls and applies them to the in-memory objects.
type coinStore struct {
	harvestBugStorage
	wallets      []*runtime.WalletUpdate
	multiCalls   int
	updateLedger bool
}

func (s *coinStore) MultiUpdate(_ context.Context, _ []*runtime.AccountUpdate, writes []*runtime.StorageWrite, _ []*runtime.StorageDelete, wallets []*runtime.WalletUpdate, updateLedger bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	s.multiCalls++
	s.updateLedger = updateLedger
	s.writes, s.wallets = writes, wallets
	if s.conflict {
		return nil, nil, errors.New("version conflict")
	}
	for _, w := range writes {
		for _, o := range s.objects {
			if o.Key == w.Key {
				o.Value = w.Value
				o.Version = "next"
			}
		}
	}
	var results []*runtime.WalletUpdateResult
	for _, wu := range wallets {
		results = append(results, &runtime.WalletUpdateResult{Updated: map[string]int64{"coin": 100 + wu.Changeset["coin"]}})
	}
	return nil, results, nil
}

// withRoseCoinValue makes seed_rose worth value coins per pending coin (with optional base harvest coinReward).
func withRoseCoinValue(t *testing.T, value int) {
	withRoseCoinRewards(t, value, 0)
}

func withRoseCoinRewards(t *testing.T, pendingValue int, harvestCoinReward int) {
	old := listFlowerDefinitions()
	t.Cleanup(func() { setFlowerDefinitions(old) })
	defs := listFlowerDefinitions()
	for i := range defs {
		if defs[i].SeedItemID == "seed_rose" {
			defs[i].CoinValue = pendingValue
			defs[i].CoinReward = harvestCoinReward
		}
	}
	setFlowerDefinitions(defs)
}

func newCoinStore(t *testing.T, mutate func(*PotPlant), now int64) (*coinStore, PlayerGarden) {
	t.Helper()
	g := fertilizerGarden(now)
	plant := g.Placements[0].Plant
	plant.GrowthStartedAt = now - 1000 // long past ready: 10 coins pending
	if mutate != nil {
		mutate(plant)
	}
	gr, _ := json.Marshal(g)
	inv, _ := json.Marshal(PlayerInventory{Items: []InventoryItemStack{}})
	store := &coinStore{harvestBugStorage: harvestBugStorage{fertilizerStorage{objects: []*api.StorageObject{
		{Key: playerGardenKey, Value: string(gr), Version: "g1"},
		{Key: playerInventoryKey, Value: string(inv), Version: "i1"},
		{Key: playerStateKey, Value: `{"level":1,"exp":0,"walletMigrated":true}`, Version: "r1"},
	}}}}
	return store, g
}

func TestCollectFlowerCoinRPC(t *testing.T) {
	withRoseCoinValue(t, 3)
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	cases := []struct {
		name     string
		mutate   func(*PotPlant)
		planted  func(PlayerGarden) int64
		expected int
		conflict bool
		wantErr  bool
		granted  int
	}{
		{name: "success", granted: 3},
		{name: "retry", mutate: func(p *PotPlant) { p.CoinCollected = 1 }, expected: 0, granted: 0},
		{name: "stale plant", planted: func(g PlayerGarden) int64 { return g.Placements[0].Plant.PlantedAt - 1 }, wantErr: true},
		{name: "future expected", expected: 5, wantErr: true},
		{name: "empty", mutate: func(p *PotPlant) { p.GrowthStartedAt = nowUnixSeconds() }, wantErr: true},
		{name: "conflict", conflict: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := nowUnixSeconds()
			store, g := newCoinStore(t, tc.mutate, now)
			store.conflict = tc.conflict
			planted := g.Placements[0].Plant.PlantedAt
			if tc.planted != nil {
				planted = tc.planted(g)
			}
			before := store.objects[0].Value
			payload := fmt.Sprintf(`{"slotId":"0_0","plantedAt":%d,"expectedCollected":%d}`, planted, tc.expected)
			raw, err := CollectFlowerCoinRPC(ctx, fertilizerLogger{}, nil, store, payload)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %s", raw)
				}
				if store.objects[0].Value != before {
					t.Fatal("garden changed on rejected collect")
				}
				if !tc.conflict && store.multiCalls != 0 {
					t.Fatal("rejected collect wrote state")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var resp collectFlowerCoinResponse
			if err := json.Unmarshal([]byte(raw), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.Granted != tc.granted {
				t.Fatalf("granted %d want %d: %s", resp.Granted, tc.granted, raw)
			}
			coins := resp.Garden.Placements[0].Plant.Coins
			if coins == nil {
				t.Fatalf("response lacks coins: %s", raw)
			}
			if tc.granted == 0 {
				if store.multiCalls != 0 {
					t.Fatal("retry wrote state or granted coins")
				}
				if coins.Collected != 1 {
					t.Fatalf("retry snapshot wrong: %#v", coins)
				}
				return
			}
			if store.updateLedger {
				t.Fatal("per-coin collect must not write a wallet ledger row")
			}
			if store.multiCalls != 1 || len(store.wallets) != 1 || store.wallets[0].Changeset["coin"] != 3 {
				t.Fatalf("wallet not credited: %#v", store.wallets)
			}
			if len(store.writes) != 1 || store.writes[0].Key != playerGardenKey || store.writes[0].Version != "g1" {
				t.Fatalf("garden write missing version check: %#v", store.writes)
			}
			var persisted PlayerGarden
			if err := json.Unmarshal([]byte(store.objects[0].Value), &persisted); err != nil {
				t.Fatal(err)
			}
			if persisted.Placements[0].Plant.CoinCollected != 1 || persisted.Placements[0].Plant.Coins != nil {
				t.Fatalf("persisted plant wrong: %s", store.objects[0].Value)
			}
			if coins.Available != 9 || coins.Collected != 1 || resp.Resources.Coin != 103 {
				t.Fatalf("response wrong: %s", raw)
			}
		})
	}
}

func TestHarvestCollectsAllCoins(t *testing.T) {
	withRoseCoinValue(t, 3)
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	t.Run("ten coins", func(t *testing.T) {
		store, _ := newCoinStore(t, nil, nowUnixSeconds())
		raw, err := HarvestPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_0"}`)
		if err != nil {
			t.Fatal(err)
		}
		var resp harvestPlantResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.CoinReward == nil || resp.CoinReward.Count != 10 || resp.CoinReward.Amount != 30 {
			t.Fatalf("coinReward wrong: %s", raw)
		}
		if len(store.wallets) != 1 || store.wallets[0].Changeset["coin"] != 30 || resp.Resources.Coin != 130 {
			t.Fatalf("wallet not credited: %#v / %s", store.wallets, raw)
		}
		if len(store.writes) != 3 || store.writes[0].Version != "i1" || store.writes[1].Version != "g1" || store.writes[2].Version != "r1" {
			t.Fatalf("missing atomic version checks: %#v", store.writes)
		}
	})

	t.Run("zero coins", func(t *testing.T) {
		now := nowUnixSeconds()
		store, _ := newCoinStore(t, func(p *PotPlant) { p.GrowthStartedAt = now - 60 }, now)
		raw, err := HarvestPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_0"}`)
		if err != nil {
			t.Fatal(err)
		}
		var resp harvestPlantResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.CoinReward != nil || len(store.wallets) != 0 {
			t.Fatalf("zero-coin harvest touched wallet: %s / %#v", raw, store.wallets)
		}
	})

	t.Run("stale plantedAt", func(t *testing.T) {
		store, g := newCoinStore(t, nil, nowUnixSeconds())
		payload := fmt.Sprintf(`{"slotId":"0_0","plantedAt":%d}`, g.Placements[0].Plant.PlantedAt-1)
		if _, err := HarvestPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, payload); err == nil {
			t.Fatal("stale harvest accepted")
		}
		if store.multiCalls != 0 || len(store.writes) != 0 {
			t.Fatal("stale harvest wrote state")
		}
	})
}

func TestHarvestGrantsFixedCoinRewardAndPendingCoins(t *testing.T) {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	t.Run("fixed coin reward without pending coins", func(t *testing.T) {
		withRoseCoinRewards(t, 3, 100)
		now := nowUnixSeconds()
		store, _ := newCoinStore(t, func(p *PotPlant) { p.GrowthStartedAt = now - 60 }, now)
		raw, err := HarvestPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_0"}`)
		if err != nil {
			t.Fatal(err)
		}
		var resp harvestPlantResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Reward.CoinReward != 100 {
			t.Fatalf("expected reward.coinReward=100, got %s", raw)
		}
		if resp.CoinReward != nil {
			t.Fatalf("expected no pending coinReward, got %s", raw)
		}
		if len(store.wallets) != 1 || store.wallets[0].Changeset["coin"] != 100 || resp.Resources.Coin != 200 {
			t.Fatalf("wallet not credited with fixed coin reward: %#v / %s", store.wallets, raw)
		}
	})

	t.Run("fixed coin reward combined with pending coins", func(t *testing.T) {
		withRoseCoinRewards(t, 3, 100)
		store, _ := newCoinStore(t, nil, nowUnixSeconds())
		raw, err := HarvestPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_0"}`)
		if err != nil {
			t.Fatal(err)
		}
		var resp harvestPlantResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Reward.CoinReward != 100 {
			t.Fatalf("expected reward.coinReward=100, got %s", raw)
		}
		if resp.CoinReward == nil || resp.CoinReward.Count != 10 || resp.CoinReward.Amount != 30 {
			t.Fatalf("expected pending coinReward 10/30, got %s", raw)
		}
		if len(store.wallets) != 1 || store.wallets[0].Changeset["coin"] != 130 || resp.Resources.Coin != 230 {
			t.Fatalf("wallet not credited with combined coin reward: %#v / %s", store.wallets, raw)
		}
	})
}

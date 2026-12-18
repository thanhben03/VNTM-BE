package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

type cloudUnlockLogger struct{ runtime.Logger }

func (cloudUnlockLogger) Info(string, ...interface{})  {}
func (cloudUnlockLogger) Error(string, ...interface{}) {}

type cloudUnlockStore struct {
	runtime.NakamaModule
	resources   PlayerResources
	cloudLayers PlayerCloudLayers
	inventory   PlayerInventory
	coin        int64
	gem         int64
	writeErr    error
	writes      []*runtime.StorageWrite
}

func (s *cloudUnlockStore) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	out := make([]*api.StorageObject, 0, len(reads))
	for _, r := range reads {
		switch r.Key {
		case playerStateKey:
			res := s.resources
			res.WalletMigrated = true
			raw, err := json.Marshal(res)
			if err != nil {
				return nil, err
			}
			out = append(out, &api.StorageObject{Key: playerStateKey, Value: string(raw), Version: "res-v1"})
		case playerCloudLayersKey:
			raw, err := json.Marshal(s.cloudLayers)
			if err != nil {
				return nil, err
			}
			out = append(out, &api.StorageObject{Key: playerCloudLayersKey, Value: string(raw), Version: "cl-v1"})
		case playerInventoryKey:
			raw, err := json.Marshal(s.inventory)
			if err != nil {
				return nil, err
			}
			out = append(out, &api.StorageObject{Key: playerInventoryKey, Value: string(raw), Version: "inv-v1"})
		}
	}
	return out, nil
}

func (s *cloudUnlockStore) AccountGetId(context.Context, string) (*api.Account, error) {
	return &api.Account{Wallet: fmt.Sprintf(`{"coin":%d,"gem":%d}`, s.coin, s.gem)}, nil
}

func (s *cloudUnlockStore) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	if s.writeErr != nil {
		return nil, s.writeErr
	}
	s.writes = writes
	for _, w := range writes {
		switch w.Key {
		case playerCloudLayersKey:
			var cl PlayerCloudLayers
			if err := json.Unmarshal([]byte(w.Value), &cl); err != nil {
				return nil, err
			}
			s.cloudLayers = cl
		case playerInventoryKey:
			var inv PlayerInventory
			if err := json.Unmarshal([]byte(w.Value), &inv); err != nil {
				return nil, err
			}
			s.inventory = inv
		case playerStateKey:
			var res PlayerResources
			if err := json.Unmarshal([]byte(w.Value), &res); err != nil {
				return nil, err
			}
			s.resources = res
		}
	}
	return nil, nil
}

func TestParseCloudUnlockConfigBundledAndValidation(t *testing.T) {
	raw, err := os.ReadFile("cloud_unlock_config.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseCloudUnlockConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxLayers != 12 || len(cfg.Layers) != 11 {
		t.Fatalf("expected 12 maxLayers and 11 rules, got max=%d len=%d", cfg.MaxLayers, len(cfg.Layers))
	}

	for name, bad := range map[string]string{
		"maxLayers too small": `{"maxLayers":1,"layers":[]}`,
		"missing layer":       `{"maxLayers":3,"layers":[{"layerNumber":2,"requiredLevel":2,"requiredItems":[{"itemId":"vienngocthan","quantity":1}]}]}`,
		"duplicate layer":     `{"maxLayers":2,"layers":[{"layerNumber":2,"requiredLevel":2,"requiredItems":[{"itemId":"vienngocthan","quantity":1}]},{"layerNumber":2,"requiredLevel":3,"requiredItems":[{"itemId":"vienngocthan","quantity":1}]}]}`,
		"bad requiredLevel":   `{"maxLayers":2,"layers":[{"layerNumber":2,"requiredLevel":0,"requiredItems":[{"itemId":"vienngocthan","quantity":1}]}]}`,
		"empty requiredItems": `{"maxLayers":2,"layers":[{"layerNumber":2,"requiredLevel":2,"requiredItems":[]}]}`,
		"bad item quantity":   `{"maxLayers":2,"layers":[{"layerNumber":2,"requiredLevel":2,"requiredItems":[{"itemId":"vienngocthan","quantity":0}]}]}`,
		"duplicate itemId":    `{"maxLayers":2,"layers":[{"layerNumber":2,"requiredLevel":2,"requiredItems":[{"itemId":"vienngocthan","quantity":1},{"itemId":"vienngocthan","quantity":2}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseCloudUnlockConfig([]byte(bad)); err == nil {
				t.Fatalf("expected error for %s", name)
			}
		})
	}
}

func TestGetCloudUnlockConfigAndPlayerCloudLayersRPC(t *testing.T) {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	cfgRaw, err := GetCloudUnlockConfigRPC(ctx, cloudUnlockLogger{}, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var cfg CloudUnlockConfig
	if err := json.Unmarshal([]byte(cfgRaw), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MaxLayers != 12 || len(cfg.Layers) != 11 {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	store := &cloudUnlockStore{cloudLayers: PlayerCloudLayers{UnlockedCount: 3}}
	clRaw, err := GetPlayerCloudLayersRPC(ctx, cloudUnlockLogger{}, nil, store, "")
	if err != nil {
		t.Fatal(err)
	}
	var clResp PlayerCloudLayersResponse
	if err := json.Unmarshal([]byte(clRaw), &clResp); err != nil {
		t.Fatal(err)
	}
	if clResp.UnlockedCount != 3 || clResp.MaxLayers != 12 {
		t.Fatalf("unexpected cloud layers response: %+v", clResp)
	}
}

func TestUnlockNextCloudLayerRPC(t *testing.T) {
	oldCfg := getCloudUnlockConfig()
	t.Cleanup(func() { setCloudUnlockConfig(oldCfg) })

	setCloudUnlockConfig(CloudUnlockConfig{
		MaxLayers: 3,
		Layers: []CloudLayerUnlockRule{
			{
				LayerNumber:   2,
				RequiredLevel: 2,
				RequiredItems: []CloudUnlockItemRequirement{
					{ItemID: "vienngocthan", Quantity: 1},
				},
			},
			{
				LayerNumber:   3,
				RequiredLevel: 5,
				RequiredItems: []CloudUnlockItemRequirement{
					{ItemID: "vienngocthan", Quantity: 1},
					{ItemID: "flower_rose", Quantity: 3},
				},
			},
		},
	})

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	t.Run("rejects when level too low", func(t *testing.T) {
		store := &cloudUnlockStore{
			resources:   PlayerResources{Level: 1, UnlockedCloudLayers: 1},
			cloudLayers: PlayerCloudLayers{UnlockedCount: 1},
			inventory:   PlayerInventory{Items: []InventoryItemStack{{ItemID: "vienngocthan", Quantity: 1}}},
		}
		_, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, "")
		if err == nil || !strings.Contains(err.Error(), "player level is too low") || len(store.writes) != 0 {
			t.Fatalf("expected level error without writes, err=%v writes=%d", err, len(store.writes))
		}
	})

	t.Run("rejects when missing item", func(t *testing.T) {
		store := &cloudUnlockStore{
			resources:   PlayerResources{Level: 5, UnlockedCloudLayers: 1},
			cloudLayers: PlayerCloudLayers{UnlockedCount: 1},
			inventory:   defaultPlayerInventory(),
		}
		_, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, "")
		if err == nil || !strings.Contains(err.Error(), "not enough required items") || len(store.writes) != 0 {
			t.Fatalf("expected missing item error without writes, err=%v writes=%d", err, len(store.writes))
		}
	})

	t.Run("unlocks layer 2 and consumes vienngocthan atomically", func(t *testing.T) {
		store := &cloudUnlockStore{
			resources:   PlayerResources{Level: 2, UnlockedCloudLayers: 1},
			cloudLayers: PlayerCloudLayers{UnlockedCount: 1},
			inventory:   PlayerInventory{Items: []InventoryItemStack{{ItemID: "vienngocthan", Quantity: 1}, {ItemID: "seed_rose", Quantity: 4}}},
			coin:        500,
			gem:         10,
		}
		raw, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, "")
		if err != nil {
			t.Fatal(err)
		}
		var resp UnlockNextCloudLayerResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.UnlockedCount != 2 || resp.MaxLayers != 3 || resp.Resources.UnlockedCloudLayers != 2 || resp.Resources.Coin != 500 {
			t.Fatalf("unexpected response: %s", raw)
		}
		if InventoryItemQuantity(store.inventory, "vienngocthan") != 0 || InventoryItemQuantity(store.inventory, "seed_rose") != 4 {
			t.Fatalf("unexpected inventory after unlock: %+v", store.inventory)
		}
		if len(store.writes) != 3 {
			t.Fatalf("expected 3 atomic writes (cloud_layers, inventory, resources), got %d", len(store.writes))
		}
		for _, w := range store.writes {
			if w.Version == "" {
				t.Fatalf("expected version-checked write for key %s", w.Key)
			}
		}
	})

	t.Run("multi-item requirement rejects if one item missing then succeeds when all present", func(t *testing.T) {
		store := &cloudUnlockStore{
			resources:   PlayerResources{Level: 5, UnlockedCloudLayers: 2},
			cloudLayers: PlayerCloudLayers{UnlockedCount: 2},
			inventory: PlayerInventory{Items: []InventoryItemStack{
				{ItemID: "vienngocthan", Quantity: 1},
				{ItemID: "flower_rose", Quantity: 2},
			}},
		}
		if _, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, ""); err == nil || len(store.writes) != 0 {
			t.Fatalf("expected rejection when flower_rose < 3, err=%v writes=%d", err, len(store.writes))
		}

		store.inventory.Items[1].Quantity = 5
		raw, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, "")
		if err != nil {
			t.Fatalf("expected multi-item unlock to succeed: %v", err)
		}
		var resp UnlockNextCloudLayerResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.UnlockedCount != 3 || InventoryItemQuantity(store.inventory, "vienngocthan") != 0 || InventoryItemQuantity(store.inventory, "flower_rose") != 2 {
			t.Fatalf("unexpected state after multi-item unlock: resp=%s inv=%+v", raw, store.inventory)
		}
	})

	t.Run("rejects when already at max layers", func(t *testing.T) {
		store := &cloudUnlockStore{
			resources:   PlayerResources{Level: 99, UnlockedCloudLayers: 3},
			cloudLayers: PlayerCloudLayers{UnlockedCount: 3},
			inventory:   PlayerInventory{Items: []InventoryItemStack{{ItemID: "vienngocthan", Quantity: 1}}},
		}
		_, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, "")
		if err == nil || !strings.Contains(err.Error(), "max cloud layers reached") || len(store.writes) != 0 {
			t.Fatalf("expected max layers error without writes, err=%v writes=%d", err, len(store.writes))
		}
	})

	t.Run("propagates version conflict error without mutating state", func(t *testing.T) {
		store := &cloudUnlockStore{
			resources:   PlayerResources{Level: 2, UnlockedCloudLayers: 1},
			cloudLayers: PlayerCloudLayers{UnlockedCount: 1},
			inventory:   PlayerInventory{Items: []InventoryItemStack{{ItemID: "vienngocthan", Quantity: 1}}},
			writeErr:    errors.New("version check failed"),
		}
		if _, err := UnlockNextCloudLayerRPC(ctx, cloudUnlockLogger{}, nil, store, ""); err == nil {
			t.Fatal("expected storage write error")
		}
		if store.cloudLayers.UnlockedCount != 1 || InventoryItemQuantity(store.inventory, "vienngocthan") != 1 {
			t.Fatalf("state mutated on write failure: cl=%+v inv=%+v", store.cloudLayers, store.inventory)
		}
	})
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

type petShopStore struct {
	runtime.NakamaModule
	level         int
	unlockedLayer int
	inventory     PlayerInventory
	pets          PlayerPets
	coin          int64
	gem           int64
	writes        []*runtime.StorageWrite
	wallets       []*runtime.WalletUpdate
}

func (s *petShopStore) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	out := make([]*api.StorageObject, 0, len(reads))
	for _, r := range reads {
		switch r.Key {
		case playerStateKey:
			out = append(out, &api.StorageObject{
				Key:     playerStateKey,
				Value:   fmt.Sprintf(`{"level":%d,"walletMigrated":true}`, s.level),
				Version: "resources-v1",
			})
		case playerInventoryKey:
			raw, err := json.Marshal(s.inventory)
			if err != nil {
				return nil, err
			}
			out = append(out, &api.StorageObject{Key: playerInventoryKey, Value: string(raw), Version: "inventory-v1"})
		case playerPetsKey:
			raw, err := json.Marshal(s.pets)
			if err != nil {
				return nil, err
			}
			out = append(out, &api.StorageObject{Key: playerPetsKey, Value: string(raw), Version: "pets-v1"})
		case playerCloudLayersKey:
			out = append(out, &api.StorageObject{
				Key:     playerCloudLayersKey,
				Value:   fmt.Sprintf(`{"unlockedCount":%d}`, s.unlockedLayer),
				Version: "layers-v1",
			})
		}
	}
	return out, nil
}

func (s *petShopStore) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	s.writes = writes
	for _, w := range writes {
		switch w.Key {
		case playerInventoryKey:
			var inv PlayerInventory
			if err := json.Unmarshal([]byte(w.Value), &inv); err != nil {
				return nil, err
			}
			s.inventory = inv
		case playerPetsKey:
			var pets PlayerPets
			if err := json.Unmarshal([]byte(w.Value), &pets); err != nil {
				return nil, err
			}
			s.pets = pets
		}
	}
	return nil, nil
}

func (s *petShopStore) AccountGetId(context.Context, string) (*api.Account, error) {
	return &api.Account{Wallet: fmt.Sprintf(`{"coin":%d,"gem":%d}`, s.coin, s.gem)}, nil
}

func (s *petShopStore) MultiUpdate(_ context.Context, _ []*runtime.AccountUpdate, writes []*runtime.StorageWrite, _ []*runtime.StorageDelete, wallets []*runtime.WalletUpdate, _ bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	s.writes = writes
	s.wallets = wallets
	for _, w := range writes {
		if w.Key == playerInventoryKey {
			var inv PlayerInventory
			if err := json.Unmarshal([]byte(w.Value), &inv); err != nil {
				return nil, nil, err
			}
			s.inventory = inv
		}
	}
	if len(wallets) > 0 {
		s.coin += wallets[0].Changeset["coin"]
		s.gem += wallets[0].Changeset["gem"]
	}
	return nil, []*runtime.WalletUpdateResult{{Updated: map[string]int64{"coin": s.coin, "gem": s.gem}}}, nil
}

func TestPetShopCatalogAndDetail(t *testing.T) {
	raw, err := os.ReadFile("shop_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	defs, err := parseShopItemDefinitions(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateShopPetReferences(defs, currentPetCatalog()); err != nil {
		t.Fatalf("shop_catalog pet references invalid: %v", err)
	}

	pets := listShopItemDefinitionsForCategoryFrom(defs, "pet")
	if len(pets) != 6 {
		t.Fatalf("expected 6 pets in shop_catalog.json, got %d", len(pets))
	}
	for _, def := range pets {
		if def.Disabled {
			t.Fatalf("pet %s should be enabled", def.ShopItemID)
		}
		if !isPetItemID(def.GrantItemID) {
			t.Fatalf("unknown pet %s", def.GrantItemID)
		}
		detail := shopItemDefinitionWithDetailText(def)
		if !strings.Contains(detail.DetailMainText, "Độ hiếm:") || !strings.Contains(detail.DetailMainText, fmt.Sprintf("Cấp độ: <color=#FF66FF>%d</color>", normalizedRequiredLevel(def.RequiredLevel))) {
			t.Fatalf("unexpected pet detail main text for %s: %q", def.ShopItemID, detail.DetailMainText)
		}
		if !strings.Contains(detail.DetailSideText, "Mô tả:") {
			t.Fatalf("unexpected pet detail side text for %s: %q", def.ShopItemID, detail.DetailSideText)
		}
	}

	old := listShopItemDefinitions()
	t.Cleanup(func() { setShopItemDefinitions(old) })
	setShopItemDefinitions(defs)

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")
	store := &petShopStore{level: 10, coin: 10000, gem: 100, inventory: defaultPlayerInventory(), pets: defaultPlayerPets()}
	response, err := GetShopCatalogRPC(ctx, fertilizerLogger{}, nil, store, `{"category":"pet","page":1,"pageSize":12}`)
	if err != nil {
		t.Fatal(err)
	}
	var catalog shopCatalogResponse
	if err := json.Unmarshal([]byte(response), &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.Pagination.Total != 6 || len(catalog.Items["pet"]) != 6 {
		t.Fatalf("unexpected pet shop catalog response: %s", response)
	}
}

func TestPetShopPurchaseMultipleAndPlaceOnDifferentLayers(t *testing.T) {
	old := listShopItemDefinitions()
	t.Cleanup(func() { setShopItemDefinitions(old) })
	setShopItemDefinitions([]ShopItemDefinition{
		{
			ShopItemID:    "pet_fox",
			GrantType:     shopGrantTypePet,
			GrantItemID:   "pet_fox",
			NameItem:      "Fox",
			Quantity:      1,
			CoinPrice:     2500,
			GemPrice:      30,
			RequiredLevel: 5,
		},
		{
			ShopItemID:    "pet_unknown",
			GrantType:     shopGrantTypePet,
			GrantItemID:   "pet_nonexistent",
			NameItem:      "Bad Pet",
			Quantity:      1,
			CoinPrice:     100,
			RequiredLevel: 1,
		},
	})

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	// Reject unknown pet even if forced into shop definitions.
	badStore := &petShopStore{level: 10, coin: 10000, gem: 100, inventory: defaultPlayerInventory(), pets: defaultPlayerPets()}
	if _, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, badStore, `{"shopItemId":"pet_unknown","currency":"coin","quantity":1}`); err == nil || len(badStore.writes) != 0 {
		t.Fatalf("expected unknown pet purchase to fail without writes, err=%v writes=%d", err, len(badStore.writes))
	}

	// Reject low player level.
	lowStore := &petShopStore{level: 4, coin: 10000, gem: 100, inventory: defaultPlayerInventory(), pets: defaultPlayerPets()}
	if _, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, lowStore, `{"shopItemId":"pet_fox","currency":"coin","quantity":1}`); err == nil || len(lowStore.writes) != 0 {
		t.Fatalf("expected low-level pet purchase to fail, err=%v", err)
	}

	// Buy 2 copies with coin, then 1 copy with gem (total 3 copies in inventory).
	store := &petShopStore{level: 5, unlockedLayer: 3, coin: 10000, gem: 100, inventory: defaultPlayerInventory(), pets: defaultPlayerPets()}
	raw, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"pet_fox","currency":"coin","quantity":2}`)
	if err != nil {
		t.Fatalf("buy 2 pet_fox with coin: %v", err)
	}
	var resp purchaseShopItemResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Purchase.GrantType != shopGrantTypePet || resp.Purchase.Quantity != 2 || resp.Purchase.Price != 5000 || store.coin != 5000 {
		t.Fatalf("unexpected coin purchase result: %s (coin=%d)", raw, store.coin)
	}

	raw, err = PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"pet_fox","currency":"gem","quantity":1}`)
	if err != nil {
		t.Fatalf("buy 1 pet_fox with gem: %v", err)
	}
	if store.gem != 70 || len(store.inventory.Items) != 1 || store.inventory.Items[0].ItemID != "pet_fox" || store.inventory.Items[0].Quantity != 3 {
		t.Fatalf("unexpected state after gem purchase: gem=%d inv=%+v", store.gem, store.inventory)
	}

	// Place the same pet type on two different cloud layers (layer 0 and layer 2).
	for _, layer := range []int{0, 2} {
		if _, err := PlacePetOnLayerRPC(ctx, fertilizerLogger{}, nil, store, fmt.Sprintf(`{"layerIndex":%d,"itemId":"pet_fox"}`, layer)); err != nil {
			t.Fatalf("place pet_fox on layer %d: %v", layer, err)
		}
	}
	if len(store.pets.Placements) != 2 || store.inventory.Items[0].Quantity != 1 {
		t.Fatalf("expected 2 placed + 1 remaining in inventory, got placements=%+v inv=%+v", store.pets.Placements, store.inventory)
	}
}

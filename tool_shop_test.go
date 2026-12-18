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

type toolShopStore struct {
	runtime.NakamaModule
	level     int
	inventory PlayerInventory
	coin      int64
	gem       int64
	writes    []*runtime.StorageWrite
	wallets   []*runtime.WalletUpdate
}

func (s *toolShopStore) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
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
		}
	}
	return out, nil
}

func (s *toolShopStore) AccountGetId(context.Context, string) (*api.Account, error) {
	return &api.Account{Wallet: fmt.Sprintf(`{"coin":%d,"gem":%d}`, s.coin, s.gem)}, nil
}

func (s *toolShopStore) MultiUpdate(_ context.Context, _ []*runtime.AccountUpdate, writes []*runtime.StorageWrite, _ []*runtime.StorageDelete, wallets []*runtime.WalletUpdate, _ bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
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

func TestToolShopCatalogAndDetail(t *testing.T) {
	raw, err := os.ReadFile("shop_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	defs, err := parseShopItemDefinitions(raw)
	if err != nil {
		t.Fatal(err)
	}

	tools := listShopItemDefinitionsForCategoryFrom(defs, "tool")
	if len(tools) < 1 {
		t.Fatalf("expected at least 1 tool in shop_catalog.json, got %d", len(tools))
	}

	var foundPesticide bool
	for _, def := range tools {
		if def.GrantType != shopGrantTypeTool {
			t.Fatalf("expected grantType tool, got %q", def.GrantType)
		}
		if def.GrantItemID == "item_pesticide" {
			foundPesticide = true
		}
		detail := shopItemDefinitionWithDetailText(def)
		if detail.DetailMainText == "" {
			t.Fatalf("expected detailMainText for %s", def.ShopItemID)
		}
		if !strings.Contains(detail.DetailSideText, fmt.Sprintf("Cấp độ yêu cầu: %d", normalizedRequiredLevel(def.RequiredLevel))) {
			t.Fatalf("expected required level in detailSideText for %s: %q", def.ShopItemID, detail.DetailSideText)
		}
	}
	if !foundPesticide {
		t.Fatal("expected item_pesticide offer in tool category")
	}

	old := listShopItemDefinitions()
	t.Cleanup(func() { setShopItemDefinitions(old) })
	setShopItemDefinitions(defs)

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")
	store := &toolShopStore{level: 1, coin: 10000, gem: 100, inventory: defaultPlayerInventory()}
	response, err := GetShopCatalogRPC(ctx, fertilizerLogger{}, nil, store, `{"category":"tool","page":1,"pageSize":12}`)
	if err != nil {
		t.Fatal(err)
	}
	var catalog shopCatalogResponse
	if err := json.Unmarshal([]byte(response), &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.Pagination.Total != len(tools) || len(catalog.Items["tool"]) != len(tools) {
		t.Fatalf("unexpected tool shop catalog response: %s", response)
	}
}

func TestToolShopValidationRejectsInvalidMaxOwned(t *testing.T) {
	if _, err := parseShopItemDefinitions([]byte(`{
		"items": {
			"tool": [
				{
					"shopItemId": "bad_negative_limit",
					"grantType": "tool",
					"grantItemId": "tool_bad",
					"quantity": 1,
					"coinPrice": 100,
					"maxOwned": -1
				}
			]
		}
	}`)); err == nil {
		t.Fatal("expected negative maxOwned error")
	}

	if _, err := parseShopItemDefinitions([]byte(`{
		"items": {
			"tool": [
				{
					"shopItemId": "bad_pack_gt_limit",
					"grantType": "tool",
					"grantItemId": "tool_bad",
					"quantity": 2,
					"coinPrice": 100,
					"maxOwned": 1
				}
			]
		}
	}`)); err == nil {
		t.Fatal("expected quantity > maxOwned validation error")
	}
}

func TestToolShopPurchaseLimits(t *testing.T) {
	old := listShopItemDefinitions()
	t.Cleanup(func() { setShopItemDefinitions(old) })
	setShopItemDefinitions([]ShopItemDefinition{
		{
			ShopItemID:    "tool_golden_can",
			GrantType:     shopGrantTypeTool,
			GrantItemID:   "tool_golden_can",
			NameItem:      "Bình tưới vàng",
			Quantity:      1,
			CoinPrice:     1000,
			GemPrice:      10,
			RequiredLevel: 1,
			MaxOwned:      1,
			Summary:       "Bình tưới vĩnh viễn.",
			Desc:          "Chỉ mua 1 lần.",
		},
		{
			ShopItemID:    "tool_pesticide",
			GrantType:     shopGrantTypeTool,
			GrantItemID:   "item_pesticide",
			NameItem:      "Thuốc trừ sâu",
			Quantity:      1,
			CoinPrice:     150,
			GemPrice:      2,
			RequiredLevel: 1,
			MaxOwned:      5,
			Summary:       "Diệt sâu bệnh.",
			Desc:          "Tối đa 5 chai.",
		},
		{
			ShopItemID:    "tool_unlimited",
			GrantType:     shopGrantTypeTool,
			GrantItemID:   "tool_unlimited",
			NameItem:      "Vật phẩm không giới hạn",
			Quantity:      1,
			CoinPrice:     50,
			RequiredLevel: 1,
			MaxOwned:      0,
		},
	})

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player")

	t.Run("one-time tool succeeds once then rejects duplicate", func(t *testing.T) {
		store := &toolShopStore{level: 1, coin: 5000, gem: 50, inventory: defaultPlayerInventory()}

		// Buying quantity 2 when maxOwned is 1 must fail without writes.
		if _, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_golden_can","currency":"coin","quantity":2}`); err == nil || len(store.writes) != 0 || len(store.wallets) != 0 {
			t.Fatalf("expected quantity 2 for unique tool to fail without writes, err=%v", err)
		}

		// First buy of quantity 1 succeeds.
		raw, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_golden_can","currency":"coin","quantity":1}`)
		if err != nil {
			t.Fatalf("first buy failed: %v", err)
		}
		var resp purchaseShopItemResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Purchase.GrantType != shopGrantTypeTool || InventoryItemQuantity(store.inventory, "tool_golden_can") != 1 || store.coin != 4000 {
			t.Fatalf("unexpected first purchase result: %s inv=%+v coin=%d", raw, store.inventory, store.coin)
		}

		// Second buy must fail with "item already owned" and no writes.
		store.writes = nil
		store.wallets = nil
		_, err = PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_golden_can","currency":"coin","quantity":1}`)
		if err == nil || !strings.Contains(err.Error(), "item already owned") || len(store.writes) != 0 || len(store.wallets) != 0 {
			t.Fatalf("expected duplicate buy rejection with no writes, err=%v writes=%d wallets=%d", err, len(store.writes), len(store.wallets))
		}
	})

	t.Run("capped consumable tool enforces maxOwned", func(t *testing.T) {
		store := &toolShopStore{
			level:     1,
			coin:      5000,
			gem:       50,
			inventory: PlayerInventory{Items: []InventoryItemStack{{ItemID: "item_pesticide", Quantity: 3}}},
		}

		// 3 + 3 > 5 -> reject.
		_, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_pesticide","currency":"coin","quantity":3}`)
		if err == nil || !strings.Contains(err.Error(), "exceeds item max owned limit") || len(store.writes) != 0 {
			t.Fatalf("expected exceed cap rejection, err=%v writes=%d", err, len(store.writes))
		}

		// 3 + 2 == 5 -> succeed.
		if _, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_pesticide","currency":"coin","quantity":2}`); err != nil {
			t.Fatalf("expected exact cap buy to succeed: %v", err)
		}
		if InventoryItemQuantity(store.inventory, "item_pesticide") != 5 {
			t.Fatalf("expected 5 pesticides, got %+v", store.inventory)
		}

		// Already at cap (5/5) -> reject.
		store.writes = nil
		_, err = PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_pesticide","currency":"coin","quantity":1}`)
		if err == nil || !strings.Contains(err.Error(), "max owned limit reached") || len(store.writes) != 0 {
			t.Fatalf("expected cap reached rejection, err=%v writes=%d", err, len(store.writes))
		}
	})

	t.Run("unlimited tool allows buying freely", func(t *testing.T) {
		store := &toolShopStore{
			level:     1,
			coin:      5000,
			inventory: PlayerInventory{Items: []InventoryItemStack{{ItemID: "tool_unlimited", Quantity: 100}}},
		}
		if _, err := PurchaseShopItemRPC(ctx, fertilizerLogger{}, nil, store, `{"shopItemId":"tool_unlimited","currency":"coin","quantity":10}`); err != nil {
			t.Fatalf("expected unlimited buy to succeed: %v", err)
		}
		if InventoryItemQuantity(store.inventory, "tool_unlimited") != 110 {
			t.Fatalf("expected 110 items, got %+v", store.inventory)
		}
	})

	t.Run("tool detail text shows ownership limit", func(t *testing.T) {
		onceDetail := shopItemDefinitionWithDetailText(listShopItemDefinitions()[0])
		if !strings.Contains(onceDetail.DetailSideText, "chỉ mua 1 lần") {
			t.Fatalf("expected single-purchase note in detail: %q", onceDetail.DetailSideText)
		}
		cappedDetail := shopItemDefinitionWithDetailText(listShopItemDefinitions()[1])
		if !strings.Contains(cappedDetail.DetailSideText, "tối đa 5") {
			t.Fatalf("expected maxOwned note in detail: %q", cappedDetail.DetailSideText)
		}
	})
}

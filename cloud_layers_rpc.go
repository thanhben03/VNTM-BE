package main

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/heroiclabs/nakama-common/runtime"
)

type PlayerCloudLayersResponse struct {
	UnlockedCount int `json:"unlockedCount"`
	MaxLayers     int `json:"maxLayers"`
}

type UnlockNextCloudLayerResponse struct {
	UnlockedCount int                  `json:"unlockedCount"`
	MaxLayers     int                  `json:"maxLayers"`
	Inventory     PlayerInventory      `json:"inventory"`
	Resources     PlayerResources      `json:"resources"`
	ConsumedItems []InventoryItemStack `json:"consumedItems"`
}

// GetPlayerCloudLayersRPC returns current cloud layers progress and max configured layers.
func GetPlayerCloudLayersRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	_ string,
) (string, error) {
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	cl, _, err := readPlayerCloudLayers(ctx, nk, userID)
	if err != nil {
		logger.Error("read cloud layers: %v", err)
		return "", runtime.NewError("failed to load cloud layers", 13)
	}

	cfg := getCloudUnlockConfig()
	raw, err := json.Marshal(PlayerCloudLayersResponse{
		UnlockedCount: cl.UnlockedCount,
		MaxLayers:     cfg.MaxLayers,
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// GetCloudUnlockConfigRPC returns the server-owned unlock rules for all cloud layers.
func GetCloudUnlockConfigRPC(
	ctx context.Context,
	_ runtime.Logger,
	_ *sql.DB,
	_ runtime.NakamaModule,
	_ string,
) (string, error) {
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	cfg := getCloudUnlockConfig()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// UnlockNextCloudLayerRPC validates level and required items, atomically consumes items,
// increments unlocked cloud layers, and syncs resources.UnlockedCloudLayers.
func UnlockNextCloudLayerRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	_ string,
) (string, error) {
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	resources, resourcesVer, err := readPlayerResources(ctx, nk, userID)
	if err != nil {
		logger.Error("read resources unlock cloud layer: %v", err)
		return "", runtime.NewError("failed to load state", 13)
	}

	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{
		{Collection: playerStateCollection, Key: playerCloudLayersKey, UserID: userID},
		{Collection: playerStateCollection, Key: playerInventoryKey, UserID: userID},
	})
	if err != nil {
		logger.Error("storage read unlock cloud layer: %v", err)
		return "", runtime.NewError("failed to load state", 13)
	}

	cl := defaultPlayerCloudLayers()
	cloudLayersVer := ""
	inv := defaultPlayerInventory()
	invVer := ""

	for _, o := range objs {
		switch o.GetKey() {
		case playerCloudLayersKey:
			if err := json.Unmarshal([]byte(o.GetValue()), &cl); err != nil {
				return "", runtime.NewError("corrupt cloud layers", 13)
			}
			if cl.UnlockedCount < 1 {
				cl.UnlockedCount = 1
			}
			cloudLayersVer = o.GetVersion()
		case playerInventoryKey:
			decoded, err := decodePlayerInventory([]byte(o.GetValue()))
			if err != nil {
				return "", runtime.NewError("corrupt inventory", 13)
			}
			inv = decoded
			invVer = o.GetVersion()
		}
	}

	if resources.UnlockedCloudLayers > cl.UnlockedCount {
		cl.UnlockedCount = resources.UnlockedCloudLayers
	}

	cfg := getCloudUnlockConfig()
	nextLayer := cl.UnlockedCount + 1
	if nextLayer > cfg.MaxLayers {
		return "", runtime.NewError("max cloud layers reached", 9)
	}

	rule, ok := cloudUnlockRuleForLayer(cfg, nextLayer)
	if !ok {
		logger.Error("missing unlock rule for layer %d", nextLayer)
		return "", runtime.NewError("cloud layer unlock rule not found", 13)
	}

	if resources.Level < rule.RequiredLevel {
		return "", runtime.NewError("player level is too low", 9)
	}

	for _, req := range rule.RequiredItems {
		if InventoryItemQuantity(inv, req.ItemID) < req.Quantity {
			return "", runtime.NewError("not enough required items", 9)
		}
	}

	invCopy := normalizePlayerInventory(inv)
	consumed := make([]InventoryItemStack, 0, len(rule.RequiredItems))
	for _, req := range rule.RequiredItems {
		if err := consumeInventoryItem(&invCopy, req.ItemID, req.Quantity, "not enough required items"); err != nil {
			return "", runtime.NewError("not enough required items", 9)
		}
		consumed = append(consumed, InventoryItemStack{
			ItemID:   req.ItemID,
			Quantity: req.Quantity,
		})
	}

	clCopy := PlayerCloudLayers{UnlockedCount: nextLayer}
	resourcesAfter := resources
	resourcesAfter.UnlockedCloudLayers = nextLayer

	clRaw, err := json.Marshal(clCopy)
	if err != nil {
		return "", err
	}
	invRaw, err := json.Marshal(normalizePlayerInventory(invCopy))
	if err != nil {
		return "", err
	}
	resRaw, err := json.Marshal(playerResourcesForStorage(resourcesAfter))
	if err != nil {
		return "", err
	}

	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection:      playerStateCollection,
			Key:             playerCloudLayersKey,
			UserID:          userID,
			Value:           string(clRaw),
			Version:         cloudLayersVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		},
		{
			Collection:      playerStateCollection,
			Key:             playerInventoryKey,
			UserID:          userID,
			Value:           string(invRaw),
			Version:         invVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		},
		{
			Collection:      playerStateCollection,
			Key:             playerStateKey,
			UserID:          userID,
			Value:           string(resRaw),
			Version:         resourcesVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		},
	})
	if err != nil {
		logger.Error("storage write unlock cloud layer: %v", err)
		return "", runtime.NewError("failed to unlock cloud layer (retry)", 13)
	}

	logger.Info("User %s unlocked cloud layer %d", userID, nextLayer)

	raw, err := json.Marshal(UnlockNextCloudLayerResponse{
		UnlockedCount: nextLayer,
		MaxLayers:     cfg.MaxLayers,
		Inventory:     normalizePlayerInventory(invCopy),
		Resources:     decoratePlayerResources(resourcesAfter),
		ConsumedItems: consumed,
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/heroiclabs/nakama-common/runtime"
)

type collectFlowerCoinPayload struct {
	SlotID            string `json:"slotId"`
	PlantedAt         int64  `json:"plantedAt"`
	ExpectedCollected int    `json:"expectedCollected"`
}

type collectFlowerCoinResponse struct {
	Granted    int                `json:"granted"`
	Garden     PlayerGarden       `json:"garden"`
	Resources  PlayerResources    `json:"resources"`
	DailyQuest *DailyQuestSummary `json:"dailyQuest,omitempty"`
}

// CollectFlowerCoinRPC takes one pending coin from a plant and credits coinValue to the wallet.
// expectedCollected makes retries safe: a request the server already applied grants nothing.
func CollectFlowerCoinRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	var body collectFlowerCoinPayload
	if err := json.Unmarshal([]byte(payload), &body); err != nil {
		return "", runtime.NewError("invalid JSON payload", 3)
	}

	garden, gardenVer, err := readPlayerGarden(ctx, nk, userID)
	if err != nil {
		logger.Error("read garden collect coin: %v", err)
		return "", runtime.NewError("failed to load garden", 13)
	}

	now := nowUnixSeconds()
	gardenCopy := garden
	updateGardenDiseaseState(&gardenCopy, now)

	idx := findPlacementIndex(&gardenCopy, body.SlotID)
	if idx < 0 || gardenCopy.Placements[idx].Plant == nil {
		return "", runtime.NewError("no plant in this slot", 3)
	}
	plant := gardenCopy.Placements[idx].Plant
	if plant.PlantedAt != body.PlantedAt {
		return "", runtime.NewError("plant changed", 9)
	}
	def, err := flowerDefinitionForSeed(plant.SeedItemID)
	if err != nil {
		return "", err
	}

	resources, _, err := readPlayerResources(ctx, nk, userID)
	if err != nil {
		logger.Error("read resources collect coin: %v", err)
		return "", runtime.NewError("failed to load resources", 13)
	}

	if body.ExpectedCollected > plant.CoinCollected {
		return "", runtime.NewError("expectedCollected is ahead of server", 3)
	}
	if body.ExpectedCollected < plant.CoinCollected {
		return marshalCollectFlowerCoinResponse(0, gardenCopy, resources, nil, now)
	}

	if err := collectOneCoin(plant, def, now); err != nil {
		return "", err
	}

	gardenRaw, err := json.Marshal(gardenCopy)
	if err != nil {
		return "", err
	}
	_, walletResults, err := nk.MultiUpdate(ctx, nil, []*runtime.StorageWrite{
		{
			Collection:      playerStateCollection,
			Key:             playerGardenKey,
			UserID:          userID,
			Value:           string(gardenRaw),
			Version:         gardenVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		},
	}, nil, []*runtime.WalletUpdate{
		{
			UserID:    userID,
			Changeset: map[string]int64{shopCurrencyCoin: int64(def.CoinValue)},
			Metadata: map[string]interface{}{
				"source":     "collect_flower_coin",
				"slotId":     body.SlotID,
				"seedItemId": plant.SeedItemID,
				"coinSeq":    plant.CoinCollected,
			},
		},
	}, false) // no ledger row per coin: taps are frequent and coin logging is out of scope
	if err != nil {
		logger.Error("multi update collect coin: %v", err)
		return "", runtime.NewError("failed to save (retry)", 13)
	}
	if len(walletResults) > 0 {
		resources = applyWalletToResources(resources, walletResults[0].Updated)
	}

	questSummary := recordDailyQuestProgress(ctx, logger, nk, userID, DailyQuestEvent{
		Action: QuestActionCollectFlowerCoin,
		ItemID: plant.SeedItemID,
		Delta:  1,
	}, dailyQuestNowFn())

	return marshalCollectFlowerCoinResponse(def.CoinValue, gardenCopy, resources, questSummary, now)
}

func marshalCollectFlowerCoinResponse(granted int, garden PlayerGarden, resources PlayerResources, dailyQuest *DailyQuestSummary, now int64) (string, error) {
	out := collectFlowerCoinResponse{
		Granted:    granted,
		Garden:     decorateGardenCoins(garden, now),
		Resources:  decoratePlayerResources(resources),
		DailyQuest: dailyQuest,
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

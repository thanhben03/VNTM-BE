package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

var dailyQuestRollLuckyFn = defaultDailyQuestRollLucky

func defaultDailyQuestRollLucky(chance float64) (bool, error) {
	if chance <= 0 {
		return false, nil
	}
	if chance >= 1 {
		return true, nil
	}
	const scale = 1_000_000
	threshold := int64(math.Round(chance * scale))
	if threshold <= 0 {
		return false, nil
	}
	if threshold >= scale {
		return true, nil
	}
	n, err := rand.Int(rand.Reader, big.NewInt(scale))
	if err != nil {
		return false, err
	}
	return n.Int64() < threshold, nil
}

type dailyQuestClaimRequest struct {
	Day   string `json:"day"`
	Round int    `json:"round"`
}

type dailyQuestClaimResponse struct {
	State          DailyQuestStateResponse `json:"state"`
	ClaimResult    DailyQuestClaimRecord   `json:"claimResult"`
	AlreadyClaimed bool                    `json:"alreadyClaimed"`
	Inventory      PlayerInventory         `json:"inventory"`
	Resources      PlayerResources         `json:"resources"`
	LevelUp        *LevelUpResult          `json:"levelUp,omitempty"`
}

func DailyQuestGetStateRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	_ string,
) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	now := dailyQuestNowFn()
	day := ictDayKey(now)

	var lastErr error
	for attempt := 0; attempt < dailyQuestMaxRetries; attempt++ {
		record, _, found, err := readDailyQuestDayRecord(ctx, nk, userID, day)
		if err != nil {
			lastErr = err
			break
		}
		if found {
			raw, marshalErr := json.Marshal(buildDailyQuestStateResponse(day, record, now))
			return string(raw), marshalErr
		}

		round1, totalRounds, ok := getDailyQuestRound(1)
		if !ok {
			return "", runtime.NewError("daily quest catalog unavailable", 13)
		}
		record = newDailyQuestDayRecord(round1, totalRounds)
		rawRecord, err := json.Marshal(record)
		if err != nil {
			return "", err
		}
		_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection:      dailyQuestCollection,
			Key:             day,
			UserID:          userID,
			Value:           string(rawRecord),
			Version:         "*",
			PermissionRead:  1,
			PermissionWrite: 0,
		}})
		if err == nil {
			raw, marshalErr := json.Marshal(buildDailyQuestStateResponse(day, record, now))
			return string(raw), marshalErr
		}
		lastErr = err
	}

	if logger != nil {
		logger.Error("daily quest get state failed: %v", lastErr)
	}
	return "", runtime.NewError("daily quest unavailable, retry", 13)
}

func DailyQuestClaimRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	var req dailyQuestClaimRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil || strings.TrimSpace(req.Day) == "" || req.Round < 1 {
		return "", runtime.NewError("invalid daily quest claim request", 3)
	}

	now := dailyQuestNowFn()
	day := ictDayKey(now)
	if req.Day != day {
		return "", runtime.NewError("daily quest day changed", 9)
	}

	var lastErr error
	for attempt := 0; attempt < dailyQuestMaxRetries; attempt++ {
		resp, retryable, err := attemptDailyQuestClaim(ctx, nk, userID, day, req, now)
		if err == nil {
			raw, marshalErr := json.Marshal(resp)
			return string(raw), marshalErr
		}
		if !retryable {
			return "", err
		}
		lastErr = err
	}

	if logger != nil {
		logger.Error("daily quest claim failed: %v", lastErr)
	}
	return "", runtime.NewError("daily quest unavailable, retry", 13)
}

func attemptDailyQuestClaim(
	ctx context.Context,
	nk runtime.NakamaModule,
	userID string,
	day string,
	req dailyQuestClaimRequest,
	now time.Time,
) (dailyQuestClaimResponse, bool, error) {
	record, recordVer, found, err := readDailyQuestDayRecord(ctx, nk, userID, day)
	if err != nil {
		return dailyQuestClaimResponse{}, false, runtime.NewError("failed to load daily quest", 13)
	}
	if !found {
		if req.Round == 1 {
			return dailyQuestClaimResponse{}, false, runtime.NewError("daily quest not completed", 9)
		}
		return dailyQuestClaimResponse{}, false, runtime.NewError("daily quest round changed", 9)
	}

	// Idempotent retry: if this round was just claimed, return the recorded result without granting again.
	if record.LastClaim != nil && record.LastClaim.Round == req.Round {
		inv, _, err := readPlayerInventory(ctx, nk, userID)
		if err != nil {
			return dailyQuestClaimResponse{}, false, runtime.NewError("failed to load inventory", 13)
		}
		resources, _, err := readPlayerResources(ctx, nk, userID)
		if err != nil {
			return dailyQuestClaimResponse{}, false, runtime.NewError("failed to load resources", 13)
		}
		return dailyQuestClaimResponse{
			State:          buildDailyQuestStateResponse(day, record, now),
			ClaimResult:    *record.LastClaim,
			AlreadyClaimed: true,
			Inventory:      normalizePlayerInventory(inv),
			Resources:      decoratePlayerResources(resources),
		}, false, nil
	}

	if record.AllCompleted || record.CurrentRound != req.Round {
		return dailyQuestClaimResponse{}, false, runtime.NewError("daily quest round changed", 9)
	}
	if !canClaimDailyQuest(record) {
		return dailyQuestClaimResponse{}, false, runtime.NewError("daily quest not completed", 9)
	}

	invCopy, invVer, err := readPlayerInventory(ctx, nk, userID)
	if err != nil {
		return dailyQuestClaimResponse{}, false, runtime.NewError("failed to load inventory", 13)
	}
	resourcesCopy, resourcesVer, err := readPlayerResources(ctx, nk, userID)
	if err != nil {
		return dailyQuestClaimResponse{}, false, runtime.NewError("failed to load resources", 13)
	}

	luckyTriggered := false
	var grantedLucky *QuestReward
	if record.LuckyReward != nil && record.LuckyChance > 0 {
		hit, err := dailyQuestRollLuckyFn(record.LuckyChance)
		if err != nil {
			return dailyQuestClaimResponse{}, false, runtime.NewError("failed to roll lucky reward", 13)
		}
		if hit {
			luckyTriggered = true
			grantedLucky = cloneQuestRewardPtr(record.LuckyReward)
		}
	}

	rewardsToGrant := []QuestReward{record.Reward}
	if grantedLucky != nil {
		rewardsToGrant = append(rewardsToGrant, *grantedLucky)
	}

	invChanged := false
	resourcesChanged := false
	totalExp := 0
	walletChangeset := map[string]int64{}

	for _, reward := range rewardsToGrant {
		switch reward.Type {
		case QuestRewardTypeItem:
			if err := AddInventoryItem(&invCopy, reward.ItemID, reward.Quantity); err != nil {
				return dailyQuestClaimResponse{}, false, err
			}
			invChanged = true
		case QuestRewardTypeCoin:
			walletChangeset[shopCurrencyCoin] += int64(reward.Quantity)
		case QuestRewardTypeGem:
			walletChangeset[shopCurrencyGem] += int64(reward.Quantity)
		case QuestRewardTypeExp:
			totalExp += reward.Quantity
		default:
			return dailyQuestClaimResponse{}, false, runtime.NewError("invalid quest reward type", 13)
		}
	}

	var levelUp *LevelUpResult
	if totalExp > 0 {
		levelUpResult, err := AddPlayerExp(&resourcesCopy, totalExp)
		if err != nil {
			return dailyQuestClaimResponse{}, false, err
		}
		resourcesChanged = true
		if levelUpResult.LeveledUp {
			if err := GrantLevelUpRewards(&invCopy, levelUpResult); err != nil {
				return dailyQuestClaimResponse{}, false, err
			}
			if len(levelUpResult.Rewards) > 0 {
				invChanged = true
			}
			levelUp = &levelUpResult
		}
	}

	claimRecord := DailyQuestClaimRecord{
		Round:          record.CurrentRound,
		Reward:         record.Reward,
		LuckyTriggered: luckyTriggered,
		LuckyReward:    cloneQuestRewardPtr(grantedLucky),
	}

	recordCopy := record
	recordCopy.LastClaim = &claimRecord
	if nextRoundDef, totalRounds, hasNext := getDailyQuestRound(record.CurrentRound + 1); hasNext {
		advanceDailyQuestRecordToRound(&recordCopy, nextRoundDef, totalRounds)
	} else {
		recordCopy.AllCompleted = true
	}

	recordRaw, err := json.Marshal(recordCopy)
	if err != nil {
		return dailyQuestClaimResponse{}, false, err
	}

	storageWrites := []*runtime.StorageWrite{{
		Collection:      dailyQuestCollection,
		Key:             day,
		UserID:          userID,
		Value:           string(recordRaw),
		Version:         recordVer,
		PermissionRead:  1,
		PermissionWrite: 0,
	}}

	if invChanged {
		invRaw, err := json.Marshal(normalizePlayerInventory(invCopy))
		if err != nil {
			return dailyQuestClaimResponse{}, false, err
		}
		writeInvVer := invVer
		if writeInvVer == "" {
			writeInvVer = "*"
		}
		storageWrites = append(storageWrites, &runtime.StorageWrite{
			Collection:      playerStateCollection,
			Key:             playerInventoryKey,
			UserID:          userID,
			Value:           string(invRaw),
			Version:         writeInvVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		})
	}

	if resourcesChanged {
		resourcesRaw, err := json.Marshal(playerResourcesForStorage(resourcesCopy))
		if err != nil {
			return dailyQuestClaimResponse{}, false, err
		}
		writeResourcesVer := resourcesVer
		if writeResourcesVer == "" {
			writeResourcesVer = "*"
		}
		storageWrites = append(storageWrites, &runtime.StorageWrite{
			Collection:      playerStateCollection,
			Key:             playerStateKey,
			UserID:          userID,
			Value:           string(resourcesRaw),
			Version:         writeResourcesVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		})
	}

	var walletUpdates []*runtime.WalletUpdate
	if len(walletChangeset) > 0 {
		walletUpdates = []*runtime.WalletUpdate{{
			UserID:    userID,
			Changeset: walletChangeset,
			Metadata: map[string]interface{}{
				"source": "daily_quest_claim",
				"day":    day,
				"round":  req.Round,
			},
		}}
	}

	_, walletResults, err := nk.MultiUpdate(ctx, nil, storageWrites, nil, walletUpdates, true)
	if err != nil {
		return dailyQuestClaimResponse{}, true, err
	}
	if len(walletResults) > 0 {
		resourcesCopy = applyWalletToResources(resourcesCopy, walletResults[0].Updated)
	}
	if resourcesChanged {
		syncPlayerLevelLeaderboard(ctx, nil, nk, userID, "", resourcesCopy)
	}

	return dailyQuestClaimResponse{
		State:          buildDailyQuestStateResponse(day, recordCopy, now),
		ClaimResult:    claimRecord,
		AlreadyClaimed: false,
		Inventory:      normalizePlayerInventory(invCopy),
		Resources:      decoratePlayerResources(resourcesCopy),
		LevelUp:        levelUp,
	}, false, nil
}

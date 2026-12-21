package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

const friendInteractMaxRetries = 3

type FriendSlotActionRequest struct {
	TargetUserID string `json:"targetUserId"`
	SlotID       string `json:"slotId"`
}

type FriendInteractionRewardDTO struct {
	Coin             int `json:"coin"`
	Exp              int `json:"exp"`
	FriendshipPoints int `json:"friendshipPoints"`
	CoinsStolen      int `json:"coinsStolen,omitempty"`
}

type FriendInteractResponse struct {
	Action           string                     `json:"action"`
	TargetUserID     string                     `json:"targetUserId"`
	SlotID           string                     `json:"slotId"`
	Garden           PlayerGarden               `json:"garden"`
	Resources        *PlayerResources           `json:"resources,omitempty"`
	Inventory        *PlayerInventory           `json:"inventory,omitempty"`
	LevelUp          *LevelUpResult             `json:"levelUp,omitempty"`
	Reward           FriendInteractionRewardDTO `json:"reward"`
	Friendship       FriendFriendshipDTO        `json:"friendship"`
	InteractionQuota FriendInteractionQuotaDTO  `json:"interactionQuota"`
	DailyQuest       *DailyQuestSummary         `json:"dailyQuest,omitempty"`
	DiseaseType      string                     `json:"diseaseType,omitempty"`
}

type FriendGardenLogRequest struct {
	Limit int `json:"limit"`
}

type FriendGardenLogResponse struct {
	Entries []FriendGardenLogEntry `json:"entries"`
}

func computeStealCoinCount(available int, cfg FriendCompetitiveConfig) int {
	// Always protect at least 1 coin for the garden owner.
	if available < 2 {
		return 0
	}
	maxStealable := available - 1
	count := int(math.Floor(float64(available) * cfg.StealCoinPercent))
	if count < 1 {
		count = 1
	}
	if cfg.StealCoinMaxPerPot > 0 && count > cfg.StealCoinMaxPerPot {
		count = cfg.StealCoinMaxPerPot
	}
	if count > maxStealable {
		count = maxStealable
	}
	return count
}

func parseFriendSlotActionRequest(payload string) (string, string, error) {
	var req FriendSlotActionRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	slotID := strings.TrimSpace(req.SlotID)
	if targetID == "" {
		return "", "", runtime.NewError("targetUserId is required", 3)
	}
	if slotID == "" {
		return "", "", runtime.NewError("slotId is required", 3)
	}
	return targetID, slotID, nil
}

func verifyCanInteractWithTarget(ctx context.Context, nk runtime.NakamaModule, callerID, targetID string) (NPCFriendDefinition, bool, error) {
	if targetID == callerID {
		return NPCFriendDefinition{}, false, runtime.NewError("cannot interact with your own garden via friend rpc", 3)
	}
	if npc, ok := findEnabledNPCFriend(targetID); ok {
		return npc, true, nil
	}
	if isNPCFriendID(targetID) {
		return NPCFriendDefinition{}, false, runtime.NewError("npc friend is not available", 5)
	}

	blocked, err := isBlockedBetween(ctx, nk, callerID, targetID)
	if err != nil {
		return NPCFriendDefinition{}, false, runtime.NewError("failed to check block status", 13)
	}
	if blocked {
		return NPCFriendDefinition{}, false, runtime.NewError("cannot interact with this player's garden", 7)
	}

	state, hasEdge, err := getFriendRelationState(ctx, nk, callerID, targetID)
	if err != nil {
		return NPCFriendDefinition{}, false, runtime.NewError("failed to check friend relationship", 13)
	}
	if !hasEdge || state != nakamaFriendStateFriend {
		return NPCFriendDefinition{}, false, runtime.NewError("you can only interact with friends' gardens", 7)
	}

	return NPCFriendDefinition{}, false, nil
}

func resolveActorInfo(ctx context.Context, nk runtime.NakamaModule, callerID string, fallbackLevel int) (string, int) {
	displayName := "Người chơi"
	if users, err := nk.UsersGetId(ctx, []string{callerID}, nil); err == nil && len(users) > 0 && users[0] != nil {
		displayName = resolveDisplayName(users[0].GetDisplayName(), users[0].GetUsername())
	}
	level := fallbackLevel
	if level < 1 {
		if levels, _, err := batchReadPlayerLevelsAndSocial(ctx, nk, []string{callerID}); err == nil && levels[callerID] >= 1 {
			level = levels[callerID]
		}
	}
	if level < 1 {
		level = 1
	}
	return displayName, level
}

func sendFriendGardenNotification(
	ctx context.Context,
	nk runtime.NakamaModule,
	callerID, targetID string,
	code int,
	subject string,
	content map[string]any,
) {
	if isNPCFriendID(targetID) || strings.TrimSpace(targetID) == "" {
		return
	}
	_ = nk.NotificationSend(ctx, targetID, subject, content, code, callerID, false)
}

func commitCallerRewardAndDaily(
	ctx context.Context,
	nk runtime.NakamaModule,
	callerID string,
	day string,
	dailyRec FriendDailyRecord,
	dailyVer string,
	coinReward int,
	expReward int,
	source string,
) (*PlayerResources, *PlayerInventory, *LevelUpResult, error) {
	resources, resourcesVer, err := readPlayerResources(ctx, nk, callerID)
	if err != nil {
		return nil, nil, nil, runtime.NewError("failed to load caller resources", 13)
	}

	var inv PlayerInventory
	var invVer string
	invChanged := false
	resourcesChanged := false
	var levelUp *LevelUpResult

	if expReward > 0 {
		lvlRes, err := AddPlayerExp(&resources, expReward)
		if err != nil {
			return nil, nil, nil, err
		}
		resourcesChanged = true
		if lvlRes.LeveledUp {
			inv, invVer, err = readPlayerInventory(ctx, nk, callerID)
			if err != nil {
				return nil, nil, nil, runtime.NewError("failed to load caller inventory", 13)
			}
			if err := GrantLevelUpRewards(&inv, lvlRes); err != nil {
				return nil, nil, nil, err
			}
			if len(lvlRes.Rewards) > 0 {
				invChanged = true
			}
			levelUp = &lvlRes
		}
	}

	dailyRaw, err := json.Marshal(dailyRec)
	if err != nil {
		return nil, nil, nil, err
	}
	writeDailyVer := dailyVer
	if writeDailyVer == "" {
		writeDailyVer = "*"
	}

	writes := []*runtime.StorageWrite{{
		Collection:      friendDailyCollection,
		Key:             day,
		UserID:          callerID,
		Value:           string(dailyRaw),
		Version:         writeDailyVer,
		PermissionRead:  1,
		PermissionWrite: 0,
	}}

	if resourcesChanged {
		resRaw, err := json.Marshal(playerResourcesForStorage(resources))
		if err != nil {
			return nil, nil, nil, err
		}
		writeResVer := resourcesVer
		if writeResVer == "" {
			writeResVer = "*"
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection:      playerStateCollection,
			Key:             playerStateKey,
			UserID:          callerID,
			Value:           string(resRaw),
			Version:         writeResVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		})
	}

	if invChanged {
		invRaw, err := json.Marshal(normalizePlayerInventory(inv))
		if err != nil {
			return nil, nil, nil, err
		}
		writeInvVer := invVer
		if writeInvVer == "" {
			writeInvVer = "*"
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection:      playerStateCollection,
			Key:             playerInventoryKey,
			UserID:          callerID,
			Value:           string(invRaw),
			Version:         writeInvVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		})
	}

	var walletUpdates []*runtime.WalletUpdate
	if coinReward > 0 {
		walletUpdates = []*runtime.WalletUpdate{{
			UserID: callerID,
			Changeset: map[string]int64{
				shopCurrencyCoin: int64(coinReward),
			},
			Metadata: map[string]interface{}{
				"source": source,
			},
		}}
		resources.Coin += coinReward
	}

	if _, _, err := nk.MultiUpdate(ctx, nil, writes, nil, walletUpdates, true); err != nil {
		return nil, nil, nil, err
	}
	if resourcesChanged {
		syncPlayerLevelLeaderboard(ctx, nil, nk, callerID, "", resources)
	}

	decoratedRes := decoratePlayerResources(resources)
	var outInv *PlayerInventory
	if invChanged {
		norm := normalizePlayerInventory(inv)
		outInv = &norm
	}
	return &decoratedRes, outInv, levelUp, nil
}

// updateRealFriendGardenWithRetry mutates a real friend's garden using optimistic locking (Version) + retries.
func updateRealFriendGardenWithRetry(
	ctx context.Context,
	nk runtime.NakamaModule,
	targetID string,
	nowUnix int64,
	mutate func(g *PlayerGarden) error,
) (PlayerGarden, error) {
	var lastErr error
	for attempt := 0; attempt < friendInteractMaxRetries; attempt++ {
		garden, ver, err := readPlayerGarden(ctx, nk, targetID)
		if err != nil {
			return PlayerGarden{}, runtime.NewError("failed to load friend garden", 13)
		}
		updateGardenDiseaseStateWithRoller(&garden, nowUnix, noNewDiseaseRoller)
		if err := mutate(&garden); err != nil {
			// Domain validation errors must fail immediately without retrying.
			return PlayerGarden{}, err
		}
		writeVer := ver
		if writeVer == "" {
			writeVer = "*"
		}
		if err := writePlayerGarden(ctx, nk, targetID, writeVer, garden); err != nil {
			lastErr = err
			continue
		}
		return decorateGardenCoins(garden, nowUnix), nil
	}
	if lastErr != nil {
		return PlayerGarden{}, runtime.NewError("garden was updated concurrently, please retry", 10)
	}
	return PlayerGarden{}, runtime.NewError("failed to update friend garden", 13)
}

func FriendHelpWaterRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}
	targetID, slotID, err := parseFriendSlotActionRequest(payload)
	if err != nil {
		return "", err
	}
	npc, isNPC, err := verifyCanInteractWithTarget(ctx, nk, callerID, targetID)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	nowUnix := now.Unix()
	cfg := getFriendConfig()
	waterCfg := cfg.HelpRewards.Water

	dailyRec, dailyVer, day, err := readFriendDailyRecord(ctx, nk, callerID, now)
	if err != nil {
		return "", runtime.NewError("failed to load daily quota", 13)
	}
	if dailyRec.WaterTotal >= waterCfg.DailyLimitTotal {
		return "", runtime.NewError("daily help water limit reached", 9)
	}
	if dailyRec.WaterByFriend[targetID] >= waterCfg.DailyLimitPerFriend {
		return "", runtime.NewError("daily help water limit for this friend reached", 9)
	}

	var updatedGarden PlayerGarden
	if isNPC {
		_, g, _, _ := buildNPCGardenSnapshot(npc, nowUnix)
		applyNPCDailyOverlay(&g, npc.NPCID, dailyRec, nowUnix)
		idx := findPlacementIndex(&g, slotID)
		if idx < 0 || g.Placements[idx].Plant == nil {
			return "", runtime.NewError("no plant in this slot", 3)
		}
		if g.Placements[idx].Plant.GrowthStartedAt > 0 {
			return "", runtime.NewError("plant already watered", 9)
		}
		dailyRec.NpcWateredSlots[npcSlotDailyKey(npc.NPCID, slotID)] = true
		g.Placements[idx].Plant.WateredAt = nowUnix
		g.Placements[idx].Plant.GrowthStartedAt = nowUnix
		updatedGarden = decorateGardenCoins(g, nowUnix)
	} else {
		updatedGarden, err = updateRealFriendGardenWithRetry(ctx, nk, targetID, nowUnix, func(g *PlayerGarden) error {
			return gardenWaterPlant(g, slotID, nowUnix)
		})
		if err != nil {
			return "", err
		}
	}

	dailyRec.WaterTotal++
	dailyRec.WaterByFriend[targetID]++

	resources, inv, levelUp, err := commitCallerRewardAndDaily(
		ctx, nk, callerID, day, dailyRec, dailyVer,
		waterCfg.Coin, waterCfg.Exp, "friend_help_water",
	)
	if err != nil {
		if logger != nil {
			logger.Error("friend_help_water commit failed: caller=%s target=%s err=%v", callerID, targetID, err)
		}
		return "", runtime.NewError("failed to grant help water reward", 13)
	}

	friendship, _ := addFriendshipPoints(ctx, nk, cfg, callerID, targetID, waterCfg.FriendshipPoints, nowUnix)
	earnedFriendship := waterCfg.FriendshipPoints
	if isNPC {
		earnedFriendship = 0
	}

	if !isNPC {
		callerLevel := 1
		if resources != nil {
			callerLevel = resources.Level
		}
		actorName, actorLvl := resolveActorInfo(ctx, nk, callerID, callerLevel)
		_ = appendFriendGardenLog(ctx, nk, targetID, FriendGardenLogEntry{
			ActorUserID:      callerID,
			ActorDisplayName: actorName,
			ActorLevel:       actorLvl,
			Action:           friendLogActionHelpWater,
			SlotID:           slotID,
			CreatedAt:        nowUnix,
		})
		sendFriendGardenNotification(ctx, nk, callerID, targetID, notificationCodeFriendGardenHelp,
			fmt.Sprintf("%s đã tưới nước giúp vườn của bạn!", actorName),
			map[string]any{"action": friendLogActionHelpWater, "actorUserId": callerID, "actorDisplayName": actorName, "slotId": slotID},
		)
	}

	questSummary := recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{Action: QuestActionHelpWaterFriend, Delta: 1}, now)

	resp := FriendInteractResponse{
		Action:       friendLogActionHelpWater,
		TargetUserID: targetID,
		SlotID:       slotID,
		Garden:       updatedGarden,
		Resources:    resources,
		Inventory:    inv,
		LevelUp:      levelUp,
		Reward: FriendInteractionRewardDTO{
			Coin:             waterCfg.Coin,
			Exp:              waterCfg.Exp,
			FriendshipPoints: earnedFriendship,
		},
		Friendship:       friendship,
		InteractionQuota: buildInteractionQuota(cfg, dailyRec, targetID, isNPC, nowUnix),
		DailyQuest:       questSummary,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendHelpTreatDiseaseRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}
	targetID, slotID, err := parseFriendSlotActionRequest(payload)
	if err != nil {
		return "", err
	}
	npc, isNPC, err := verifyCanInteractWithTarget(ctx, nk, callerID, targetID)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	nowUnix := now.Unix()
	cfg := getFriendConfig()
	treatCfg := cfg.HelpRewards.TreatDisease

	dailyRec, dailyVer, day, err := readFriendDailyRecord(ctx, nk, callerID, now)
	if err != nil {
		return "", runtime.NewError("failed to load daily quota", 13)
	}
	if dailyRec.TreatTotal >= treatCfg.DailyLimitTotal {
		return "", runtime.NewError("daily help treat limit reached", 9)
	}
	if dailyRec.TreatByFriend[targetID] >= treatCfg.DailyLimitPerFriend {
		return "", runtime.NewError("daily help treat limit for this friend reached", 9)
	}

	var treatedDiseaseType string
	var updatedGarden PlayerGarden
	if isNPC {
		_, g, _, _ := buildNPCGardenSnapshot(npc, nowUnix)
		applyNPCDailyOverlay(&g, npc.NPCID, dailyRec, nowUnix)
		idx := findPlacementIndex(&g, slotID)
		if idx < 0 || g.Placements[idx].Plant == nil {
			return "", runtime.NewError("no plant in this slot", 3)
		}
		plant := g.Placements[idx].Plant
		if plant.Health < 1 {
			return "", runtime.NewError("plant is dead", 9)
		}
		if plant.Disease == nil || strings.TrimSpace(plant.Disease.Type) == "" {
			return "", runtime.NewError("plant has no disease", 9)
		}
		treatedDiseaseType = plant.Disease.Type
		dailyRec.NpcTreatedSlots[npcSlotDailyKey(npc.NPCID, slotID)] = true
		plant.Disease = nil
		plant.DiseaseProtectionUntil = nowUnix + 12*secondsPerHour
		updatedGarden = decorateGardenCoins(g, nowUnix)
	} else {
		updatedGarden, err = updateRealFriendGardenWithRetry(ctx, nk, targetID, nowUnix, func(g *PlayerGarden) error {
			idx := findPlacementIndex(g, slotID)
			if idx < 0 || strings.TrimSpace(g.Placements[idx].PotItemID) == "" {
				return runtime.NewError("no pot in this slot", 3)
			}
			plant := g.Placements[idx].Plant
			if plant == nil {
				return runtime.NewError("no plant in this slot", 3)
			}
			if plant.Health < 1 {
				return runtime.NewError("plant is dead", 9)
			}
			if plant.Disease == nil || strings.TrimSpace(plant.Disease.Type) == "" {
				return runtime.NewError("plant has no disease", 9)
			}
			treatedDiseaseType = plant.Disease.Type
			plant.Disease = nil
			plant.DiseaseProtectionUntil = nowUnix + 12*secondsPerHour
			plant.LastCalculatedAt = nowUnix
			g.Placements = normalizeGardenPlacements(g.Placements)
			return nil
		})
		if err != nil {
			return "", err
		}
	}

	dailyRec.TreatTotal++
	dailyRec.TreatByFriend[targetID]++

	resources, inv, levelUp, err := commitCallerRewardAndDaily(
		ctx, nk, callerID, day, dailyRec, dailyVer,
		treatCfg.Coin, treatCfg.Exp, "friend_help_treat_disease",
	)
	if err != nil {
		if logger != nil {
			logger.Error("friend_help_treat_disease commit failed: caller=%s target=%s err=%v", callerID, targetID, err)
		}
		return "", runtime.NewError("failed to grant help treat reward", 13)
	}

	friendship, _ := addFriendshipPoints(ctx, nk, cfg, callerID, targetID, treatCfg.FriendshipPoints, nowUnix)
	earnedFriendship := treatCfg.FriendshipPoints
	if isNPC {
		earnedFriendship = 0
	}

	if !isNPC {
		callerLevel := 1
		if resources != nil {
			callerLevel = resources.Level
		}
		actorName, actorLvl := resolveActorInfo(ctx, nk, callerID, callerLevel)
		_ = appendFriendGardenLog(ctx, nk, targetID, FriendGardenLogEntry{
			ActorUserID:      callerID,
			ActorDisplayName: actorName,
			ActorLevel:       actorLvl,
			Action:           friendLogActionHelpTreatDisease,
			SlotID:           slotID,
			DiseaseType:      treatedDiseaseType,
			CreatedAt:        nowUnix,
		})
		sendFriendGardenNotification(ctx, nk, callerID, targetID, notificationCodeFriendGardenHelp,
			fmt.Sprintf("%s đã bắt sâu chữa bệnh giúp cây của bạn!", actorName),
			map[string]any{"action": friendLogActionHelpTreatDisease, "actorUserId": callerID, "actorDisplayName": actorName, "slotId": slotID, "diseaseType": treatedDiseaseType},
		)
	}

	questSummary := recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{Action: QuestActionHelpTreatFriend, Delta: 1}, now)

	resp := FriendInteractResponse{
		Action:       friendLogActionHelpTreatDisease,
		TargetUserID: targetID,
		SlotID:       slotID,
		Garden:       updatedGarden,
		Resources:    resources,
		Inventory:    inv,
		LevelUp:      levelUp,
		Reward: FriendInteractionRewardDTO{
			Coin:             treatCfg.Coin,
			Exp:              treatCfg.Exp,
			FriendshipPoints: earnedFriendship,
		},
		Friendship:       friendship,
		InteractionQuota: buildInteractionQuota(cfg, dailyRec, targetID, isNPC, nowUnix),
		DailyQuest:       questSummary,
		DiseaseType:      treatedDiseaseType,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendStealCoinRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}
	targetID, slotID, err := parseFriendSlotActionRequest(payload)
	if err != nil {
		return "", err
	}
	npc, isNPC, err := verifyCanInteractWithTarget(ctx, nk, callerID, targetID)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	nowUnix := now.Unix()
	cfg := getFriendConfig()
	compCfg := cfg.Competitive

	dailyRec, dailyVer, day, err := readFriendDailyRecord(ctx, nk, callerID, now)
	if err != nil {
		return "", runtime.NewError("failed to load daily quota", 13)
	}
	if dailyRec.StealTotal >= compCfg.StealDailyLimitTotal {
		return "", runtime.NewError("daily steal coin limit reached", 9)
	}
	if dailyRec.StealByFriend[targetID] >= compCfg.StealDailyLimitPerFriend {
		return "", runtime.NewError("daily steal coin limit for this friend reached", 9)
	}

	var stolenCount int
	var coinReward int
	var updatedGarden PlayerGarden

	if isNPC {
		_, g, _, _ := buildNPCGardenSnapshot(npc, nowUnix)
		applyNPCDailyOverlay(&g, npc.NPCID, dailyRec, nowUnix)
		idx := findPlacementIndex(&g, slotID)
		if idx < 0 || g.Placements[idx].Plant == nil {
			return "", runtime.NewError("no plant in this slot", 3)
		}
		if dailyRec.NpcStolenSlots[npcSlotDailyKey(npc.NPCID, slotID)] {
			return "", runtime.NewError("already collected coins from this pot today", 9)
		}
		plant := g.Placements[idx].Plant
		def, defErr := flowerDefinitionForSeed(plant.SeedItemID)
		if defErr != nil {
			return "", defErr
		}
		available, start, ok := coinAccrual(plant, def, nowUnix)
		if !ok || available < 2 {
			return "", runtime.NewError("not enough coins to collect", 9)
		}
		stolenCount = computeStealCoinCount(available, compCfg)
		if stolenCount < 1 {
			return "", runtime.NewError("not enough coins to collect", 9)
		}
		coinReward = stolenCount * def.CoinValue
		plant.CoinAccrualAt = nowUnix - (nowUnix-start)%def.CoinIntervalSeconds
		plant.CoinBanked = available - stolenCount
		plant.CoinCollected += stolenCount
		dailyRec.NpcStolenSlots[npcSlotDailyKey(npc.NPCID, slotID)] = true
		updatedGarden = decorateGardenCoins(g, nowUnix)
	} else {
		updatedGarden, err = updateRealFriendGardenWithRetry(ctx, nk, targetID, nowUnix, func(g *PlayerGarden) error {
			idx := findPlacementIndex(g, slotID)
			if idx < 0 || strings.TrimSpace(g.Placements[idx].PotItemID) == "" {
				return runtime.NewError("no pot in this slot", 3)
			}
			plant := g.Placements[idx].Plant
			if plant == nil {
				return runtime.NewError("no plant in this slot", 3)
			}
			if plant.Health < 1 {
				return runtime.NewError("plant is dead", 9)
			}
			def, defErr := flowerDefinitionForSeed(plant.SeedItemID)
			if defErr != nil {
				return defErr
			}
			available, start, ok := coinAccrual(plant, def, nowUnix)
			if !ok || available < 2 {
				return runtime.NewError("not enough coins to collect", 9)
			}
			count := computeStealCoinCount(available, compCfg)
			if count < 1 {
				return runtime.NewError("not enough coins to collect", 9)
			}
			plant.CoinAccrualAt = nowUnix - (nowUnix-start)%def.CoinIntervalSeconds
			plant.CoinBanked = available - count
			plant.CoinCollected += count
			stolenCount = count
			coinReward = count * def.CoinValue
			g.Placements = normalizeGardenPlacements(g.Placements)
			return nil
		})
		if err != nil {
			return "", err
		}
	}

	dailyRec.StealTotal++
	dailyRec.StealByFriend[targetID]++

	resources, inv, levelUp, err := commitCallerRewardAndDaily(
		ctx, nk, callerID, day, dailyRec, dailyVer,
		coinReward, 0, "friend_steal_coin",
	)
	if err != nil {
		if logger != nil {
			logger.Error("friend_steal_coin commit failed: caller=%s target=%s err=%v", callerID, targetID, err)
		}
		return "", runtime.NewError("failed to credit collected coins", 13)
	}

	friendship, _ := addFriendshipPoints(ctx, nk, cfg, callerID, targetID, 0, nowUnix)

	if !isNPC {
		callerLevel := 1
		if resources != nil {
			callerLevel = resources.Level
		}
		actorName, actorLvl := resolveActorInfo(ctx, nk, callerID, callerLevel)
		_ = appendFriendGardenLog(ctx, nk, targetID, FriendGardenLogEntry{
			ActorUserID:      callerID,
			ActorDisplayName: actorName,
			ActorLevel:       actorLvl,
			Action:           friendLogActionStealCoin,
			SlotID:           slotID,
			Amount:           coinReward,
			CreatedAt:        nowUnix,
		})
		sendFriendGardenNotification(ctx, nk, callerID, targetID, notificationCodeFriendGardenAlert,
			fmt.Sprintf("%s vừa ghé vườn nhặt %d xu hoa!", actorName, coinReward),
			map[string]any{"action": friendLogActionStealCoin, "actorUserId": callerID, "actorDisplayName": actorName, "slotId": slotID, "amount": coinReward},
		)
	}

	resp := FriendInteractResponse{
		Action:       friendLogActionStealCoin,
		TargetUserID: targetID,
		SlotID:       slotID,
		Garden:       updatedGarden,
		Resources:    resources,
		Inventory:    inv,
		LevelUp:      levelUp,
		Reward: FriendInteractionRewardDTO{
			Coin:        coinReward,
			CoinsStolen: stolenCount,
		},
		Friendship:       friendship,
		InteractionQuota: buildInteractionQuota(cfg, dailyRec, targetID, isNPC, nowUnix),
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendDropBugRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}
	targetID, slotID, err := parseFriendSlotActionRequest(payload)
	if err != nil {
		return "", err
	}
	npc, isNPC, err := verifyCanInteractWithTarget(ctx, nk, callerID, targetID)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	nowUnix := now.Unix()
	cfg := getFriendConfig()
	compCfg := cfg.Competitive

	dailyRec, dailyVer, day, err := readFriendDailyRecord(ctx, nk, callerID, now)
	if err != nil {
		return "", runtime.NewError("failed to load daily quota", 13)
	}
	if dailyRec.DropBugTotal >= compCfg.DropBugDailyLimitTotal {
		return "", runtime.NewError("daily drop bug limit reached", 9)
	}
	if dailyRec.DropBugByFriend[targetID] >= compCfg.DropBugDailyLimitPerFriend {
		return "", runtime.NewError("daily drop bug limit for this friend reached", 9)
	}
	if lastAt := dailyRec.DropBugLastAtByFriend[targetID]; lastAt > 0 && compCfg.DropBugCooldownSeconds > 0 {
		if nowUnix-lastAt < compCfg.DropBugCooldownSeconds {
			return "", runtime.NewError("drop bug cooldown active for this friend", 9)
		}
	}

	var droppedDiseaseType string
	var updatedGarden PlayerGarden

	if isNPC {
		_, g, _, _ := buildNPCGardenSnapshot(npc, nowUnix)
		applyNPCDailyOverlay(&g, npc.NPCID, dailyRec, nowUnix)
		idx := findPlacementIndex(&g, slotID)
		if idx < 0 || g.Placements[idx].Plant == nil {
			return "", runtime.NewError("no plant in this slot", 3)
		}
		plant := g.Placements[idx].Plant
		if plant.Health < 1 {
			return "", runtime.NewError("plant is dead", 9)
		}
		if plant.GrowthStartedAt < 1 {
			return "", runtime.NewError("plant needs water first", 9)
		}
		if plant.Disease != nil && strings.TrimSpace(plant.Disease.Type) != "" {
			return "", runtime.NewError("plant already has a disease", 9)
		}
		if plant.DiseaseProtectionUntil >= nowUnix {
			return "", runtime.NewError("plant is protected from bugs", 9)
		}
		droppedDiseaseType = pickDiseaseTypeForSeed(plant.SeedItemID)
		plant.Disease = &PlantDisease{
			Type:      droppedDiseaseType,
			Severity:  diseaseSeverityForType(droppedDiseaseType),
			StartedAt: nowUnix,
		}
		plant.DiseaseOccurred = true
		dailyRec.NpcDroppedBugSlots[npcSlotDailyKey(npc.NPCID, slotID)] = true
		updatedGarden = decorateGardenCoins(g, nowUnix)
	} else {
		updatedGarden, err = updateRealFriendGardenWithRetry(ctx, nk, targetID, nowUnix, func(g *PlayerGarden) error {
			idx := findPlacementIndex(g, slotID)
			if idx < 0 || strings.TrimSpace(g.Placements[idx].PotItemID) == "" {
				return runtime.NewError("no pot in this slot", 3)
			}
			plant := g.Placements[idx].Plant
			if plant == nil {
				return runtime.NewError("no plant in this slot", 3)
			}
			if plant.Health < 1 {
				return runtime.NewError("plant is dead", 9)
			}
			if plant.GrowthStartedAt < 1 {
				return runtime.NewError("plant needs water first", 9)
			}
			if plant.Disease != nil && strings.TrimSpace(plant.Disease.Type) != "" {
				return runtime.NewError("plant already has a disease", 9)
			}
			if plant.DiseaseProtectionUntil >= nowUnix {
				return runtime.NewError("plant is protected from bugs", 9)
			}
			droppedDiseaseType = pickDiseaseTypeForSeed(plant.SeedItemID)
			plant.Disease = &PlantDisease{
				Type:      droppedDiseaseType,
				Severity:  diseaseSeverityForType(droppedDiseaseType),
				StartedAt: nowUnix,
			}
			plant.DiseaseOccurred = true
			plant.LastCalculatedAt = nowUnix
			g.Placements = normalizeGardenPlacements(g.Placements)
			return nil
		})
		if err != nil {
			return "", err
		}
	}

	dailyRec.DropBugTotal++
	dailyRec.DropBugByFriend[targetID]++
	dailyRec.DropBugLastAtByFriend[targetID] = nowUnix

	resources, inv, levelUp, err := commitCallerRewardAndDaily(
		ctx, nk, callerID, day, dailyRec, dailyVer,
		0, 0, "friend_drop_bug",
	)
	if err != nil {
		if logger != nil {
			logger.Error("friend_drop_bug commit failed: caller=%s target=%s err=%v", callerID, targetID, err)
		}
		return "", runtime.NewError("failed to save drop bug quota", 13)
	}

	friendship, _ := addFriendshipPoints(ctx, nk, cfg, callerID, targetID, 0, nowUnix)

	if !isNPC {
		callerLevel := 1
		if resources != nil {
			callerLevel = resources.Level
		}
		actorName, actorLvl := resolveActorInfo(ctx, nk, callerID, callerLevel)
		_ = appendFriendGardenLog(ctx, nk, targetID, FriendGardenLogEntry{
			ActorUserID:      callerID,
			ActorDisplayName: actorName,
			ActorLevel:       actorLvl,
			Action:           friendLogActionDropBug,
			SlotID:           slotID,
			DiseaseType:      droppedDiseaseType,
			CreatedAt:        nowUnix,
		})
		sendFriendGardenNotification(ctx, nk, callerID, targetID, notificationCodeFriendGardenAlert,
			fmt.Sprintf("%s vừa thả sâu lên vườn của bạn!", actorName),
			map[string]any{"action": friendLogActionDropBug, "actorUserId": callerID, "actorDisplayName": actorName, "slotId": slotID, "diseaseType": droppedDiseaseType},
		)
	}

	resp := FriendInteractResponse{
		Action:           friendLogActionDropBug,
		TargetUserID:     targetID,
		SlotID:           slotID,
		Garden:           updatedGarden,
		Resources:        resources,
		Inventory:        inv,
		LevelUp:          levelUp,
		Reward:           FriendInteractionRewardDTO{},
		Friendship:       friendship,
		InteractionQuota: buildInteractionQuota(cfg, dailyRec, targetID, isNPC, nowUnix),
		DiseaseType:      droppedDiseaseType,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendGetGardenLogRPC(
	ctx context.Context,
	_ runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req FriendGardenLogRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return "", runtime.NewError("invalid json payload", 3)
		}
	}
	limit := req.Limit
	if limit <= 0 || limit > maxFriendGardenLogEntries {
		limit = maxFriendGardenLogEntries
	}

	rec, _, err := readFriendGardenLog(ctx, nk, callerID)
	if err != nil {
		return "", runtime.NewError("failed to read garden log", 13)
	}
	entries := rec.Entries
	if len(entries) > limit {
		entries = entries[:limit]
	}
	if entries == nil {
		entries = []FriendGardenLogEntry{}
	}

	raw, err := json.Marshal(FriendGardenLogResponse{Entries: entries})
	return string(raw), err
}

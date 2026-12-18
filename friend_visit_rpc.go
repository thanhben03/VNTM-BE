package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

type FriendGetGardenRequest struct {
	TargetUserID string `json:"targetUserId"`
}

type FriendInteractionQuotaDTO struct {
	WaterRemainingTotal             int   `json:"waterRemainingTotal"`
	WaterRemainingForFriend         int   `json:"waterRemainingForFriend"`
	TreatRemainingTotal             int   `json:"treatRemainingTotal"`
	TreatRemainingForFriend         int   `json:"treatRemainingForFriend"`
	StealRemainingTotal             int   `json:"stealRemainingTotal"`
	StealRemainingForFriend         int   `json:"stealRemainingForFriend"`
	DropBugRemainingTotal           int   `json:"dropBugRemainingTotal"`
	DropBugRemainingForFriend       int   `json:"dropBugRemainingForFriend"`
	DropBugCooldownRemainingSeconds int64 `json:"dropBugCooldownRemainingSeconds"`
	CanSendGiftToday                bool  `json:"canSendGiftToday"`
}

type FriendGetGardenResponse struct {
	Owner               FriendSummaryDTO          `json:"owner"`
	OwnerResources      *PlayerResources          `json:"ownerResources,omitempty"`
	UnlockedCloudLayers int                       `json:"unlockedCloudLayers"`
	Garden              PlayerGarden              `json:"garden"`
	Decor               PlayerDecor               `json:"decor"`
	Pets                PlayerPets                `json:"pets"`
	PendingGifts        []FriendGiftItem          `json:"pendingGifts"`
	InteractionQuota    FriendInteractionQuotaDTO `json:"interactionQuota"`
	DailyQuest          *DailyQuestSummary        `json:"dailyQuest,omitempty"`
	ServerTimeUnix      int64                     `json:"serverTimeUnix"`
}

func defaultInteractionQuotaFromConfig(cfg FriendConfig, isNPC bool) FriendInteractionQuotaDTO {
	return FriendInteractionQuotaDTO{
		WaterRemainingTotal:       cfg.HelpRewards.Water.DailyLimitTotal,
		WaterRemainingForFriend:   cfg.HelpRewards.Water.DailyLimitPerFriend,
		TreatRemainingTotal:       cfg.HelpRewards.TreatDisease.DailyLimitTotal,
		TreatRemainingForFriend:   cfg.HelpRewards.TreatDisease.DailyLimitPerFriend,
		StealRemainingTotal:       cfg.Competitive.StealDailyLimitTotal,
		StealRemainingForFriend:   cfg.Competitive.StealDailyLimitPerFriend,
		DropBugRemainingTotal:     cfg.Competitive.DropBugDailyLimitTotal,
		DropBugRemainingForFriend: cfg.Competitive.DropBugDailyLimitPerFriend,
		CanSendGiftToday:          !isNPC,
	}
}

// noNewDiseaseRoller never spawns a new random disease during read-only snapshot calculation,
// while still advancing damage for any disease already persisted on the plant.
func noNewDiseaseRoller(maxExclusive int) int {
	if maxExclusive <= 1 {
		return 0
	}
	return maxExclusive - 1
}

func FriendGetGardenRPC(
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

	var req FriendGetGardenRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	if targetID == "" {
		return "", runtime.NewError("targetUserId is required", 3)
	}
	if targetID == callerID {
		return "", runtime.NewError("cannot visit your own garden", 3)
	}

	now := friendNowFn()
	nowUnix := now.Unix()
	cfg := getFriendConfig()
	dailyRec, _, _, dailyErr := readFriendDailyRecord(ctx, nk, callerID, now)
	if dailyErr != nil {
		dailyRec = defaultFriendDailyRecord()
	}

	// 1) Sample NPC friend garden (e.g. Chú Cuội).
	if npc, isNPC := findEnabledNPCFriend(targetID); isNPC {
		unlockedCount, garden, decor, pets := buildNPCGardenSnapshot(npc, nowUnix)
		applyNPCDailyOverlay(&garden, npc.NPCID, dailyRec, nowUnix)
		questSummary := recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{Action: QuestActionVisitFriend, Delta: 1}, now)
		npcRes := decoratePlayerResources(PlayerResources{
			Coin:                999999,
			Gem:                 9999,
			Energy:              100,
			Level:               npc.Level,
			Exp:                 0,
			UnlockedCloudLayers: unlockedCount,
		})
		npcRes.ExpProgress = 1
		resp := FriendGetGardenResponse{
			Owner:               buildNPCFriendSummary(npc, nowUnix),
			OwnerResources:      &npcRes,
			UnlockedCloudLayers: unlockedCount,
			Garden:              garden,
			Decor:               decor,
			Pets:                pets,
			PendingGifts:        []FriendGiftItem{},
			InteractionQuota:    buildInteractionQuota(cfg, dailyRec, npc.NPCID, true, nowUnix),
			DailyQuest:          questSummary,
			ServerTimeUnix:      nowUnix,
		}
		raw, marshalErr := json.Marshal(resp)
		return string(raw), marshalErr
	}
	if isNPCFriendID(targetID) {
		return "", runtime.NewError("npc friend is not available", 5)
	}

	// 2) Verify target player exists, is not blocked, and is a confirmed friend.
	blocked, err := isBlockedBetween(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to check block status", 13)
	}
	if blocked {
		return "", runtime.NewError("cannot visit this player's garden", 7)
	}

	state, hasEdge, err := getFriendRelationState(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to check friend relationship", 13)
	}
	if !hasEdge || state != nakamaFriendStateFriend {
		return "", runtime.NewError("you can only visit friends' gardens", 7)
	}

	users, err := nk.UsersGetId(ctx, []string{targetID}, nil)
	if err != nil {
		return "", runtime.NewError("failed to read target user", 13)
	}
	if len(users) == 0 || users[0] == nil {
		return "", runtime.NewError("target user not found", 5)
	}

	// 3) Single batch read for target's garden, cloud layers, decor, pets, level, and social profile.
	// Sensitive fields (coin/gem/inventory) are never returned to visitors.
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{
		{Collection: playerStateCollection, Key: playerCloudLayersKey, UserID: targetID},
		{Collection: playerStateCollection, Key: playerGardenKey, UserID: targetID},
		{Collection: playerStateCollection, Key: playerDecorKey, UserID: targetID},
		{Collection: playerStateCollection, Key: playerPetsKey, UserID: targetID},
		{Collection: playerStateCollection, Key: playerStateKey, UserID: targetID},
		{Collection: playerSocialCollection, Key: playerSocialProfileKey, UserID: targetID},
		{Collection: friendInboxGiftsCollection, Key: friendInboxGiftsKey, UserID: targetID},
	})
	if err != nil {
		if logger != nil {
			logger.Error("friend_get_garden storage read failed: caller=%s target=%s err=%v", callerID, targetID, err)
		}
		return "", runtime.NewError("failed to load friend garden", 13)
	}

	cloudLayers := defaultPlayerCloudLayers()
	garden := defaultPlayerGarden()
	decor := defaultPlayerDecor()
	pets := defaultPlayerPets()
	pendingGifts := []FriendGiftItem{}
	ownerRes := defaultPlayerResources()
	level := 1
	var social PlayerSocialProfile

	for _, o := range objs {
		if o == nil || strings.TrimSpace(o.GetValue()) == "" {
			continue
		}
		switch {
		case o.GetCollection() == playerStateCollection && o.GetKey() == playerCloudLayersKey:
			var cl PlayerCloudLayers
			if json.Unmarshal([]byte(o.GetValue()), &cl) == nil && cl.UnlockedCount >= 1 {
				cloudLayers = cl
			}
		case o.GetCollection() == playerStateCollection && o.GetKey() == playerGardenKey:
			var g PlayerGarden
			if json.Unmarshal([]byte(o.GetValue()), &g) == nil {
				if g.Placements == nil {
					g.Placements = []SlotPlacement{}
				}
				g.Placements = normalizeGardenPlacements(g.Placements)
				garden = g
			}
		case o.GetCollection() == playerStateCollection && o.GetKey() == playerDecorKey:
			var d PlayerDecor
			if json.Unmarshal([]byte(o.GetValue()), &d) == nil {
				d.Placements = normalizeDecorPlacements(d.Placements)
				decor = d
			}
		case o.GetCollection() == playerStateCollection && o.GetKey() == playerPetsKey:
			var p PlayerPets
			if json.Unmarshal([]byte(o.GetValue()), &p) == nil {
				p.Placements = normalizePetPlacements(p.Placements)
				pets = p
			}
		case o.GetCollection() == playerStateCollection && o.GetKey() == playerStateKey:
			var res PlayerResources
			if json.Unmarshal([]byte(o.GetValue()), &res) == nil {
				ownerRes = normalizePlayerResources(res)
				if res.Level >= 1 {
					level = res.Level
				}
				if res.UnlockedCloudLayers > cloudLayers.UnlockedCount {
					cloudLayers.UnlockedCount = res.UnlockedCloudLayers
				}
			}
		case o.GetCollection() == playerSocialCollection && o.GetKey() == playerSocialProfileKey:
			var sp PlayerSocialProfile
			if json.Unmarshal([]byte(o.GetValue()), &sp) == nil {
				social = sp
			}
		case o.GetCollection() == friendInboxGiftsCollection && o.GetKey() == friendInboxGiftsKey:
			var inbox FriendGiftInboxRecord
			if json.Unmarshal([]byte(o.GetValue()), &inbox) == nil && inbox.Gifts != nil {
				pendingGifts = inbox.Gifts
			}
		}
	}

	if cloudLayers.UnlockedCount < 1 {
		cloudLayers.UnlockedCount = 1
	}

	// Read-only recalculation at current server time without mutating owner's persisted garden.
	updateGardenDiseaseStateWithRoller(&garden, nowUnix, noNewDiseaseRoller)
	garden = decorateGardenCoins(garden, nowUnix)

	owner := buildFriendSummaryFromUser(users[0], friendRelationFriend, level, social, nowUnix)
	if rel, _, relErr := readFriendshipRecord(ctx, nk, cfg, callerID, targetID); relErr == nil {
		owner.FriendshipLevel = rel.Level
		owner.FriendshipPoints = rel.Points
	}
	quota := buildInteractionQuota(cfg, dailyRec, targetID, false, nowUnix)
	owner.CanSendGiftToday = quota.CanSendGiftToday

	if wallet, walletErr := readPlayerWallet(ctx, nk, targetID); walletErr == nil && len(wallet) > 0 {
		ownerRes = applyWalletToResources(ownerRes, wallet)
	}
	ownerRes.UnlockedCloudLayers = cloudLayers.UnlockedCount
	decoratedOwnerRes := decoratePlayerResources(ownerRes)

	questSummary := recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{Action: QuestActionVisitFriend, Delta: 1}, now)

	resp := FriendGetGardenResponse{
		Owner:               owner,
		OwnerResources:      &decoratedOwnerRes,
		UnlockedCloudLayers: cloudLayers.UnlockedCount,
		Garden:              garden,
		Decor:               decor,
		Pets:                pets,
		PendingGifts:        pendingGifts,
		InteractionQuota:    quota,
		DailyQuest:          questSummary,
		ServerTimeUnix:      nowUnix,
	}

	raw, err := json.Marshal(resp)
	return string(raw), err
}

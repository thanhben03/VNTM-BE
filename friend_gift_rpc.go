package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	friendInboxGiftsCollection = "friend_inbox_gifts"
	friendInboxGiftsKey        = "inbox"
	maxWingedGiftSlotsLayer0   = 8
	maxInboxGiftsStored        = 100
)

type FriendGiftItem struct {
	ID                string      `json:"id"`
	SenderUserID      string      `json:"senderUserId"`
	SenderDisplayName string      `json:"senderDisplayName"`
	SenderLevel       int         `json:"senderLevel"`
	SlotID            string      `json:"slotId"`
	Reward            QuestReward `json:"reward"`
	Day               string      `json:"day"`
	CreatedAt         int64       `json:"createdAt"`
}

type FriendGiftInboxRecord struct {
	Gifts              []FriendGiftItem `json:"gifts"`
	ReceivedDay        string           `json:"receivedDay"`
	ReceivedCountToday int              `json:"receivedCountToday"`
}

type FriendSendGiftRequest struct {
	TargetUserID string `json:"targetUserId"`
	SlotID       string `json:"slotId"`
}

type FriendSendGiftResponse struct {
	Sent             bool                      `json:"sent"`
	TargetUserID     string                    `json:"targetUserId"`
	Gift             FriendGiftItem            `json:"gift"`
	PendingGifts     []FriendGiftItem          `json:"pendingGifts"`
	Friendship       FriendFriendshipDTO       `json:"friendship"`
	InteractionQuota FriendInteractionQuotaDTO `json:"interactionQuota"`
	DailyQuest       *DailyQuestSummary        `json:"dailyQuest,omitempty"`
}

type FriendListGiftsResponse struct {
	Gifts                 []FriendGiftItem `json:"gifts"`
	ReceivedToday         int              `json:"receivedToday"`
	MaxReceivePerDay      int              `json:"maxReceivePerDay"`
	RemainingReceiveToday int              `json:"remainingReceiveToday"`
}

type FriendClaimGiftRequest struct {
	GiftID   string `json:"giftId"`
	ClaimAll bool   `json:"claimAll"`
}

type FriendClaimGiftResponse struct {
	ClaimedCount          int                `json:"claimedCount"`
	ClaimedGifts          []FriendGiftItem   `json:"claimedGifts"`
	RemainingGifts        []FriendGiftItem   `json:"remainingGifts"`
	ReceivedToday         int                `json:"receivedToday"`
	MaxReceivePerDay      int                `json:"maxReceivePerDay"`
	RemainingReceiveToday int                `json:"remainingReceiveToday"`
	Resources             *PlayerResources   `json:"resources,omitempty"`
	Inventory             *PlayerInventory   `json:"inventory,omitempty"`
	LevelUp               *LevelUpResult     `json:"levelUp,omitempty"`
}

func defaultFriendGiftInbox(day string) FriendGiftInboxRecord {
	return FriendGiftInboxRecord{
		Gifts:              []FriendGiftItem{},
		ReceivedDay:        day,
		ReceivedCountToday: 0,
	}
}

func normalizeInboxForDay(rec *FriendGiftInboxRecord, day string) {
	if rec.Gifts == nil {
		rec.Gifts = []FriendGiftItem{}
	}
	if rec.ReceivedDay != day {
		rec.ReceivedDay = day
		rec.ReceivedCountToday = 0
	}
}

func readFriendGiftInbox(ctx context.Context, nk runtime.NakamaModule, userID string, day string) (FriendGiftInboxRecord, string, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: friendInboxGiftsCollection,
		Key:        friendInboxGiftsKey,
		UserID:     userID,
	}})
	if err != nil {
		return FriendGiftInboxRecord{}, "", err
	}
	if len(objs) == 0 || objs[0] == nil || strings.TrimSpace(objs[0].GetValue()) == "" {
		return defaultFriendGiftInbox(day), "", nil
	}
	var rec FriendGiftInboxRecord
	if err := json.Unmarshal([]byte(objs[0].GetValue()), &rec); err != nil {
		return FriendGiftInboxRecord{}, "", err
	}
	normalizeInboxForDay(&rec, day)
	return rec, objs[0].GetVersion(), nil
}

func isValidLayer0GiftSlot(slotID string) bool {
	s := strings.TrimSpace(slotID)
	if !strings.HasPrefix(s, "0_") || len(s) != 3 {
		return false
	}
	idx := int(s[2] - '0')
	return idx >= 0 && idx < maxWingedGiftSlotsLayer0
}

func resolveGiftSlotID(requested string, existing []FriendGiftItem) string {
	occupied := make(map[string]bool, len(existing))
	for _, g := range existing {
		if isValidLayer0GiftSlot(g.SlotID) {
			occupied[g.SlotID] = true
		}
	}
	req := strings.TrimSpace(requested)
	if isValidLayer0GiftSlot(req) && !occupied[req] {
		return req
	}
	for i := 0; i < maxWingedGiftSlotsLayer0; i++ {
		candidate := fmt.Sprintf("0_%d", i)
		if !occupied[candidate] {
			return candidate
		}
	}
	if isValidLayer0GiftSlot(req) {
		return req
	}
	return "0_0"
}

func FriendSendGiftRPC(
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

	var req FriendSendGiftRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	if targetID == "" {
		return "", runtime.NewError("targetUserId is required", 3)
	}
	if targetID == callerID {
		return "", runtime.NewError("cannot send gift to yourself", 3)
	}
	if isNPCFriendID(targetID) {
		return "", runtime.NewError("cannot send daily gift to npc friend", 9)
	}

	_, _, err = verifyCanInteractWithTarget(ctx, nk, callerID, targetID)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	nowUnix := now.Unix()
	day := ictDayKey(now)
	cfg := getFriendConfig()

	dailyRec, dailyVer, _, err := readFriendDailyRecord(ctx, nk, callerID, now)
	if err != nil {
		return "", runtime.NewError("failed to load daily gift quota", 13)
	}
	if dailyRec.GiftedFriends[targetID] {
		return "", runtime.NewError("already sent gift to this friend today", 9)
	}

	actorName, actorLevel := resolveActorInfo(ctx, nk, callerID, 0)

	reward := cfg.DailyGift.Reward
	if reward.Quantity < 1 {
		reward = QuestReward{Type: QuestRewardTypeCoin, Quantity: 100}
	}

	// 1. Add gift to target's inbox with optimistic retry.
	var createdGift FriendGiftItem
	var pendingGifts []FriendGiftItem
	var inboxErr error
	for attempt := 0; attempt < friendInteractMaxRetries; attempt++ {
		inbox, inboxVer, readErr := readFriendGiftInbox(ctx, nk, targetID, day)
		if readErr != nil {
			return "", runtime.NewError("failed to load friend gift inbox", 13)
		}

		// Idempotency guard in case a retry sees our own gift already saved today.
		alreadyInInbox := false
		for _, g := range inbox.Gifts {
			if g.SenderUserID == callerID && g.Day == day {
				createdGift = g
				alreadyInInbox = true
				break
			}
		}

		if !alreadyInInbox {
			assignedSlot := resolveGiftSlotID(req.SlotID, inbox.Gifts)
			createdGift = FriendGiftItem{
				ID:                fmt.Sprintf("gift_%s_%s_%d", day, callerID, nowUnix),
				SenderUserID:      callerID,
				SenderDisplayName: actorName,
				SenderLevel:       actorLevel,
				SlotID:            assignedSlot,
				Reward:            reward,
				Day:               day,
				CreatedAt:         nowUnix,
			}
			inbox.Gifts = append(inbox.Gifts, createdGift)
			if len(inbox.Gifts) > maxInboxGiftsStored {
				inbox.Gifts = inbox.Gifts[len(inbox.Gifts)-maxInboxGiftsStored:]
			}

			rawInbox, marshalErr := json.Marshal(inbox)
			if marshalErr != nil {
				return "", marshalErr
			}
			writeVer := inboxVer
			if writeVer == "" {
				writeVer = "*"
			}
			_, inboxErr = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
				Collection:      friendInboxGiftsCollection,
				Key:             friendInboxGiftsKey,
				UserID:          targetID,
				Value:           string(rawInbox),
				Version:         writeVer,
				PermissionRead:  1,
				PermissionWrite: 0,
			}})
			if inboxErr != nil {
				continue
			}
		}

		pendingGifts = inbox.Gifts
		inboxErr = nil
		break
	}
	if inboxErr != nil {
		if logger != nil {
			logger.Error("friend_send_gift inbox write failed: caller=%s target=%s err=%v", callerID, targetID, inboxErr)
		}
		return "", runtime.NewError("failed to deliver gift, please retry", 13)
	}

	// 2. Mark sender's daily record (with retry on version mismatch).
	for attempt := 0; attempt < friendInteractMaxRetries; attempt++ {
		if attempt > 0 {
			dailyRec, dailyVer, _, err = readFriendDailyRecord(ctx, nk, callerID, now)
			if err != nil {
				break
			}
		}
		dailyRec.GiftedFriends[targetID] = true
		rawDaily, marshalErr := json.Marshal(dailyRec)
		if marshalErr != nil {
			break
		}
		writeDailyVer := dailyVer
		if writeDailyVer == "" {
			writeDailyVer = "*"
		}
		_, writeErr := nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection:      friendDailyCollection,
			Key:             day,
			UserID:          callerID,
			Value:           string(rawDaily),
			Version:         writeDailyVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		}})
		if writeErr == nil {
			break
		}
	}

	// 3. Add friendship points, send Notification code=101, and record Daily Quest progress.
	friendship, _ := addFriendshipPoints(ctx, nk, cfg, callerID, targetID, cfg.DailyGift.FriendshipPoints, nowUnix)

	sendFriendGardenNotification(ctx, nk, callerID, targetID, notificationCodeFriendGift,
		fmt.Sprintf("%s vừa gửi một hộp quà lên tầng 1 vườn của bạn!", actorName),
		map[string]any{
			"action":            "send_gift",
			"giftId":            createdGift.ID,
			"slotId":            createdGift.SlotID,
			"actorUserId":       callerID,
			"actorDisplayName":  actorName,
			"friendshipPoints":  friendship.Points,
			"friendshipLevel":   friendship.Level,
		},
	)

	questSummary := recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{
		Action: QuestActionSendFriendGift,
		Delta:  1,
	}, now)

	resp := FriendSendGiftResponse{
		Sent:             true,
		TargetUserID:     targetID,
		Gift:             createdGift,
		PendingGifts:     pendingGifts,
		Friendship:       friendship,
		InteractionQuota: buildInteractionQuota(cfg, dailyRec, targetID, false, nowUnix),
		DailyQuest:       questSummary,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendListGiftsRPC(
	ctx context.Context,
	_ runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	_ string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	day := ictDayKey(now)
	cfg := getFriendConfig()

	inbox, _, err := readFriendGiftInbox(ctx, nk, callerID, day)
	if err != nil {
		return "", runtime.NewError("failed to load gift inbox", 13)
	}

	maxRecv := cfg.DailyGift.MaxReceivePerDay
	rem := remainingQuota(maxRecv, inbox.ReceivedCountToday)
	resp := FriendListGiftsResponse{
		Gifts:                 inbox.Gifts,
		ReceivedToday:         inbox.ReceivedCountToday,
		MaxReceivePerDay:      maxRecv,
		RemainingReceiveToday: rem,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendClaimGiftRPC(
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

	var req FriendClaimGiftRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return "", runtime.NewError("invalid json payload", 3)
		}
	}
	giftID := strings.TrimSpace(req.GiftID)
	if !req.ClaimAll && giftID == "" {
		return "", runtime.NewError("giftId or claimAll is required", 3)
	}

	now := friendNowFn()
	day := ictDayKey(now)
	cfg := getFriendConfig()
	maxRecv := cfg.DailyGift.MaxReceivePerDay

	var lastErr error
	for attempt := 0; attempt < friendInteractMaxRetries; attempt++ {
		resp, retryable, attemptErr := attemptFriendClaimGift(ctx, nk, callerID, day, giftID, req.ClaimAll, maxRecv, now)
		if attemptErr == nil {
			raw, marshalErr := json.Marshal(resp)
			return string(raw), marshalErr
		}
		if !retryable {
			return "", attemptErr
		}
		lastErr = attemptErr
	}

	if logger != nil {
		logger.Error("friend_claim_gift failed: caller=%s err=%v", callerID, lastErr)
	}
	return "", runtime.NewError("failed to claim gift, please retry", 13)
}

func attemptFriendClaimGift(
	ctx context.Context,
	nk runtime.NakamaModule,
	callerID string,
	day string,
	giftID string,
	claimAll bool,
	maxRecv int,
	_ time.Time,
) (FriendClaimGiftResponse, bool, error) {
	inbox, inboxVer, err := readFriendGiftInbox(ctx, nk, callerID, day)
	if err != nil {
		return FriendClaimGiftResponse{}, false, runtime.NewError("failed to load gift inbox", 13)
	}
	if len(inbox.Gifts) == 0 {
		return FriendClaimGiftResponse{}, false, runtime.NewError("no gifts available to claim", 9)
	}
	remainingCap := remainingQuota(maxRecv, inbox.ReceivedCountToday)
	if remainingCap <= 0 {
		return FriendClaimGiftResponse{}, false, runtime.NewError("daily gift receive limit reached", 9)
	}

	claimed := make([]FriendGiftItem, 0, minInt(len(inbox.Gifts), remainingCap))
	remaining := make([]FriendGiftItem, 0, len(inbox.Gifts))

	if claimAll {
		for _, g := range inbox.Gifts {
			if len(claimed) < remainingCap {
				claimed = append(claimed, g)
			} else {
				remaining = append(remaining, g)
			}
		}
	} else {
		found := false
		for _, g := range inbox.Gifts {
			if !found && g.ID == giftID {
				claimed = append(claimed, g)
				found = true
				continue
			}
			remaining = append(remaining, g)
		}
		if !found {
			return FriendClaimGiftResponse{}, false, runtime.NewError("gift not found or already claimed", 5)
		}
	}

	if len(claimed) == 0 {
		return FriendClaimGiftResponse{}, false, runtime.NewError("no gifts available to claim", 9)
	}

	resources, resourcesVer, err := readPlayerResources(ctx, nk, callerID)
	if err != nil {
		return FriendClaimGiftResponse{}, false, runtime.NewError("failed to load resources", 13)
	}
	inv, invVer, err := readPlayerInventory(ctx, nk, callerID)
	if err != nil {
		return FriendClaimGiftResponse{}, false, runtime.NewError("failed to load inventory", 13)
	}

	walletChangeset := map[string]int64{}
	totalExp := 0
	invChanged := false
	resourcesChanged := false

	for _, g := range claimed {
		r := g.Reward
		if r.Quantity < 1 {
			continue
		}
		switch r.Type {
		case QuestRewardTypeCoin:
			walletChangeset[shopCurrencyCoin] += int64(r.Quantity)
		case QuestRewardTypeGem:
			walletChangeset[shopCurrencyGem] += int64(r.Quantity)
		case QuestRewardTypeExp:
			totalExp += r.Quantity
		case QuestRewardTypeItem:
			if err := AddInventoryItem(&inv, r.ItemID, r.Quantity); err != nil {
				return FriendClaimGiftResponse{}, false, err
			}
			invChanged = true
		}
	}

	var levelUp *LevelUpResult
	if totalExp > 0 {
		lvlRes, err := AddPlayerExp(&resources, totalExp)
		if err != nil {
			return FriendClaimGiftResponse{}, false, err
		}
		resourcesChanged = true
		if lvlRes.LeveledUp {
			if err := GrantLevelUpRewards(&inv, lvlRes); err != nil {
				return FriendClaimGiftResponse{}, false, err
			}
			if len(lvlRes.Rewards) > 0 {
				invChanged = true
			}
			levelUp = &lvlRes
		}
	}

	inbox.Gifts = remaining
	inbox.ReceivedCountToday += len(claimed)
	rawInbox, err := json.Marshal(inbox)
	if err != nil {
		return FriendClaimGiftResponse{}, false, err
	}
	writeInboxVer := inboxVer
	if writeInboxVer == "" {
		writeInboxVer = "*"
	}

	writes := []*runtime.StorageWrite{{
		Collection:      friendInboxGiftsCollection,
		Key:             friendInboxGiftsKey,
		UserID:          callerID,
		Value:           string(rawInbox),
		Version:         writeInboxVer,
		PermissionRead:  1,
		PermissionWrite: 0,
	}}

	if resourcesChanged {
		rawRes, err := json.Marshal(playerResourcesForStorage(resources))
		if err != nil {
			return FriendClaimGiftResponse{}, false, err
		}
		writeResVer := resourcesVer
		if writeResVer == "" {
			writeResVer = "*"
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection:      playerStateCollection,
			Key:             playerStateKey,
			UserID:          callerID,
			Value:           string(rawRes),
			Version:         writeResVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		})
	}

	if invChanged {
		rawInv, err := json.Marshal(normalizePlayerInventory(inv))
		if err != nil {
			return FriendClaimGiftResponse{}, false, err
		}
		writeInvVer := invVer
		if writeInvVer == "" {
			writeInvVer = "*"
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection:      playerStateCollection,
			Key:             playerInventoryKey,
			UserID:          callerID,
			Value:           string(rawInv),
			Version:         writeInvVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		})
	}

	var walletUpdates []*runtime.WalletUpdate
	if len(walletChangeset) > 0 {
		walletUpdates = []*runtime.WalletUpdate{{
			UserID:    callerID,
			Changeset: walletChangeset,
			Metadata: map[string]interface{}{
				"source": "friend_claim_gift",
			},
		}}
		resources.Coin += int(walletChangeset[shopCurrencyCoin])
		resources.Gem += int(walletChangeset[shopCurrencyGem])
	}

	if _, _, err := nk.MultiUpdate(ctx, nil, writes, nil, walletUpdates, true); err != nil {
		return FriendClaimGiftResponse{}, true, err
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

	return FriendClaimGiftResponse{
		ClaimedCount:          len(claimed),
		ClaimedGifts:          claimed,
		RemainingGifts:        remaining,
		ReceivedToday:         inbox.ReceivedCountToday,
		MaxReceivePerDay:      maxRecv,
		RemainingReceiveToday: remainingQuota(maxRecv, inbox.ReceivedCountToday),
		Resources:             &decoratedRes,
		Inventory:             outInv,
		LevelUp:               levelUp,
	}, false, nil
}

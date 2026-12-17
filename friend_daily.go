package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	friendDailyCollection     = "friend_daily"
	friendGardenLogCollection = "friend_garden_log"
	friendGardenLogKey        = "recent"
	maxFriendGardenLogEntries = 30

	friendLogActionHelpWater        = "help_water"
	friendLogActionHelpTreatDisease = "help_treat_disease"
	friendLogActionStealCoin        = "steal_coin"
	friendLogActionDropBug          = "drop_bug"

	notificationCodeFriendGift        = 101
	notificationCodeFriendGardenHelp  = 102
	notificationCodeFriendGardenAlert = 103
)

type FriendDailyRecord struct {
	WaterTotal            int              `json:"waterTotal"`
	WaterByFriend         map[string]int   `json:"waterByFriend,omitempty"`
	TreatTotal            int              `json:"treatTotal"`
	TreatByFriend         map[string]int   `json:"treatByFriend,omitempty"`
	StealTotal            int              `json:"stealTotal"`
	StealByFriend         map[string]int   `json:"stealByFriend,omitempty"`
	DropBugTotal          int              `json:"dropBugTotal"`
	DropBugByFriend       map[string]int   `json:"dropBugByFriend,omitempty"`
	DropBugLastAtByFriend map[string]int64 `json:"dropBugLastAtByFriend,omitempty"`
	GiftedFriends         map[string]bool  `json:"giftedFriends,omitempty"`
	NpcWateredSlots       map[string]bool  `json:"npcWateredSlots,omitempty"`
	NpcTreatedSlots       map[string]bool  `json:"npcTreatedSlots,omitempty"`
	NpcStolenSlots        map[string]bool  `json:"npcStolenSlots,omitempty"`
	NpcDroppedBugSlots    map[string]bool  `json:"npcDroppedBugSlots,omitempty"`
}

func defaultFriendDailyRecord() FriendDailyRecord {
	return FriendDailyRecord{
		WaterByFriend:         map[string]int{},
		TreatByFriend:         map[string]int{},
		StealByFriend:         map[string]int{},
		DropBugByFriend:       map[string]int{},
		DropBugLastAtByFriend: map[string]int64{},
		GiftedFriends:         map[string]bool{},
		NpcWateredSlots:       map[string]bool{},
		NpcTreatedSlots:       map[string]bool{},
		NpcStolenSlots:        map[string]bool{},
		NpcDroppedBugSlots:    map[string]bool{},
	}
}

func ensureFriendDailyMaps(r *FriendDailyRecord) {
	if r.WaterByFriend == nil {
		r.WaterByFriend = map[string]int{}
	}
	if r.TreatByFriend == nil {
		r.TreatByFriend = map[string]int{}
	}
	if r.StealByFriend == nil {
		r.StealByFriend = map[string]int{}
	}
	if r.DropBugByFriend == nil {
		r.DropBugByFriend = map[string]int{}
	}
	if r.DropBugLastAtByFriend == nil {
		r.DropBugLastAtByFriend = map[string]int64{}
	}
	if r.GiftedFriends == nil {
		r.GiftedFriends = map[string]bool{}
	}
	if r.NpcWateredSlots == nil {
		r.NpcWateredSlots = map[string]bool{}
	}
	if r.NpcTreatedSlots == nil {
		r.NpcTreatedSlots = map[string]bool{}
	}
	if r.NpcStolenSlots == nil {
		r.NpcStolenSlots = map[string]bool{}
	}
	if r.NpcDroppedBugSlots == nil {
		r.NpcDroppedBugSlots = map[string]bool{}
	}
}

func npcSlotDailyKey(npcID, slotID string) string {
	return strings.TrimSpace(npcID) + ":" + strings.TrimSpace(slotID)
}

func readFriendDailyRecord(ctx context.Context, nk runtime.NakamaModule, userID string, now time.Time) (FriendDailyRecord, string, string, error) {
	day := ictDayKey(now)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: friendDailyCollection,
		Key:        day,
		UserID:     userID,
	}})
	if err != nil {
		return FriendDailyRecord{}, "", day, err
	}
	if len(objs) == 0 || objs[0] == nil || strings.TrimSpace(objs[0].GetValue()) == "" {
		return defaultFriendDailyRecord(), "", day, nil
	}
	var rec FriendDailyRecord
	if err := json.Unmarshal([]byte(objs[0].GetValue()), &rec); err != nil {
		return FriendDailyRecord{}, "", day, err
	}
	ensureFriendDailyMaps(&rec)
	return rec, objs[0].GetVersion(), day, nil
}

func remainingQuota(limit, used int) int {
	rem := limit - used
	if rem < 0 {
		return 0
	}
	return rem
}

func buildInteractionQuota(cfg FriendConfig, rec FriendDailyRecord, targetID string, isNPC bool, nowUnix int64) FriendInteractionQuotaDTO {
	ensureFriendDailyMaps(&rec)
	waterTotalRem := remainingQuota(cfg.HelpRewards.Water.DailyLimitTotal, rec.WaterTotal)
	waterFriendRem := minInt(waterTotalRem, remainingQuota(cfg.HelpRewards.Water.DailyLimitPerFriend, rec.WaterByFriend[targetID]))

	treatTotalRem := remainingQuota(cfg.HelpRewards.TreatDisease.DailyLimitTotal, rec.TreatTotal)
	treatFriendRem := minInt(treatTotalRem, remainingQuota(cfg.HelpRewards.TreatDisease.DailyLimitPerFriend, rec.TreatByFriend[targetID]))

	stealTotalRem := remainingQuota(cfg.Competitive.StealDailyLimitTotal, rec.StealTotal)
	stealFriendRem := minInt(stealTotalRem, remainingQuota(cfg.Competitive.StealDailyLimitPerFriend, rec.StealByFriend[targetID]))

	bugTotalRem := remainingQuota(cfg.Competitive.DropBugDailyLimitTotal, rec.DropBugTotal)
	bugFriendRem := minInt(bugTotalRem, remainingQuota(cfg.Competitive.DropBugDailyLimitPerFriend, rec.DropBugByFriend[targetID]))

	var cooldownRem int64
	if lastDrop, ok := rec.DropBugLastAtByFriend[targetID]; ok && lastDrop > 0 && cfg.Competitive.DropBugCooldownSeconds > 0 {
		elapsed := nowUnix - lastDrop
		if elapsed < cfg.Competitive.DropBugCooldownSeconds {
			cooldownRem = cfg.Competitive.DropBugCooldownSeconds - elapsed
		}
	}

	canGift := !isNPC && !rec.GiftedFriends[targetID]

	return FriendInteractionQuotaDTO{
		WaterRemainingTotal:             waterTotalRem,
		WaterRemainingForFriend:         waterFriendRem,
		TreatRemainingTotal:             treatTotalRem,
		TreatRemainingForFriend:         treatFriendRem,
		StealRemainingTotal:             stealTotalRem,
		StealRemainingForFriend:         stealFriendRem,
		DropBugRemainingTotal:           bugTotalRem,
		DropBugRemainingForFriend:       bugFriendRem,
		DropBugCooldownRemainingSeconds: cooldownRem,
		CanSendGiftToday:                canGift,
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// applyNPCDailyOverlay reflects the caller's interactions on the NPC sample garden within the current ICT day.
func applyNPCDailyOverlay(garden *PlayerGarden, npcID string, rec FriendDailyRecord, nowUnix int64) {
	if garden == nil {
		return
	}
	ensureFriendDailyMaps(&rec)
	for i := range garden.Placements {
		p := &garden.Placements[i]
		if p.Plant == nil {
			continue
		}
		key := npcSlotDailyKey(npcID, p.SlotID)
		if rec.NpcWateredSlots[key] && p.Plant.GrowthStartedAt < 1 {
			started := nowUnix - 2
			if started < 1 {
				started = 1
			}
			p.Plant.WateredAt = started
			p.Plant.GrowthStartedAt = started
		}
		if rec.NpcTreatedSlots[key] && p.Plant.Disease != nil {
			p.Plant.Disease = nil
			p.Plant.DiseaseProtectionUntil = nowUnix + 12*secondsPerHour
		}
		if rec.NpcDroppedBugSlots[key] && p.Plant.Disease == nil && p.Plant.GrowthStartedAt > 0 {
			diseaseType := pickDiseaseTypeForSeed(p.Plant.SeedItemID)
			p.Plant.Disease = &PlantDisease{
				Type:      diseaseType,
				Severity:  diseaseSeverityForType(diseaseType),
				StartedAt: nowUnix,
			}
			p.Plant.DiseaseOccurred = true
		}
		if rec.NpcStolenSlots[key] {
			// Leave 1 coin visible to show minimum owner protection while preventing repeat steals on the same NPC slot today.
			p.Plant.CoinBanked = 1
			p.Plant.CoinAccrualAt = nowUnix
		}
	}
	*garden = decorateGardenCoins(*garden, nowUnix)
}

type FriendGardenLogEntry struct {
	ID               string `json:"id"`
	ActorUserID      string `json:"actorUserId"`
	ActorDisplayName string `json:"actorDisplayName"`
	ActorLevel       int    `json:"actorLevel"`
	Action           string `json:"action"`
	SlotID           string `json:"slotId"`
	Amount           int    `json:"amount,omitempty"`
	DiseaseType      string `json:"diseaseType,omitempty"`
	CreatedAt        int64  `json:"createdAt"`
}

type FriendGardenLogRecord struct {
	Entries []FriendGardenLogEntry `json:"entries"`
}

func readFriendGardenLog(ctx context.Context, nk runtime.NakamaModule, ownerUserID string) (FriendGardenLogRecord, string, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: friendGardenLogCollection,
		Key:        friendGardenLogKey,
		UserID:     ownerUserID,
	}})
	if err != nil {
		return FriendGardenLogRecord{}, "", err
	}
	if len(objs) == 0 || objs[0] == nil || strings.TrimSpace(objs[0].GetValue()) == "" {
		return FriendGardenLogRecord{Entries: []FriendGardenLogEntry{}}, "", nil
	}
	var rec FriendGardenLogRecord
	if err := json.Unmarshal([]byte(objs[0].GetValue()), &rec); err != nil {
		return FriendGardenLogRecord{Entries: []FriendGardenLogEntry{}}, "", err
	}
	if rec.Entries == nil {
		rec.Entries = []FriendGardenLogEntry{}
	}
	return rec, objs[0].GetVersion(), nil
}

func appendFriendGardenLog(ctx context.Context, nk runtime.NakamaModule, ownerUserID string, entry FriendGardenLogEntry) error {
	if strings.TrimSpace(ownerUserID) == "" || isNPCFriendID(ownerUserID) {
		return nil
	}
	if entry.ID == "" {
		entry.ID = fmt.Sprintf("%d_%s_%s", entry.CreatedAt, entry.Action, entry.SlotID)
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		rec, ver, err := readFriendGardenLog(ctx, nk, ownerUserID)
		if err != nil {
			return err
		}
		next := make([]FriendGardenLogEntry, 0, minInt(len(rec.Entries)+1, maxFriendGardenLogEntries))
		next = append(next, entry)
		for i := 0; i < len(rec.Entries) && len(next) < maxFriendGardenLogEntries; i++ {
			next = append(next, rec.Entries[i])
		}
		raw, err := json.Marshal(FriendGardenLogRecord{Entries: next})
		if err != nil {
			return err
		}
		writeVer := ver
		if writeVer == "" {
			writeVer = "*"
		}
		_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection:      friendGardenLogCollection,
			Key:             friendGardenLogKey,
			UserID:          ownerUserID,
			Value:           string(raw),
			Version:         writeVer,
			PermissionRead:  1,
			PermissionWrite: 0,
		}})
		if err == nil {
			return nil
		}
		lastErr = err
	}
	return lastErr
}

func pickDiseaseTypeForSeed(seedItemID string) string {
	if def, err := flowerDefinitionForSeed(seedItemID); err == nil {
		for _, dt := range def.Disease {
			trimmed := strings.TrimSpace(dt)
			if trimmed != "" {
				return trimmed
			}
		}
	}
	return "buom"
}

func diseaseSeverityForType(diseaseType string) int {
	for _, d := range diseaseDefinitions {
		if strings.EqualFold(d.Type, diseaseType) && d.Severity > 0 {
			return d.Severity
		}
	}
	return 1
}

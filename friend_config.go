package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	friendConfigCollection = "catalog"
	friendConfigKey        = "friend_config"
)

type FriendHelpRewardConfig struct {
	Coin                int `json:"coin"`
	Exp                 int `json:"exp"`
	FriendshipPoints    int `json:"friendshipPoints"`
	DailyLimitTotal     int `json:"dailyLimitTotal"`
	DailyLimitPerFriend int `json:"dailyLimitPerFriend"`
}

type FriendHelpRewardsConfig struct {
	Water        FriendHelpRewardConfig `json:"water"`
	TreatDisease FriendHelpRewardConfig `json:"treatDisease"`
}

type FriendCompetitiveConfig struct {
	StealCoinPercent          float64 `json:"stealCoinPercent"`
	StealCoinMaxPerPot        int     `json:"stealCoinMaxPerPot"`
	StealDailyLimitTotal      int     `json:"stealDailyLimitTotal"`
	StealDailyLimitPerFriend  int     `json:"stealDailyLimitPerFriend"`
	DropBugDailyLimitTotal    int     `json:"dropBugDailyLimitTotal"`
	DropBugDailyLimitPerFriend int    `json:"dropBugDailyLimitPerFriend"`
	DropBugCooldownSeconds    int64   `json:"dropBugCooldownSeconds"`
}

type FriendDailyGiftConfig struct {
	FriendshipPoints int         `json:"friendshipPoints"`
	Reward           QuestReward `json:"reward"`
	MaxReceivePerDay int         `json:"maxReceivePerDay"`
}

type FriendshipLevelDefinition struct {
	Level     int    `json:"level"`
	MinPoints int    `json:"minPoints"`
	Title     string `json:"title"`
}

type NPCFriendDefinition struct {
	NPCID               string `json:"npcId"`
	DisplayName         string `json:"displayName"`
	AvatarID            string `json:"avatarId"`
	Level               int    `json:"level"`
	UnlockedCloudLayers int    `json:"unlockedCloudLayers"`
	Enabled             bool   `json:"enabled"`
}

type FriendConfig struct {
	MaxFriends       int                         `json:"maxFriends"`
	MaxPendingSent   int                         `json:"maxPendingSent"`
	SearchLimit      int                         `json:"searchLimit"`
	RecommendLimit   int                         `json:"recommendLimit"`
	FriendCodeLength int                         `json:"friendCodeLength"`
	HelpRewards      FriendHelpRewardsConfig     `json:"helpRewards"`
	Competitive      FriendCompetitiveConfig     `json:"competitive"`
	DailyGift        FriendDailyGiftConfig       `json:"dailyGift"`
	FriendshipLevels []FriendshipLevelDefinition `json:"friendshipLevels"`
	NPCFriends       []NPCFriendDefinition       `json:"npcFriends"`
}

//go:embed friend_config.json
var defaultFriendConfigRaw []byte
var activeFriendConfig, activeFriendConfigError = parseFriendConfig(defaultFriendConfigRaw)

func parseFriendConfig(raw []byte) (FriendConfig, error) {
	var cfg FriendConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return FriendConfig{}, err
	}
	if cfg.MaxFriends < 1 || cfg.MaxFriends > 1000 {
		return FriendConfig{}, fmt.Errorf("maxFriends must be in [1, 1000], got %d", cfg.MaxFriends)
	}
	if cfg.MaxPendingSent < 1 || cfg.MaxPendingSent > 500 {
		return FriendConfig{}, fmt.Errorf("maxPendingSent must be in [1, 500], got %d", cfg.MaxPendingSent)
	}
	if cfg.SearchLimit < 1 || cfg.SearchLimit > 100 {
		return FriendConfig{}, fmt.Errorf("searchLimit must be in [1, 100], got %d", cfg.SearchLimit)
	}
	if cfg.RecommendLimit < 1 || cfg.RecommendLimit > 100 {
		return FriendConfig{}, fmt.Errorf("recommendLimit must be in [1, 100], got %d", cfg.RecommendLimit)
	}
	if cfg.FriendCodeLength < 6 || cfg.FriendCodeLength > 16 {
		return FriendConfig{}, fmt.Errorf("friendCodeLength must be in [6, 16], got %d", cfg.FriendCodeLength)
	}
	if cfg.DailyGift.MaxReceivePerDay < 0 {
		return FriendConfig{}, fmt.Errorf("dailyGift.maxReceivePerDay must be >= 0")
	}
	if cfg.DailyGift.Reward.Quantity > 0 {
		if err := validateQuestReward(cfg.DailyGift.Reward); err != nil {
			return FriendConfig{}, fmt.Errorf("dailyGift.reward: %w", err)
		}
	}
	if len(cfg.FriendshipLevels) == 0 {
		return FriendConfig{}, fmt.Errorf("friendshipLevels must not be empty")
	}
	prevMin := -1
	for i, fl := range cfg.FriendshipLevels {
		if fl.Level != i+1 {
			return FriendConfig{}, fmt.Errorf("friendshipLevels[%d].level must be %d, got %d", i, i+1, fl.Level)
		}
		if fl.MinPoints < 0 || fl.MinPoints <= prevMin {
			return FriendConfig{}, fmt.Errorf("friendshipLevels[%d].minPoints must be strictly increasing, got %d", i, fl.MinPoints)
		}
		if strings.TrimSpace(fl.Title) == "" {
			return FriendConfig{}, fmt.Errorf("friendshipLevels[%d].title must not be empty", i)
		}
		prevMin = fl.MinPoints
	}

	seenNPC := make(map[string]bool, len(cfg.NPCFriends))
	for i, npc := range cfg.NPCFriends {
		id := strings.TrimSpace(npc.NPCID)
		if id == "" || id != npc.NPCID {
			return FriendConfig{}, fmt.Errorf("npcFriends[%d].npcId invalid: %q", i, npc.NPCID)
		}
		if seenNPC[id] {
			return FriendConfig{}, fmt.Errorf("duplicate npcId %q", id)
		}
		seenNPC[id] = true
		if strings.TrimSpace(npc.DisplayName) == "" {
			return FriendConfig{}, fmt.Errorf("npcFriends[%d].displayName must not be empty", i)
		}
		if npc.Level < 1 {
			return FriendConfig{}, fmt.Errorf("npcFriends[%d].level must be >= 1", i)
		}
		if npc.UnlockedCloudLayers < 1 {
			return FriendConfig{}, fmt.Errorf("npcFriends[%d].unlockedCloudLayers must be >= 1", i)
		}
	}

	return cloneFriendConfig(cfg), nil
}

func cloneFriendConfig(in FriendConfig) FriendConfig {
	out := in
	out.FriendshipLevels = append([]FriendshipLevelDefinition(nil), in.FriendshipLevels...)
	out.NPCFriends = append([]NPCFriendDefinition(nil), in.NPCFriends...)
	return out
}

func getFriendConfig() FriendConfig {
	masterDataMu.RLock()
	defer masterDataMu.RUnlock()
	return cloneFriendConfig(activeFriendConfig)
}

func bootstrapFriendConfig(ctx context.Context, nk runtime.NakamaModule) error {
	if activeFriendConfigError != nil {
		return activeFriendConfigError
	}

	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: friendConfigCollection,
		Key:        friendConfigKey,
		UserID:     "",
	}})
	if err != nil {
		return err
	}
	if len(objs) > 0 && objs[0] != nil && strings.TrimSpace(objs[0].GetValue()) != "" {
		parsed, parseErr := parseFriendConfig([]byte(objs[0].GetValue()))
		if parseErr != nil {
			return parseErr
		}
		masterDataMu.Lock()
		activeFriendConfig = parsed
		masterDataMu.Unlock()
		return nil
	}

	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      friendConfigCollection,
		Key:             friendConfigKey,
		UserID:          "",
		Value:           string(defaultFriendConfigRaw),
		PermissionRead:  2,
		PermissionWrite: 0,
	}})
	return err
}

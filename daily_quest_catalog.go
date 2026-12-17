package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	dailyQuestCatalogCollection = "catalog"
	dailyQuestCatalogKey        = "daily_quest_catalog"
)

type DailyQuestTaskDefinition struct {
	TaskID       string `json:"taskId"`
	Action       string `json:"action"`
	FilterItemID string `json:"filterItemId,omitempty"`
	Target       int    `json:"target"`
	Description  string `json:"description"`
}

type DailyQuestRoundDefinition struct {
	Round       int                        `json:"round"`
	Tasks       []DailyQuestTaskDefinition `json:"tasks"`
	Reward      QuestReward                `json:"reward"`
	LuckyReward *QuestReward               `json:"luckyReward,omitempty"`
	LuckyChance float64                    `json:"luckyChance,omitempty"`
}

type DailyQuestCatalog struct {
	Rounds []DailyQuestRoundDefinition `json:"rounds"`
}

//go:embed daily_quest_catalog.json
var defaultDailyQuestCatalog []byte
var dailyQuestCatalog, dailyQuestCatalogError = parseDailyQuestCatalog(defaultDailyQuestCatalog)

func isValidDailyQuestAction(action string) bool {
	switch action {
	case QuestActionPlantSeed,
		QuestActionWaterPlant,
		QuestActionFertilizePlant,
		QuestActionHarvestPlant,
		QuestActionTreatDisease,
		QuestActionCollectFlowerCoin,
		QuestActionAddFriend,
		QuestActionVisitFriend,
		QuestActionHelpWaterFriend,
		QuestActionHelpTreatFriend,
		QuestActionSendFriendGift:
		return true
	default:
		return false
	}
}

func validateQuestReward(reward QuestReward) error {
	if reward.Quantity < 1 {
		return fmt.Errorf("reward quantity must be positive: %d", reward.Quantity)
	}
	switch reward.Type {
	case QuestRewardTypeItem:
		if reward.ItemID == "" || strings.TrimSpace(reward.ItemID) != reward.ItemID {
			return fmt.Errorf("item reward requires valid itemId: %q", reward.ItemID)
		}
		return nil
	case QuestRewardTypeCoin, QuestRewardTypeGem, QuestRewardTypeExp:
		if reward.ItemID != "" {
			return fmt.Errorf("%s reward must not set itemId: %q", reward.Type, reward.ItemID)
		}
		return nil
	default:
		return fmt.Errorf("invalid reward type: %q", reward.Type)
	}
}

func parseDailyQuestCatalog(raw []byte) (DailyQuestCatalog, error) {
	var catalog DailyQuestCatalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return DailyQuestCatalog{}, err
	}
	if len(catalog.Rounds) == 0 {
		return DailyQuestCatalog{}, fmt.Errorf("daily quest catalog has no rounds")
	}

	rounds := make([]DailyQuestRoundDefinition, len(catalog.Rounds))
	for i, round := range catalog.Rounds {
		expectedRound := i + 1
		if round.Round != expectedRound {
			return DailyQuestCatalog{}, fmt.Errorf("daily quest round at index %d must be %d, got %d", i, expectedRound, round.Round)
		}
		if len(round.Tasks) == 0 {
			return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d must have at least 1 task", round.Round)
		}

		seenTasks := make(map[string]bool, len(round.Tasks))
		for j, task := range round.Tasks {
			if task.TaskID == "" || strings.TrimSpace(task.TaskID) != task.TaskID {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d task %d has invalid taskId %q", round.Round, j, task.TaskID)
			}
			if seenTasks[task.TaskID] {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d has duplicate taskId %q", round.Round, task.TaskID)
			}
			seenTasks[task.TaskID] = true

			if !isValidDailyQuestAction(task.Action) {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d task %q has invalid action %q", round.Round, task.TaskID, task.Action)
			}
			if strings.TrimSpace(task.FilterItemID) != task.FilterItemID {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d task %q has invalid filterItemId %q", round.Round, task.TaskID, task.FilterItemID)
			}
			if task.Target < 1 {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d task %q target must be >= 1", round.Round, task.TaskID)
			}
			if strings.TrimSpace(task.Description) == "" {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d task %q requires description", round.Round, task.TaskID)
			}
		}

		if err := validateQuestReward(round.Reward); err != nil {
			return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d reward: %w", round.Round, err)
		}
		if math.IsNaN(round.LuckyChance) || math.IsInf(round.LuckyChance, 0) {
			return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d luckyChance must be finite", round.Round)
		}
		if round.LuckyReward == nil {
			if round.LuckyChance != 0 {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d luckyChance must be 0 when luckyReward is absent", round.Round)
			}
		} else {
			if err := validateQuestReward(*round.LuckyReward); err != nil {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d luckyReward: %w", round.Round, err)
			}
			if round.LuckyChance <= 0 || round.LuckyChance > 1 {
				return DailyQuestCatalog{}, fmt.Errorf("daily quest round %d luckyChance must be in (0, 1], got %v", round.Round, round.LuckyChance)
			}
		}

		rounds[i] = cloneDailyQuestRound(round)
	}

	return DailyQuestCatalog{Rounds: rounds}, nil
}

func cloneQuestRewardPtr(reward *QuestReward) *QuestReward {
	if reward == nil {
		return nil
	}
	copyReward := *reward
	return &copyReward
}

func cloneDailyQuestRound(round DailyQuestRoundDefinition) DailyQuestRoundDefinition {
	out := round
	if len(round.Tasks) > 0 {
		out.Tasks = append([]DailyQuestTaskDefinition(nil), round.Tasks...)
	}
	out.LuckyReward = cloneQuestRewardPtr(round.LuckyReward)
	return out
}

func listDailyQuestRounds() []DailyQuestRoundDefinition {
	masterDataMu.RLock()
	defer masterDataMu.RUnlock()

	out := make([]DailyQuestRoundDefinition, len(dailyQuestCatalog.Rounds))
	for i, round := range dailyQuestCatalog.Rounds {
		out[i] = cloneDailyQuestRound(round)
	}
	return out
}

func getDailyQuestRound(round int) (DailyQuestRoundDefinition, int, bool) {
	masterDataMu.RLock()
	defer masterDataMu.RUnlock()

	total := len(dailyQuestCatalog.Rounds)
	if round < 1 || round > total {
		return DailyQuestRoundDefinition{}, total, false
	}
	return cloneDailyQuestRound(dailyQuestCatalog.Rounds[round-1]), total, true
}

// Storage is authoritative after the first boot; bundled JSON seeds new deployments.
func bootstrapDailyQuestCatalog(ctx context.Context, nk runtime.NakamaModule) error {
	if dailyQuestCatalogError != nil {
		return dailyQuestCatalogError
	}
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: dailyQuestCatalogCollection,
		Key:        dailyQuestCatalogKey,
		UserID:     "",
	}})
	if err != nil {
		return err
	}
	if len(objects) > 0 {
		catalog, err := parseDailyQuestCatalog([]byte(objects[0].GetValue()))
		if err != nil {
			return err
		}
		masterDataMu.Lock()
		dailyQuestCatalog = catalog
		masterDataMu.Unlock()
		return nil
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      dailyQuestCatalogCollection,
		Key:             dailyQuestCatalogKey,
		UserID:          "",
		Value:           string(defaultDailyQuestCatalog),
		Version:         "*",
		PermissionRead:  2,
		PermissionWrite: 0,
	}})
	return err
}

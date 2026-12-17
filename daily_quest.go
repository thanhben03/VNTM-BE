package main

import (
	"time"
)

const (
	dailyQuestCollection = "daily_quest"
)

const (
	QuestActionPlantSeed         = "plant_seed"
	QuestActionWaterPlant        = "water_plant"
	QuestActionFertilizePlant    = "fertilize_plant"
	QuestActionHarvestPlant      = "harvest_plant"
	QuestActionTreatDisease      = "treat_disease"
	QuestActionCollectFlowerCoin = "collect_flower_coin"
	QuestActionAddFriend         = "add_friend"
	QuestActionVisitFriend       = "visit_friend_garden"
	QuestActionHelpWaterFriend   = "help_water_friend"
	QuestActionHelpTreatFriend   = "help_treat_friend"
	QuestActionSendFriendGift    = "send_friend_gift"
)

const (
	QuestRewardTypeItem = "item"
	QuestRewardTypeCoin = "coin"
	QuestRewardTypeGem  = "gem"
	QuestRewardTypeExp  = "exp"
)

var ictLocation = time.FixedZone("ICT", 7*60*60)

func ictDayKey(now time.Time) string {
	return now.In(ictLocation).Format(time.DateOnly)
}

func nextICTMidnightUnix(now time.Time) int64 {
	local := now.In(ictLocation)
	nextMidnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, ictLocation)
	return nextMidnight.Unix()
}

type QuestReward struct {
	Type     string `json:"type"`
	ItemID   string `json:"itemId,omitempty"`
	Quantity int    `json:"quantity"`
}

type DailyQuestTaskState struct {
	TaskID       string `json:"taskId"`
	Action       string `json:"action"`
	FilterItemID string `json:"filterItemId,omitempty"`
	Description  string `json:"description"`
	Progress     int    `json:"progress"`
	Target       int    `json:"target"`
}

type DailyQuestClaimRecord struct {
	Round          int          `json:"round"`
	Reward         QuestReward  `json:"reward"`
	LuckyTriggered bool         `json:"luckyTriggered"`
	LuckyReward    *QuestReward `json:"luckyReward,omitempty"`
}

// DailyQuestDayRecord is persisted under daily_quest / YYYY-MM-DD (ICT).
type DailyQuestDayRecord struct {
	CurrentRound int                    `json:"currentRound"`
	TotalRounds  int                    `json:"totalRounds"`
	AllCompleted bool                   `json:"allCompleted"`
	Tasks        []DailyQuestTaskState  `json:"tasks"`
	Reward       QuestReward            `json:"reward"`
	LuckyReward  *QuestReward           `json:"luckyReward,omitempty"`
	LuckyChance  float64                `json:"luckyChance,omitempty"`
	LastClaim    *DailyQuestClaimRecord `json:"lastClaim,omitempty"`
}

type DailyQuestStateResponse struct {
	Day          string                `json:"day"`
	CurrentRound int                   `json:"currentRound"`
	TotalRounds  int                   `json:"totalRounds"`
	AllCompleted bool                  `json:"allCompleted"`
	CanClaim     bool                  `json:"canClaim"`
	Tasks        []DailyQuestTaskState `json:"tasks"`
	Reward       QuestReward           `json:"reward"`
	LuckyReward  *QuestReward          `json:"luckyReward,omitempty"`
	LuckyChance  float64               `json:"luckyChance,omitempty"`
	ResetAtUnix  int64                 `json:"resetAtUnix"`
}

// DailyQuestSummary is a lightweight summary returned by garden RPCs to update the HUD badge.
type DailyQuestSummary struct {
	Day          string `json:"day"`
	CurrentRound int    `json:"currentRound"`
	AllCompleted bool   `json:"allCompleted"`
	CanClaim     bool   `json:"canClaim"`
}

type DailyQuestEvent struct {
	Action string
	ItemID string
	Delta  int
}

func buildTasksFromRoundDefinition(roundDef DailyQuestRoundDefinition) []DailyQuestTaskState {
	tasks := make([]DailyQuestTaskState, len(roundDef.Tasks))
	for i, def := range roundDef.Tasks {
		tasks[i] = DailyQuestTaskState{
			TaskID:       def.TaskID,
			Action:       def.Action,
			FilterItemID: def.FilterItemID,
			Description:  def.Description,
			Progress:     0,
			Target:       def.Target,
		}
	}
	return tasks
}

func newDailyQuestDayRecord(roundDef DailyQuestRoundDefinition, totalRounds int) DailyQuestDayRecord {
	if totalRounds < roundDef.Round {
		totalRounds = roundDef.Round
	}
	return DailyQuestDayRecord{
		CurrentRound: roundDef.Round,
		TotalRounds:  totalRounds,
		AllCompleted: false,
		Tasks:        buildTasksFromRoundDefinition(roundDef),
		Reward:       roundDef.Reward,
		LuckyReward:  cloneQuestRewardPtr(roundDef.LuckyReward),
		LuckyChance:  roundDef.LuckyChance,
	}
}

func advanceDailyQuestRecordToRound(record *DailyQuestDayRecord, nextRoundDef DailyQuestRoundDefinition, totalRounds int) {
	if record == nil {
		return
	}
	if totalRounds < nextRoundDef.Round {
		totalRounds = nextRoundDef.Round
	}
	record.CurrentRound = nextRoundDef.Round
	record.TotalRounds = totalRounds
	record.AllCompleted = false
	record.Tasks = buildTasksFromRoundDefinition(nextRoundDef)
	record.Reward = nextRoundDef.Reward
	record.LuckyReward = cloneQuestRewardPtr(nextRoundDef.LuckyReward)
	record.LuckyChance = nextRoundDef.LuckyChance
}

// applyDailyQuestEvent advances matching incomplete tasks for the active round.
// Returns true if any task progress changed.
func applyDailyQuestEvent(record *DailyQuestDayRecord, event DailyQuestEvent) bool {
	if record == nil || record.AllCompleted || event.Delta < 1 || !isValidDailyQuestAction(event.Action) {
		return false
	}

	changed := false
	for i := range record.Tasks {
		task := &record.Tasks[i]
		if task.Action != event.Action {
			continue
		}
		if task.FilterItemID != "" && task.FilterItemID != event.ItemID {
			continue
		}
		if task.Progress >= task.Target {
			continue
		}
		next := task.Progress + event.Delta
		if next > task.Target {
			next = task.Target
		}
		task.Progress = next
		changed = true
	}
	return changed
}

func canClaimDailyQuest(record DailyQuestDayRecord) bool {
	if record.AllCompleted || len(record.Tasks) == 0 {
		return false
	}
	for _, task := range record.Tasks {
		if task.Target < 1 || task.Progress < task.Target {
			return false
		}
	}
	return true
}

func buildDailyQuestStateResponse(day string, record DailyQuestDayRecord, now time.Time) DailyQuestStateResponse {
	tasks := make([]DailyQuestTaskState, len(record.Tasks))
	copy(tasks, record.Tasks)

	return DailyQuestStateResponse{
		Day:          day,
		CurrentRound: record.CurrentRound,
		TotalRounds:  record.TotalRounds,
		AllCompleted: record.AllCompleted,
		CanClaim:     canClaimDailyQuest(record),
		Tasks:        tasks,
		Reward:       record.Reward,
		LuckyReward:  cloneQuestRewardPtr(record.LuckyReward),
		LuckyChance:  record.LuckyChance,
		ResetAtUnix:  nextICTMidnightUnix(now),
	}
}

func buildDailyQuestSummary(day string, record DailyQuestDayRecord) DailyQuestSummary {
	return DailyQuestSummary{
		Day:          day,
		CurrentRound: record.CurrentRound,
		AllCompleted: record.AllCompleted,
		CanClaim:     canClaimDailyQuest(record),
	}
}

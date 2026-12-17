package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

type dailyQuestCatalogStorageStub struct {
	runtime.NakamaModule
	objects []*api.StorageObject
	writes  []*runtime.StorageWrite
}

func (s *dailyQuestCatalogStorageStub) StorageRead(_ context.Context, _ []*runtime.StorageRead) ([]*api.StorageObject, error) {
	return s.objects, nil
}

func (s *dailyQuestCatalogStorageStub) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	s.writes = append(s.writes, writes...)
	return nil, nil
}

func TestDailyQuestCatalogValidation(t *testing.T) {
	valid, err := parseDailyQuestCatalog(defaultDailyQuestCatalog)
	if err != nil {
		t.Fatalf("default daily quest catalog failed: %v", err)
	}
	if len(valid.Rounds) < 3 {
		t.Fatalf("expected at least 3 default rounds, got %d", len(valid.Rounds))
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "empty object", raw: `{}`},
		{name: "empty rounds", raw: `{"rounds":[]}`},
		{
			name: "non-consecutive round",
			raw:  `{"rounds":[{"round":2,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10}}]}`,
		},
		{
			name: "empty tasks",
			raw:  `{"rounds":[{"round":1,"tasks":[],"reward":{"type":"coin","quantity":10}}]}`,
		},
		{
			name: "duplicate task id",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t1","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10}}]}`,
		},
		{
			name: "invalid action",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"unknown_action","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10}}]}`,
		},
		{
			name: "zero target",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":0,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10}}]}`,
		},
		{
			name: "empty description",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"   "},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10}}]}`,
		},
		{
			name: "item reward missing itemId",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"item","quantity":1}}]}`,
		},
		{
			name: "coin reward with itemId",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","itemId":"seed_rose","quantity":10}}]}`,
		},
		{
			name: "invalid reward type",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"pet","itemId":"pet_fox","quantity":1}}]}`,
		},
		{
			name: "luckyChance without luckyReward",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10},"luckyChance":0.2}]}`,
		},
		{
			name: "luckyReward with zero chance",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10},"luckyReward":{"type":"gem","quantity":1},"luckyChance":0}]}`,
		},
		{
			name: "luckyReward with chance above 1",
			raw:  `{"rounds":[{"round":1,"tasks":[{"taskId":"t1","action":"plant_seed","target":1,"description":"A"},{"taskId":"t2","action":"water_plant","target":1,"description":"B"},{"taskId":"t3","action":"harvest_plant","target":1,"description":"C"}],"reward":{"type":"coin","quantity":10},"luckyReward":{"type":"gem","quantity":1},"luckyChance":1.5}]}`,
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseDailyQuestCatalog([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Variable task counts per round (1 task in round 1, 4 tasks in round 2) must be accepted.
	variableRaw := `{
		"rounds": [
			{
				"round": 1,
				"tasks": [
					{"taskId": "v1_1", "action": "water_plant", "target": 2, "description": "Tưới 2 chậu"}
				],
				"reward": {"type": "coin", "quantity": 50}
			},
			{
				"round": 2,
				"tasks": [
					{"taskId": "v2_1", "action": "plant_seed", "target": 1, "description": "Trồng 1 hạt"},
					{"taskId": "v2_2", "action": "water_plant", "target": 1, "description": "Tưới 1 chậu"},
					{"taskId": "v2_3", "action": "fertilize_plant", "target": 1, "description": "Bón phân 1 lần"},
					{"taskId": "v2_4", "action": "harvest_plant", "target": 1, "description": "Thu hoạch 1 chậu"}
				],
				"reward": {"type": "gem", "quantity": 2}
			}
		]
	}`
	variableCatalog, err := parseDailyQuestCatalog([]byte(variableRaw))
	if err != nil {
		t.Fatalf("expected variable task count catalog to succeed: %v", err)
	}
	if len(variableCatalog.Rounds) != 2 || len(variableCatalog.Rounds[0].Tasks) != 1 || len(variableCatalog.Rounds[1].Tasks) != 4 {
		t.Fatalf("unexpected variable catalog shape: %+v", variableCatalog)
	}
}

func TestBootstrapDailyQuestCatalog(t *testing.T) {
	original := listDailyQuestRounds()
	t.Cleanup(func() {
		masterDataMu.Lock()
		dailyQuestCatalog = DailyQuestCatalog{Rounds: original}
		masterDataMu.Unlock()
	})

	// Empty storage seeds bundled JSON.
	emptyStub := &dailyQuestCatalogStorageStub{}
	if err := bootstrapDailyQuestCatalog(context.Background(), emptyStub); err != nil {
		t.Fatalf("seed bootstrap failed: %v", err)
	}
	if len(emptyStub.writes) != 1 || emptyStub.writes[0].Collection != dailyQuestCatalogCollection || emptyStub.writes[0].Key != dailyQuestCatalogKey || emptyStub.writes[0].Version != "*" {
		t.Fatalf("unexpected bootstrap writes: %+v", emptyStub.writes)
	}

	// Existing storage overrides in-memory catalog.
	custom := DailyQuestCatalog{
		Rounds: []DailyQuestRoundDefinition{{
			Round: 1,
			Tasks: []DailyQuestTaskDefinition{
				{TaskID: "s1", Action: QuestActionPlantSeed, Target: 2, Description: "Trồng 2"},
				{TaskID: "s2", Action: QuestActionWaterPlant, Target: 2, Description: "Tưới 2"},
				{TaskID: "s3", Action: QuestActionHarvestPlant, Target: 2, Description: "Thu 2"},
			},
			Reward: QuestReward{Type: QuestRewardTypeGem, Quantity: 3},
		}},
	}
	raw, err := json.Marshal(custom)
	if err != nil {
		t.Fatal(err)
	}
	storedStub := &dailyQuestCatalogStorageStub{
		objects: []*api.StorageObject{{Collection: dailyQuestCatalogCollection, Key: dailyQuestCatalogKey, Value: string(raw)}},
	}
	if err := bootstrapDailyQuestCatalog(context.Background(), storedStub); err != nil {
		t.Fatalf("stored bootstrap failed: %v", err)
	}
	if len(storedStub.writes) != 0 {
		t.Fatalf("expected no writes when storage already populated")
	}
	round, total, ok := getDailyQuestRound(1)
	if !ok || total != 1 || round.Tasks[0].TaskID != "s1" || round.Reward.Type != QuestRewardTypeGem {
		t.Fatalf("unexpected loaded round: ok=%v total=%d round=%+v", ok, total, round)
	}
}

func TestICTDayKeyAndNextMidnight(t *testing.T) {
	// 2026-12-16 16:59:59 UTC == 2026-12-16 23:59:59 ICT
	beforeMidnightUTC := time.Date(2026, 12, 16, 16, 59, 59, 0, time.UTC)
	if got := ictDayKey(beforeMidnightUTC); got != "2026-12-16" {
		t.Fatalf("expected 2026-12-16, got %s", got)
	}
	if got := dailyGiftDay(beforeMidnightUTC); got != "2026-12-16" {
		t.Fatalf("expected dailyGiftDay to match ictDayKey, got %s", got)
	}

	// 1 second later is 2026-12-17 00:00:00 ICT
	afterMidnightUTC := beforeMidnightUTC.Add(time.Second)
	if got := ictDayKey(afterMidnightUTC); got != "2026-12-17" {
		t.Fatalf("expected 2026-12-17, got %s", got)
	}
	if got := nextICTMidnightUnix(beforeMidnightUTC); got != afterMidnightUTC.Unix() {
		t.Fatalf("expected next midnight %d, got %d", afterMidnightUTC.Unix(), got)
	}
}

func TestDailyQuestDomainLogic(t *testing.T) {
	round1 := DailyQuestRoundDefinition{
		Round: 1,
		Tasks: []DailyQuestTaskDefinition{
			{TaskID: "t1", Action: QuestActionPlantSeed, FilterItemID: "seed_rose", Target: 3, Description: "Trồng 3 hoa hồng"},
			{TaskID: "t2", Action: QuestActionWaterPlant, Target: 2, Description: "Tưới 2 chậu"},
			{TaskID: "t3", Action: QuestActionCollectFlowerCoin, Target: 4, Description: "Nhặt 4 coin"},
		},
		Reward:      QuestReward{Type: QuestRewardTypeCoin, Quantity: 100},
		LuckyReward: &QuestReward{Type: QuestRewardTypeGem, Quantity: 2},
		LuckyChance: 0.5,
	}
	round2 := DailyQuestRoundDefinition{
		Round: 2,
		Tasks: []DailyQuestTaskDefinition{
			{TaskID: "r2_1", Action: QuestActionFertilizePlant, Target: 1, Description: "Bón 1 lần"},
			{TaskID: "r2_2", Action: QuestActionHarvestPlant, Target: 1, Description: "Thu 1 lần"},
			{TaskID: "r2_3", Action: QuestActionTreatDisease, Target: 1, Description: "Chữa 1 lần"},
		},
		Reward: QuestReward{Type: QuestRewardTypeExp, Quantity: 50},
	}

	rec := newDailyQuestDayRecord(round1, 2)
	if canClaimDailyQuest(rec) {
		t.Fatal("fresh record should not be claimable")
	}

	// Filter mismatch should not advance task.
	if applyDailyQuestEvent(&rec, DailyQuestEvent{Action: QuestActionPlantSeed, ItemID: "seed_sunflower", Delta: 2}) {
		t.Fatal("mismatched filterItemId should not advance task")
	}
	// Batch plant caps at target (3).
	if !applyDailyQuestEvent(&rec, DailyQuestEvent{Action: QuestActionPlantSeed, ItemID: "seed_rose", Delta: 5}) {
		t.Fatal("expected matching seed to advance task")
	}
	if rec.Tasks[0].Progress != 3 {
		t.Fatalf("expected progress capped at 3, got %d", rec.Tasks[0].Progress)
	}
	// Calling again after reaching target returns false (zero-write fast path).
	if applyDailyQuestEvent(&rec, DailyQuestEvent{Action: QuestActionPlantSeed, ItemID: "seed_rose", Delta: 1}) {
		t.Fatal("completed task should not report change")
	}

	applyDailyQuestEvent(&rec, DailyQuestEvent{Action: QuestActionWaterPlant, ItemID: "seed_rose", Delta: 2})
	applyDailyQuestEvent(&rec, DailyQuestEvent{Action: QuestActionCollectFlowerCoin, ItemID: "seed_rose", Delta: 4})
	if !canClaimDailyQuest(rec) {
		t.Fatal("record with all 3 tasks completed should be claimable")
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	stateResp := buildDailyQuestStateResponse("2026-12-16", rec, now)
	if !stateResp.CanClaim || stateResp.CurrentRound != 1 || stateResp.TotalRounds != 2 || stateResp.ResetAtUnix != nextICTMidnightUnix(now) {
		t.Fatalf("unexpected state response: %+v", stateResp)
	}
	summary := buildDailyQuestSummary("2026-12-16", rec)
	if !summary.CanClaim || summary.CurrentRound != 1 || summary.AllCompleted {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Advancing to round 2 resets progress to 0 and preserves LastClaim.
	rec.LastClaim = &DailyQuestClaimRecord{Round: 1, Reward: round1.Reward, LuckyTriggered: true, LuckyReward: round1.LuckyReward}
	advanceDailyQuestRecordToRound(&rec, round2, 2)
	if rec.CurrentRound != 2 || canClaimDailyQuest(rec) || rec.Tasks[0].Progress != 0 || rec.LastClaim == nil || rec.LastClaim.Round != 1 {
		t.Fatalf("unexpected record after advance: %+v", rec)
	}

	// Completed day ignores events.
	rec.AllCompleted = true
	if applyDailyQuestEvent(&rec, DailyQuestEvent{Action: QuestActionFertilizePlant, Delta: 1}) {
		t.Fatal("all-completed record should ignore events")
	}
}

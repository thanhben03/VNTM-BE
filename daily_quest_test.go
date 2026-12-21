package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

type dqStoreKey struct {
	collection string
	key        string
	userID     string
}

type dqMemoryStore struct {
	runtime.NakamaModule
	objects               map[dqStoreKey]*api.StorageObject
	wallet                map[string]int64
	verSeq                int
	storageWriteCount     int
	multiUpdateCount      int
	failNextMultiUpdates  int
	failQuestWritesAlways bool
}

func newDQMemoryStore() *dqMemoryStore {
	return &dqMemoryStore{
		objects: map[dqStoreKey]*api.StorageObject{},
		wallet:  map[string]int64{shopCurrencyCoin: 1000, shopCurrencyGem: 50},
	}
}

func (s *dqMemoryStore) nextVersion() string {
	s.verSeq++
	return "v" + strconv.Itoa(s.verSeq)
}

func (s *dqMemoryStore) LeaderboardRecordWrite(_ context.Context, id, ownerID, _ string, score, subscore int64, _ map[string]interface{}, _ *int) (*api.LeaderboardRecord, error) {
	return &api.LeaderboardRecord{LeaderboardId: id, OwnerId: ownerID, Score: score, Subscore: subscore}, nil
}

func (s *dqMemoryStore) putObject(collection, key, userID string, value interface{}) {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	s.objects[dqStoreKey{collection: collection, key: key, userID: userID}] = &api.StorageObject{
		Collection: collection,
		Key:        key,
		UserId:     userID,
		Value:      string(raw),
		Version:    s.nextVersion(),
	}
}

func (s *dqMemoryStore) getObject(collection, key, userID string) (*api.StorageObject, bool) {
	obj, ok := s.objects[dqStoreKey{collection: collection, key: key, userID: userID}]
	return obj, ok
}

func (s *dqMemoryStore) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	out := make([]*api.StorageObject, 0, len(reads))
	for _, r := range reads {
		if obj, ok := s.objects[dqStoreKey{collection: r.Collection, key: r.Key, userID: r.UserID}]; ok {
			copyObj := *obj
			out = append(out, &copyObj)
		}
	}
	return out, nil
}

func (s *dqMemoryStore) applyWrites(writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	// Validate versions first (atomic all-or-nothing check).
	for _, w := range writes {
		if s.failQuestWritesAlways && w.Collection == dailyQuestCollection {
			return nil, errors.New("daily quest storage unavailable")
		}
		k := dqStoreKey{collection: w.Collection, key: w.Key, userID: w.UserID}
		existing, exists := s.objects[k]
		if w.Version == "*" && exists {
			return nil, errors.New("version conflict: object already exists")
		}
		if w.Version != "" && w.Version != "*" {
			if !exists || existing.Version != w.Version {
				return nil, errors.New("version conflict")
			}
		}
	}

	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		k := dqStoreKey{collection: w.Collection, key: w.Key, userID: w.UserID}
		ver := s.nextVersion()
		s.objects[k] = &api.StorageObject{
			Collection: w.Collection,
			Key:        w.Key,
			UserId:     w.UserID,
			Value:      w.Value,
			Version:    ver,
		}
		acks = append(acks, &api.StorageObjectAck{
			Collection: w.Collection,
			Key:        w.Key,
			UserId:     w.UserID,
			Version:    ver,
		})
	}
	return acks, nil
}

func (s *dqMemoryStore) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	s.storageWriteCount++
	return s.applyWrites(writes)
}

func (s *dqMemoryStore) MultiUpdate(
	_ context.Context,
	_ []*runtime.AccountUpdate,
	writes []*runtime.StorageWrite,
	_ []*runtime.StorageDelete,
	wallets []*runtime.WalletUpdate,
	_ bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	s.multiUpdateCount++
	if s.failNextMultiUpdates > 0 {
		s.failNextMultiUpdates--
		return nil, nil, errors.New("transient version conflict")
	}

	acks, err := s.applyWrites(writes)
	if err != nil {
		return nil, nil, err
	}

	results := make([]*runtime.WalletUpdateResult, 0, len(wallets))
	for _, wu := range wallets {
		prev := map[string]int64{}
		for k, v := range s.wallet {
			prev[k] = v
		}
		for k, delta := range wu.Changeset {
			s.wallet[k] += delta
		}
		updated := map[string]int64{}
		for k, v := range s.wallet {
			updated[k] = v
		}
		results = append(results, &runtime.WalletUpdateResult{
			UserID:   wu.UserID,
			Updated:  updated,
			Previous: prev,
		})
	}
	return acks, results, nil
}

func (s *dqMemoryStore) AccountGetId(_ context.Context, userID string) (*api.Account, error) {
	raw, err := json.Marshal(s.wallet)
	if err != nil {
		return nil, err
	}
	return &api.Account{
		User:   &api.User{Id: userID},
		Wallet: string(raw),
	}, nil
}

func withDailyQuestTestEnv(t *testing.T, fixedNow time.Time, luckyHit bool) func(time.Time) {
	t.Helper()
	oldNow := dailyQuestNowFn
	oldRoll := dailyQuestRollLuckyFn
	oldCatalog := listDailyQuestRounds()
	currentNow := fixedNow
	dailyQuestNowFn = func() time.Time { return currentNow }
	dailyQuestRollLuckyFn = func(chance float64) (bool, error) {
		if chance <= 0 {
			return false, nil
		}
		return luckyHit, nil
	}
	t.Cleanup(func() {
		dailyQuestNowFn = oldNow
		dailyQuestRollLuckyFn = oldRoll
		masterDataMu.Lock()
		dailyQuestCatalog = DailyQuestCatalog{Rounds: oldCatalog}
		masterDataMu.Unlock()
	})
	return func(next time.Time) { currentNow = next }
}

func inventoryQty(inv PlayerInventory, itemID string) int {
	for _, st := range inv.Items {
		if st.ItemID == itemID {
			return st.Quantity
		}
	}
	return 0
}

func TestDailyQuestGetStateInitializesAndReadsWithoutExtraWrites(t *testing.T) {
	fixedNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) // 17:00 ICT
	withDailyQuestTestEnv(t, fixedNow, false)

	if _, err := DailyQuestGetStateRPC(context.Background(), fertilizerLogger{}, nil, newDQMemoryStore(), ""); err == nil {
		t.Fatal("expected unauthorized error")
	}

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "player-1")
	store := newDQMemoryStore()

	raw1, err := DailyQuestGetStateRPC(ctx, fertilizerLogger{}, nil, store, "")
	if err != nil {
		t.Fatalf("first get state failed: %v", err)
	}
	if store.storageWriteCount != 1 {
		t.Fatalf("expected 1 init write, got %d", store.storageWriteCount)
	}

	var state1 DailyQuestStateResponse
	if err := json.Unmarshal([]byte(raw1), &state1); err != nil {
		t.Fatal(err)
	}
	if state1.Day != "2026-12-16" || state1.CurrentRound != 1 || state1.TotalRounds != 3 || state1.CanClaim || state1.AllCompleted || len(state1.Tasks) != 3 {
		t.Fatalf("unexpected initial state: %+v", state1)
	}

	// Second call must read without writing.
	raw2, err := DailyQuestGetStateRPC(ctx, fertilizerLogger{}, nil, store, "")
	if err != nil {
		t.Fatalf("second get state failed: %v", err)
	}
	if store.storageWriteCount != 1 {
		t.Fatalf("expected no extra write on second read, got %d", store.storageWriteCount)
	}
	if raw1 != raw2 {
		t.Fatalf("expected identical state on repeat read:\n1=%s\n2=%s", raw1, raw2)
	}
}

func TestDailyQuestGardenHooksAndFullRoundProgression(t *testing.T) {
	fixedNow := time.Date(2026, 12, 16, 5, 0, 0, 0, time.UTC) // 12:00 ICT
	withDailyQuestTestEnv(t, fixedNow, true)
	withRoseCoinValue(t, 2)

	const userID = "player-e2e"
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	store := newDQMemoryStore()

	// Seed player state with pots on 0_0..0_4 and required seeds/items.
	garden := PlayerGarden{
		Placements: []SlotPlacement{
			{SlotID: "0_0", PotItemID: "chaudong"},
			{SlotID: "0_1", PotItemID: "chaudong"},
			{SlotID: "0_2", PotItemID: "chaudong"},
			{SlotID: "0_3", PotItemID: "chaudong"},
			{SlotID: "0_4", PotItemID: "chaudong"},
		},
	}
	inv := PlayerInventory{
		Items: []InventoryItemStack{
			{ItemID: "seed_rose", Quantity: 20},
			{ItemID: "seed_sunflower", Quantity: 10},
			{ItemID: "fertilizer_15", Quantity: 5},
			{ItemID: "item_pesticide", Quantity: 5},
		},
	}
	resources := PlayerResources{Level: 1, Exp: 0, UnlockedCloudLayers: 1, WalletMigrated: true}
	store.putObject(playerStateCollection, playerGardenKey, userID, garden)
	store.putObject(playerStateCollection, playerInventoryKey, userID, inv)
	store.putObject(playerStateCollection, playerStateKey, userID, resources)

	// --- ROUND 1: plant 3, water 3, collect 5 coins ---
	// 1) Plant 1 seed via PlantSeedInPotRPC + 2 seeds via PlantSeedsInPotsRPC -> 3/3.
	raw, err := PlantSeedInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_0","seedItemId":"seed_rose"}`)
	if err != nil {
		t.Fatalf("plant single failed: %v", err)
	}
	var plantResp plantSeedResponse
	if err := json.Unmarshal([]byte(raw), &plantResp); err != nil {
		t.Fatal(err)
	}
	if plantResp.DailyQuest == nil || plantResp.DailyQuest.CurrentRound != 1 || plantResp.DailyQuest.CanClaim {
		t.Fatalf("unexpected dailyQuest after single plant: %+v", plantResp.DailyQuest)
	}

	if _, err := PlantSeedsInPotsRPC(ctx, fertilizerLogger{}, nil, store, `{"slotIds":["0_1","0_2"],"seedItemId":"seed_rose"}`); err != nil {
		t.Fatalf("plant batch failed: %v", err)
	}

	// 2) Water 3 pots via WaterPlantInPotRPC -> 3/3.
	for _, slotID := range []string{"0_0", "0_1", "0_2"} {
		if _, err := WaterPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, fmt.Sprintf(`{"slotId":"%s"}`, slotID)); err != nil {
			t.Fatalf("water %s failed: %v", slotID, err)
		}
	}

	// Fast-forward GrowthStartedAt on 0_0 so it has pending coins ready to collect.
	gObj, _ := store.getObject(playerStateCollection, playerGardenKey, userID)
	var gState PlayerGarden
	_ = json.Unmarshal([]byte(gObj.Value), &gState)
	now := nowUnixSeconds()
	gState.Placements[0].Plant.GrowthStartedAt = now - 1000
	gState.Placements[0].Plant.DiseaseProtectionUntil = now + 10000
	gState.Placements[0].Plant.LastCalculatedAt = now
	plantedAt := gState.Placements[0].Plant.PlantedAt
	store.putObject(playerStateCollection, playerGardenKey, userID, gState)

	// 3) Collect 5 coins (and test that a retry with stale expectedCollected does NOT count).
	var lastCoinResp collectFlowerCoinResponse
	for i := 0; i < 5; i++ {
		payload := fmt.Sprintf(`{"slotId":"0_0","plantedAt":%d,"expectedCollected":%d}`, plantedAt, i)
		rawCoin, err := CollectFlowerCoinRPC(ctx, fertilizerLogger{}, nil, store, payload)
		if err != nil {
			t.Fatalf("collect coin %d failed: %v", i, err)
		}
		if err := json.Unmarshal([]byte(rawCoin), &lastCoinResp); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			// Immediately send a retry for expectedCollected=0 (server already at 1) -> must not advance quest.
			retryRaw, retryErr := CollectFlowerCoinRPC(ctx, fertilizerLogger{}, nil, store, payload)
			if retryErr != nil {
				t.Fatalf("retry collect failed: %v", retryErr)
			}
			var retryResp collectFlowerCoinResponse
			_ = json.Unmarshal([]byte(retryRaw), &retryResp)
			if retryResp.Granted != 0 || retryResp.DailyQuest != nil {
				t.Fatalf("retry collect should not grant or update quest: %+v", retryResp)
			}
		}
	}
	if lastCoinResp.DailyQuest == nil || !lastCoinResp.DailyQuest.CanClaim {
		t.Fatalf("expected round 1 to become claimable after 5th coin, got %+v", lastCoinResp.DailyQuest)
	}

	// Claim Round 1 (luckyHit=true -> seed_rose x3 + fertilizer_15 x2).
	claim1Raw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`)
	if err != nil {
		t.Fatalf("claim round 1 failed: %v", err)
	}
	var claim1 dailyQuestClaimResponse
	if err := json.Unmarshal([]byte(claim1Raw), &claim1); err != nil {
		t.Fatal(err)
	}
	if claim1.AlreadyClaimed || !claim1.ClaimResult.LuckyTriggered || claim1.ClaimResult.LuckyReward == nil || claim1.ClaimResult.LuckyReward.ItemID != "fertilizer_15" {
		t.Fatalf("unexpected claim 1 result: %+v", claim1.ClaimResult)
	}
	if claim1.State.CurrentRound != 2 || claim1.State.CanClaim || claim1.State.Tasks[0].Progress != 0 {
		t.Fatalf("expected advance to round 2 with 0 progress: %+v", claim1.State)
	}
	// Started with 20 seed_rose - 3 planted + 3 reward = 20; 5 fertilizer_15 + 2 lucky = 7.
	if inventoryQty(claim1.Inventory, "seed_rose") != 20 || inventoryQty(claim1.Inventory, "fertilizer_15") != 7 {
		t.Fatalf("unexpected inventory after round 1 claim: %+v", claim1.Inventory)
	}

	// --- ROUND 2: fertilize 2, harvest 3, treat_disease 1 (set luckyHit=false) ---
	dailyQuestRollLuckyFn = func(float64) (bool, error) { return false, nil }

	// Prepare 0_1 & 0_2 as recently watered (growing, not mature) for fertilize, 0_1 has disease.
	gObj, _ = store.getObject(playerStateCollection, playerGardenKey, userID)
	_ = json.Unmarshal([]byte(gObj.Value), &gState)
	now = nowUnixSeconds()
	for _, idx := range []int{1, 2} {
		gState.Placements[idx].Plant.GrowthStartedAt = now - 10
		gState.Placements[idx].Plant.LastCalculatedAt = now
		gState.Placements[idx].Plant.DiseaseProtectionUntil = now + 10000
	}
	gState.Placements[1].Plant.Disease = &PlantDisease{Type: "buom", Severity: 1, StartedAt: now}
	store.putObject(playerStateCollection, playerGardenKey, userID, gState)

	// Treat disease 1 -> 1/1
	treatRaw, err := TreatPlantDiseaseRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_1","itemId":"item_pesticide"}`)
	if err != nil {
		t.Fatalf("treat disease failed: %v", err)
	}
	var treatResp treatPlantDiseaseResponse
	_ = json.Unmarshal([]byte(treatRaw), &treatResp)
	if treatResp.DailyQuest == nil || treatResp.DailyQuest.CurrentRound != 2 {
		t.Fatalf("unexpected treat dailyQuest summary: %+v", treatResp.DailyQuest)
	}

	// Fertilize 2 -> 2/2
	for _, slotID := range []string{"0_1", "0_2"} {
		if _, err := FertilizePlantInPotRPC(ctx, fertilizerLogger{}, nil, store, fmt.Sprintf(`{"slotId":"%s","itemId":"fertilizer_15"}`, slotID)); err != nil {
			t.Fatalf("fertilize %s failed: %v", slotID, err)
		}
	}

	// Mature 0_0, 0_1, 0_2 and harvest all 3 -> 3/3.
	gObj, _ = store.getObject(playerStateCollection, playerGardenKey, userID)
	_ = json.Unmarshal([]byte(gObj.Value), &gState)
	for _, idx := range []int{0, 1, 2} {
		gState.Placements[idx].Plant.GrowthStartedAt = now - 1000
		gState.Placements[idx].Plant.LastCalculatedAt = now
		gState.Placements[idx].Plant.DiseaseProtectionUntil = now + 10000
	}
	store.putObject(playerStateCollection, playerGardenKey, userID, gState)

	var lastHarvestResp harvestPlantResponse
	for _, slotID := range []string{"0_0", "0_1", "0_2"} {
		hRaw, err := HarvestPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, fmt.Sprintf(`{"slotId":"%s"}`, slotID))
		if err != nil {
			t.Fatalf("harvest %s failed: %v", slotID, err)
		}
		_ = json.Unmarshal([]byte(hRaw), &lastHarvestResp)
	}
	if lastHarvestResp.DailyQuest == nil || !lastHarvestResp.DailyQuest.CanClaim {
		t.Fatalf("expected round 2 claimable after 3rd harvest, got %+v", lastHarvestResp.DailyQuest)
	}

	coinBeforeR2 := store.wallet[shopCurrencyCoin]
	gemBeforeR2 := store.wallet[shopCurrencyGem]

	// Claim Round 2 (luckyHit=false -> coin +300, gem unchanged).
	claim2Raw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":2}`)
	if err != nil {
		t.Fatalf("claim round 2 failed: %v", err)
	}
	var claim2 dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(claim2Raw), &claim2)
	if claim2.ClaimResult.LuckyTriggered || claim2.ClaimResult.LuckyReward != nil {
		t.Fatalf("expected lucky miss on round 2: %+v", claim2.ClaimResult)
	}
	if claim2.Resources.Coin != int(coinBeforeR2)+300 || claim2.Resources.Gem != int(gemBeforeR2) {
		t.Fatalf("unexpected wallet after round 2 claim: coin=%d gem=%d", claim2.Resources.Coin, claim2.Resources.Gem)
	}
	if claim2.State.CurrentRound != 3 {
		t.Fatalf("expected advance to round 3, got %+v", claim2.State)
	}

	// --- ROUND 3: plant 3 seed_rose (filterItemId!), harvest 5, collect 15 coins ---
	// Verify seed_sunflower does NOT advance r3_plant_rose_3.
	if _, err := PlantSeedInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_3","seedItemId":"seed_sunflower"}`); err != nil {
		t.Fatalf("plant sunflower failed: %v", err)
	}
	stRaw, _ := DailyQuestGetStateRPC(ctx, fertilizerLogger{}, nil, store, "")
	var stR3 DailyQuestStateResponse
	_ = json.Unmarshal([]byte(stRaw), &stR3)
	if stR3.Tasks[0].Progress != 0 {
		t.Fatalf("seed_sunflower must not advance seed_rose filtered task, got %d", stR3.Tasks[0].Progress)
	}

	// Complete Round 3 tasks via direct progress events and claim with luckyHit=true (exp 100 -> level up + pot_01 x1).
	dailyQuestRollLuckyFn = func(float64) (bool, error) { return true, nil }
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionPlantSeed, ItemID: "seed_rose", Delta: 3}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionHarvestPlant, ItemID: "seed_rose", Delta: 5}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionCollectFlowerCoin, ItemID: "seed_rose", Delta: 15}, fixedNow)

	claim3Raw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":3}`)
	if err != nil {
		t.Fatalf("claim round 3 failed: %v", err)
	}
	var claim3 dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(claim3Raw), &claim3)
	if !claim3.State.AllCompleted || claim3.State.CanClaim {
		t.Fatalf("expected allCompleted=true after final round: %+v", claim3.State)
	}
	if claim3.LevelUp == nil || !claim3.LevelUp.LeveledUp || claim3.Resources.Level < 2 {
		t.Fatalf("expected EXP reward to trigger level up: levelUp=%+v resources=%+v", claim3.LevelUp, claim3.Resources)
	}
	// Lucky reward pot_01 x1 + level 2 reward pot_01 x2 = 3 pot_01.
	if inventoryQty(claim3.Inventory, "pot_01") < 3 {
		t.Fatalf("expected lucky pot_01 + level-up pot_01 rewards in inventory: %+v", claim3.Inventory)
	}

	// Claiming non-existent round 4 after allCompleted must fail.
	if _, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":4}`); err == nil {
		t.Fatal("expected error claiming round 4 after allCompleted")
	}
}

func TestDailyQuestClaimValidationAndIdempotentRetry(t *testing.T) {
	fixedNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	withDailyQuestTestEnv(t, fixedNow, true)

	const userID = "player-retry"
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	store := newDQMemoryStore()
	store.putObject(playerStateCollection, playerInventoryKey, userID, PlayerInventory{Items: []InventoryItemStack{}})
	store.putObject(playerStateCollection, playerStateKey, userID, PlayerResources{Level: 1, Exp: 0, UnlockedCloudLayers: 1, WalletMigrated: true})

	// Unauthorized & invalid JSON / args.
	if _, err := DailyQuestClaimRPC(context.Background(), fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`); err == nil {
		t.Fatal("expected unauthorized error")
	}
	if _, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{bad`); err == nil {
		t.Fatal("expected invalid JSON error")
	}
	if _, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":0}`); err == nil {
		t.Fatal("expected invalid round error")
	}
	// Not completed yet.
	if _, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`); err == nil {
		t.Fatal("expected not completed error before progress")
	}

	// Complete Round 1 and claim.
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionPlantSeed, Delta: 3}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionWaterPlant, Delta: 3}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionCollectFlowerCoin, Delta: 5}, fixedNow)

	firstRaw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`)
	if err != nil {
		t.Fatalf("first claim failed: %v", err)
	}
	var first dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(firstRaw), &first)
	multiCallsAfterFirst := store.multiUpdateCount

	// Retry claiming Round 1 (simulating network drop after commit): must NOT grant again!
	retryRaw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`)
	if err != nil {
		t.Fatalf("idempotent retry claim failed: %v", err)
	}
	var retry dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(retryRaw), &retry)
	if !retry.AlreadyClaimed {
		t.Fatal("expected alreadyClaimed=true on retry")
	}
	if store.multiUpdateCount != multiCallsAfterFirst {
		t.Fatal("idempotent retry must not write storage or wallet")
	}
	if inventoryQty(retry.Inventory, "seed_rose") != inventoryQty(first.Inventory, "seed_rose") ||
		inventoryQty(retry.Inventory, "fertilizer_15") != inventoryQty(first.Inventory, "fertilizer_15") {
		t.Fatalf("retry duplicated inventory rewards: first=%+v retry=%+v", first.Inventory, retry.Inventory)
	}
	if retry.ClaimResult.Round != 1 || !retry.ClaimResult.LuckyTriggered || retry.State.CurrentRound != 2 {
		t.Fatalf("retry returned wrong claimResult/state: %+v", retry)
	}
}

func TestDailyQuestClaimCombinedExpRewardAndLuckyExp(t *testing.T) {
	fixedNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	withDailyQuestTestEnv(t, fixedNow, true)

	masterDataMu.Lock()
	dailyQuestCatalog = DailyQuestCatalog{
		Rounds: []DailyQuestRoundDefinition{{
			Round: 1,
			Tasks: []DailyQuestTaskDefinition{
				{TaskID: "e1", Action: QuestActionPlantSeed, Target: 1, Description: "A"},
				{TaskID: "e2", Action: QuestActionWaterPlant, Target: 1, Description: "B"},
			},
			Reward:      QuestReward{Type: QuestRewardTypeExp, Quantity: 60},
			LuckyReward: &QuestReward{Type: QuestRewardTypeExp, Quantity: 60},
			LuckyChance: 1.0,
		}},
	}
	masterDataMu.Unlock()

	const userID = "player-exp"
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	store := newDQMemoryStore()
	store.putObject(playerStateCollection, playerInventoryKey, userID, PlayerInventory{Items: []InventoryItemStack{}})
	store.putObject(playerStateCollection, playerStateKey, userID, PlayerResources{Level: 1, Exp: 0, UnlockedCloudLayers: 1, WalletMigrated: true})

	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionPlantSeed, Delta: 1}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionWaterPlant, Delta: 1}, fixedNow)

	raw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`)
	if err != nil {
		t.Fatalf("claim combined exp failed: %v", err)
	}
	var resp dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(raw), &resp)
	// Level 1 needs 100 EXP -> 60 + 60 = 120 -> Level 2 with 20 EXP remaining.
	if resp.LevelUp == nil || !resp.LevelUp.LeveledUp || resp.LevelUp.ExpAdded != 120 || resp.Resources.Level != 2 || resp.Resources.Exp != 20 {
		t.Fatalf("expected combined 120 exp -> level 2 (20 exp), got levelUp=%+v resources=%+v", resp.LevelUp, resp.Resources)
	}
}

func TestDailyQuestDayRolloverICT(t *testing.T) {
	// 2026-12-16 23:59:59 ICT == 2026-12-16 16:59:59 UTC
	beforeMidnight := time.Date(2026, 12, 16, 16, 59, 59, 0, time.UTC)
	setNow := withDailyQuestTestEnv(t, beforeMidnight, false)

	const userID = "player-midnight"
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	store := newDQMemoryStore()
	store.putObject(playerStateCollection, playerInventoryKey, userID, PlayerInventory{Items: []InventoryItemStack{}})
	store.putObject(playerStateCollection, playerStateKey, userID, PlayerResources{Level: 1, Exp: 0, UnlockedCloudLayers: 1, WalletMigrated: true})

	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionPlantSeed, Delta: 3}, beforeMidnight)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionWaterPlant, Delta: 3}, beforeMidnight)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionCollectFlowerCoin, Delta: 5}, beforeMidnight)

	// Cross midnight ICT by 1 second -> 2026-12-17 00:00:00 ICT.
	setNow(beforeMidnight.Add(time.Second))

	// Claiming yesterday's day must fail with day changed.
	if _, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`); err == nil {
		t.Fatal("expected daily quest day changed error")
	}

	// GetState on new day returns fresh Round 1 with 0 progress.
	raw, err := DailyQuestGetStateRPC(ctx, fertilizerLogger{}, nil, store, "")
	if err != nil {
		t.Fatalf("get state on new day failed: %v", err)
	}
	var state DailyQuestStateResponse
	_ = json.Unmarshal([]byte(raw), &state)
	if state.Day != "2026-12-17" || state.CurrentRound != 1 || state.CanClaim || state.Tasks[0].Progress != 0 {
		t.Fatalf("expected fresh round 1 for new day: %+v", state)
	}
}

func TestDailyQuestConflictRetryAndPostCommitSafety(t *testing.T) {
	fixedNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	withDailyQuestTestEnv(t, fixedNow, false)

	const userID = "player-resilience"
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	store := newDQMemoryStore()
	store.putObject(playerStateCollection, playerInventoryKey, userID, PlayerInventory{Items: []InventoryItemStack{}})
	store.putObject(playerStateCollection, playerStateKey, userID, PlayerResources{Level: 1, Exp: 0, UnlockedCloudLayers: 1, WalletMigrated: true})
	store.putObject(playerStateCollection, playerGardenKey, userID, PlayerGarden{
		Placements: []SlotPlacement{{
			SlotID:    "0_0",
			PotItemID: "chaudong",
			Plant:     &PotPlant{SeedItemID: "seed_rose", PlantedAt: nowUnixSeconds(), Health: 100},
		}},
	})

	// 1) If daily_quest storage fails, WaterPlantInPotRPC must still succeed.
	store.failQuestWritesAlways = true
	rawWater, err := WaterPlantInPotRPC(ctx, fertilizerLogger{}, nil, store, `{"slotId":"0_0"}`)
	if err != nil {
		t.Fatalf("water plant must not fail when daily quest write fails: %v", err)
	}
	var waterResp waterPlantResponse
	_ = json.Unmarshal([]byte(rawWater), &waterResp)
	if waterResp.Garden.Placements[0].Plant.GrowthStartedAt == 0 || waterResp.DailyQuest != nil {
		t.Fatalf("expected committed water and nil quest summary on quest write failure: %+v", waterResp)
	}

	// 2) Claim retries cleanly after 1 transient MultiUpdate conflict.
	store.failQuestWritesAlways = false
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionPlantSeed, Delta: 3}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionWaterPlant, Delta: 3}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionCollectFlowerCoin, Delta: 5}, fixedNow)

	store.failNextMultiUpdates = 1
	rawClaim, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`)
	if err != nil {
		t.Fatalf("claim should succeed after transient conflict retry: %v", err)
	}
	var claimResp dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(rawClaim), &claimResp)
	if claimResp.State.CurrentRound != 2 || inventoryQty(claimResp.Inventory, "seed_rose") != 3 {
		t.Fatalf("unexpected claim result after conflict retry: %+v", claimResp)
	}
}

func TestDailyQuestMidDayReloadPreservesActiveRoundSnapshot(t *testing.T) {
	fixedNow := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	withDailyQuestTestEnv(t, fixedNow, false)

	const userID = "player-reload"
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	store := newDQMemoryStore()
	store.putObject(playerStateCollection, playerInventoryKey, userID, PlayerInventory{Items: []InventoryItemStack{}})
	store.putObject(playerStateCollection, playerStateKey, userID, PlayerResources{Level: 1, Exp: 0, UnlockedCloudLayers: 1, WalletMigrated: true})

	// Initialize Round 1 and complete 1 task.
	if _, err := DailyQuestGetStateRPC(ctx, fertilizerLogger{}, nil, store, ""); err != nil {
		t.Fatal(err)
	}
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionPlantSeed, Delta: 3}, fixedNow)

	// Simulate admin reloading catalog mid-day with new Round 1 and Round 2 definitions.
	masterDataMu.Lock()
	dailyQuestCatalog = DailyQuestCatalog{
		Rounds: []DailyQuestRoundDefinition{
			{
				Round: 1,
				Tasks: []DailyQuestTaskDefinition{
					{TaskID: "new_r1_1", Action: QuestActionHarvestPlant, Target: 99, Description: "Changed R1"},
					{TaskID: "new_r1_2", Action: QuestActionHarvestPlant, Target: 99, Description: "Changed R1"},
					{TaskID: "new_r1_3", Action: QuestActionHarvestPlant, Target: 99, Description: "Changed R1"},
				},
				Reward: QuestReward{Type: QuestRewardTypeCoin, Quantity: 1},
			},
			{
				Round: 2,
				Tasks: []DailyQuestTaskDefinition{
					{TaskID: "reloaded_r2_1", Action: QuestActionWaterPlant, Target: 1, Description: "Reloaded R2"},
					{TaskID: "reloaded_r2_2", Action: QuestActionPlantSeed, Target: 1, Description: "Reloaded R2"},
					{TaskID: "reloaded_r2_3", Action: QuestActionHarvestPlant, Target: 1, Description: "Reloaded R2"},
				},
				Reward: QuestReward{Type: QuestRewardTypeGem, Quantity: 7},
			},
		},
	}
	masterDataMu.Unlock()

	// Active Round 1 must still keep its original snapshot tasks & progress!
	stRaw, err := DailyQuestGetStateRPC(ctx, fertilizerLogger{}, nil, store, "")
	if err != nil {
		t.Fatal(err)
	}
	var st DailyQuestStateResponse
	_ = json.Unmarshal([]byte(stRaw), &st)
	if st.Tasks[0].TaskID != "r1_plant_3" || st.Tasks[0].Progress != 3 {
		t.Fatalf("active round 1 snapshot was overwritten by reload: %+v", st.Tasks)
	}

	// Finish original Round 1 and claim -> Round 2 must pick up reloaded catalog!
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionWaterPlant, Delta: 3}, fixedNow)
	recordDailyQuestProgress(ctx, fertilizerLogger{}, store, userID, DailyQuestEvent{Action: QuestActionCollectFlowerCoin, Delta: 5}, fixedNow)

	claimRaw, err := DailyQuestClaimRPC(ctx, fertilizerLogger{}, nil, store, `{"day":"2026-12-16","round":1}`)
	if err != nil {
		t.Fatalf("claim round 1 after reload failed: %v", err)
	}
	var claimResp dailyQuestClaimResponse
	_ = json.Unmarshal([]byte(claimRaw), &claimResp)
	if claimResp.State.CurrentRound != 2 || claimResp.State.Tasks[0].TaskID != "reloaded_r2_1" || claimResp.State.Reward.Type != QuestRewardTypeGem || claimResp.State.Reward.Quantity != 7 {
		t.Fatalf("expected round 2 to use reloaded catalog, got %+v", claimResp.State)
	}
}

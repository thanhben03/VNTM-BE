package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

type sentNotificationRecord struct {
	userID   string
	subject  string
	content  map[string]any
	code     int
	senderID string
}

type friendInteractMockNakama struct {
	*friendMockNakama
	wallets                   map[string]map[string]int64
	notifications             []sentNotificationRecord
	failNextGardenWriteByUser map[string]int
}

func newFriendInteractMockNakama() *friendInteractMockNakama {
	return &friendInteractMockNakama{
		friendMockNakama:          newFriendMockNakama(),
		wallets:                   make(map[string]map[string]int64),
		failNextGardenWriteByUser: make(map[string]int),
	}
}

func (m *friendInteractMockNakama) addUserWithWallet(id, username, displayName string, online bool, level int, coin int64) {
	m.addUser(id, username, displayName, online, level)
	rawRes, _ := json.Marshal(PlayerResources{
		Level:               level,
		UnlockedCloudLayers: 1,
		WalletMigrated:      true,
	})
	m.storage[m.sKey(playerStateCollection, id, playerStateKey)] = friendMockStorageRecord{
		value:   string(rawRes),
		version: "v1",
	}
	m.wallets[id] = map[string]int64{
		shopCurrencyCoin: coin,
		shopCurrencyGem:  50,
	}
}

func (m *friendInteractMockNakama) AccountGetId(_ context.Context, userID string) (*api.Account, error) {
	w := m.wallets[userID]
	if w == nil {
		w = map[string]int64{}
	}
	raw, _ := json.Marshal(w)
	return &api.Account{
		User:   m.users[userID],
		Wallet: string(raw),
	}, nil
}

func (m *friendInteractMockNakama) StorageWrite(ctx context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	for _, w := range writes {
		if w.Collection == playerStateCollection && w.Key == playerGardenKey {
			if rem := m.failNextGardenWriteByUser[w.UserID]; rem > 0 {
				m.failNextGardenWriteByUser[w.UserID] = rem - 1
				// Simulate concurrent owner update bumping version.
				sk := m.sKey(w.Collection, w.UserID, w.Key)
				if rec, ok := m.storage[sk]; ok {
					m.verSeq++
					rec.version = fmt.Sprintf("v_concurrent_%d", m.verSeq)
					m.storage[sk] = rec
				}
				return nil, errors.New("version check failed: concurrent write")
			}
		}
	}
	return m.friendMockNakama.StorageWrite(ctx, writes)
}

func (m *friendInteractMockNakama) MultiUpdate(
	ctx context.Context,
	_ []*runtime.AccountUpdate,
	storageWrites []*runtime.StorageWrite,
	_ []*runtime.StorageDelete,
	walletUpdates []*runtime.WalletUpdate,
	_ bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	acks, err := m.StorageWrite(ctx, storageWrites)
	if err != nil {
		return nil, nil, err
	}
	results := make([]*runtime.WalletUpdateResult, 0, len(walletUpdates))
	for _, wu := range walletUpdates {
		if m.wallets[wu.UserID] == nil {
			m.wallets[wu.UserID] = map[string]int64{}
		}
		prev := make(map[string]int64, len(m.wallets[wu.UserID]))
		for k, v := range m.wallets[wu.UserID] {
			prev[k] = v
		}
		for k, delta := range wu.Changeset {
			m.wallets[wu.UserID][k] += delta
		}
		updated := make(map[string]int64, len(m.wallets[wu.UserID]))
		for k, v := range m.wallets[wu.UserID] {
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

func (m *friendInteractMockNakama) NotificationSend(
	_ context.Context,
	userID, subject string,
	content map[string]interface{},
	code int,
	sender string,
	_ bool,
) error {
	m.notifications = append(m.notifications, sentNotificationRecord{
		userID:   userID,
		subject:  subject,
		content:  content,
		code:     code,
		senderID: sender,
	})
	return nil
}

func TestFriendHelpWaterTreatDiseaseLogAndNotifications(t *testing.T) {
	mock := newFriendInteractMockNakama()
	mock.addUserWithWallet("u1", "alice", "Alice", true, 5, 100)
	mock.addUserWithWallet("u2", "bob", "Bob", true, 8, 200)
	mock.setEdge("u1", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u1", nakamaFriendStateFriend)

	fixedNow := time.Date(2026, 12, 17, 10, 0, 0, 0, ictLocation)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	// Seed u2's garden: 0_0 needs water, 0_1 has buom disease.
	gRaw, _ := json.Marshal(PlayerGarden{
		Placements: []SlotPlacement{
			{
				SlotID:    "0_0",
				PotItemID: "chaudong",
				Plant: &PotPlant{
					SeedItemID:       "seed_rose",
					PlantedAt:        fixedNow.Unix() - 100,
					GrowthStartedAt:  0,
					LastCalculatedAt: fixedNow.Unix() - 100,
					Health:           defaultPlantHealth,
				},
			},
			{
				SlotID:    "0_1",
				PotItemID: "chaudong",
				Plant: &PotPlant{
					SeedItemID:       "seed_rose",
					PlantedAt:        fixedNow.Unix() - 200,
					WateredAt:        fixedNow.Unix() - 200,
					GrowthStartedAt:  fixedNow.Unix() - 200,
					LastCalculatedAt: fixedNow.Unix(),
					Health:           85,
					DiseaseOccurred:  true,
					Disease:          &PlantDisease{Type: "buom", Severity: 1, StartedAt: fixedNow.Unix() - 30},
				},
			},
		},
	})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerGardenKey)] = friendMockStorageRecord{value: string(gRaw), version: "v1"}

	// 1. Help water 0_0
	waterRaw, err := FriendHelpWaterRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_0"}`)
	if err != nil {
		t.Fatalf("FriendHelpWaterRPC failed: %v", err)
	}
	var waterResp FriendInteractResponse
	if err := json.Unmarshal([]byte(waterRaw), &waterResp); err != nil {
		t.Fatal(err)
	}
	if waterResp.Reward.Coin != 20 || waterResp.Reward.Exp != 5 || waterResp.Reward.FriendshipPoints != 5 {
		t.Fatalf("unexpected water reward: %+v", waterResp.Reward)
	}
	if waterResp.Resources == nil || waterResp.Resources.Coin != 120 {
		t.Fatalf("expected caller coin 120, got %+v", waterResp.Resources)
	}
	if waterResp.Friendship.Points != 5 {
		t.Fatalf("expected friendship points 5, got %+v", waterResp.Friendship)
	}
	if waterResp.InteractionQuota.WaterRemainingForFriend != 2 {
		t.Fatalf("expected 2 remaining water quota for friend, got %+v", waterResp.InteractionQuota)
	}

	// Second water on same slot fails because it's already watered.
	if _, err := FriendHelpWaterRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_0"}`); err == nil {
		t.Fatal("expected error watering already watered plant")
	}

	// 2. Help treat disease 0_1
	treatRaw, err := FriendHelpTreatDiseaseRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_1"}`)
	if err != nil {
		t.Fatalf("FriendHelpTreatDiseaseRPC failed: %v", err)
	}
	var treatResp FriendInteractResponse
	if err := json.Unmarshal([]byte(treatRaw), &treatResp); err != nil {
		t.Fatal(err)
	}
	if treatResp.Reward.Coin != 40 || treatResp.Reward.Exp != 10 || treatResp.Reward.FriendshipPoints != 10 {
		t.Fatalf("unexpected treat reward: %+v", treatResp.Reward)
	}
	if treatResp.Friendship.Points != 15 {
		t.Fatalf("expected cumulative friendship points 15, got %+v", treatResp.Friendship)
	}
	if treatResp.Resources == nil || treatResp.Resources.Coin != 160 {
		t.Fatalf("expected caller coin 160, got %+v", treatResp.Resources)
	}

	// 3. Garden log of u2 has 2 entries (newest first: treat, then water) & 2 notifications with code 102
	logRaw, err := FriendGetGardenLogRPC(ctxWithUser("u2"), nil, nil, mock, `{"limit":10}`)
	if err != nil {
		t.Fatalf("FriendGetGardenLogRPC failed: %v", err)
	}
	var logResp FriendGardenLogResponse
	if err := json.Unmarshal([]byte(logRaw), &logResp); err != nil {
		t.Fatal(err)
	}
	if len(logResp.Entries) != 2 {
		t.Fatalf("expected 2 log entries, got %d", len(logResp.Entries))
	}
	if logResp.Entries[0].Action != friendLogActionHelpTreatDisease || logResp.Entries[1].Action != friendLogActionHelpWater {
		t.Fatalf("unexpected log order: %+v", logResp.Entries)
	}
	if len(mock.notifications) != 2 || mock.notifications[0].code != notificationCodeFriendGardenHelp || mock.notifications[1].code != notificationCodeFriendGardenHelp {
		t.Fatalf("expected 2 help notifications (code 102), got %+v", mock.notifications)
	}

	// 4. Also works on NPC Chú Cuội (0_1 needs water, 0_3 has buom disease) and persists overlay in daily record
	if _, err := FriendHelpWaterRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi","slotId":"0_1"}`); err != nil {
		t.Fatalf("NPC help water failed: %v", err)
	}
	if _, err := FriendHelpTreatDiseaseRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi","slotId":"0_3"}`); err != nil {
		t.Fatalf("NPC help treat failed: %v", err)
	}
	// Repeat on same NPC slot today must fail
	if _, err := FriendHelpWaterRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi","slotId":"0_1"}`); err == nil {
		t.Fatal("expected repeat NPC water on same slot to fail")
	}
}

func TestFriendStealCoinOwnerProtectionAndLimits(t *testing.T) {
	cfg := getFriendConfig().Competitive
	if got := computeStealCoinCount(0, cfg); got != 0 {
		t.Fatalf("expected 0 stolen from 0, got %d", got)
	}
	if got := computeStealCoinCount(1, cfg); got != 0 {
		t.Fatalf("expected 0 stolen from 1 (owner protection), got %d", got)
	}
	if got := computeStealCoinCount(2, cfg); got != 1 {
		t.Fatalf("expected 1 stolen from 2, got %d", got)
	}
	if got := computeStealCoinCount(10, cfg); got != 2 {
		t.Fatalf("expected 2 stolen from 10 (20%%), got %d", got)
	}

	mock := newFriendInteractMockNakama()
	mock.addUserWithWallet("u1", "alice", "Alice", true, 5, 100)
	mock.addUserWithWallet("u2", "bob", "Bob", true, 8, 200)
	mock.setEdge("u1", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u1", nakamaFriendStateFriend)

	fixedNow := time.Date(2026, 12, 17, 11, 0, 0, 0, ictLocation)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	// 0_0 has only 1 coin (protected), 0_1 has 5 coins (steals 1, leaves 4), 0_2 has 10 coins (steals 2, leaves 8), 0_3 has 10 coins (blocked by per-friend limit=2).
	gRaw, _ := json.Marshal(PlayerGarden{
		Placements: []SlotPlacement{
			{
				SlotID: "0_0", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 1000, GrowthStartedAt: fixedNow.Unix() - 1000, LastCalculatedAt: fixedNow.Unix(), Health: 100, DiseaseOccurred: true, CoinBanked: 1, CoinAccrualAt: fixedNow.Unix()},
			},
			{
				SlotID: "0_1", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 1000, GrowthStartedAt: fixedNow.Unix() - 1000, LastCalculatedAt: fixedNow.Unix(), Health: 100, DiseaseOccurred: true, CoinBanked: 5, CoinAccrualAt: fixedNow.Unix()},
			},
			{
				SlotID: "0_2", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 1000, GrowthStartedAt: fixedNow.Unix() - 1000, LastCalculatedAt: fixedNow.Unix(), Health: 100, DiseaseOccurred: true, CoinBanked: 10, CoinAccrualAt: fixedNow.Unix()},
			},
			{
				SlotID: "0_3", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 1000, GrowthStartedAt: fixedNow.Unix() - 1000, LastCalculatedAt: fixedNow.Unix(), Health: 100, DiseaseOccurred: true, CoinBanked: 10, CoinAccrualAt: fixedNow.Unix()},
			},
		},
	})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerGardenKey)] = friendMockStorageRecord{value: string(gRaw), version: "v1"}

	// Protected pot (1 coin) must fail.
	if _, err := FriendStealCoinRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_0"}`); err == nil {
		t.Fatal("expected steal from 1-coin pot to fail")
	}

	// Steal from 0_1 (5 coins -> steals 1)
	raw1, err := FriendStealCoinRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_1"}`)
	if err != nil {
		t.Fatalf("steal 0_1 failed: %v", err)
	}
	var resp1 FriendInteractResponse
	_ = json.Unmarshal([]byte(raw1), &resp1)
	if resp1.Reward.CoinsStolen != 1 || resp1.Reward.Coin != 1 {
		t.Fatalf("expected 1 coin stolen from 0_1, got %+v", resp1.Reward)
	}

	// Steal from 0_2 (10 coins -> steals 2)
	raw2, err := FriendStealCoinRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_2"}`)
	if err != nil {
		t.Fatalf("steal 0_2 failed: %v", err)
	}
	var resp2 FriendInteractResponse
	_ = json.Unmarshal([]byte(raw2), &resp2)
	if resp2.Reward.CoinsStolen != 2 || resp2.InteractionQuota.StealRemainingForFriend != 0 {
		t.Fatalf("unexpected resp2: %+v", resp2)
	}

	// 3rd steal from u2 hits dailyLimitPerFriend (2)
	if _, err := FriendStealCoinRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_3"}`); err == nil {
		t.Fatal("expected daily per-friend steal limit error")
	}

	if len(mock.notifications) != 2 || mock.notifications[0].code != notificationCodeFriendGardenAlert {
		t.Fatalf("expected 2 alert notifications (code 103), got %+v", mock.notifications)
	}
}

func TestFriendDropBugCooldownProtectionAndOptimisticRetry(t *testing.T) {
	mock := newFriendInteractMockNakama()
	mock.addUserWithWallet("u1", "alice", "Alice", true, 5, 100)
	mock.addUserWithWallet("u2", "bob", "Bob", true, 8, 200)
	mock.setEdge("u1", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u1", nakamaFriendStateFriend)

	fixedNow := time.Date(2026, 12, 17, 12, 0, 0, 0, ictLocation)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	gRaw, _ := json.Marshal(PlayerGarden{
		Placements: []SlotPlacement{
			{
				SlotID: "0_0", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 200, GrowthStartedAt: fixedNow.Unix() - 200, LastCalculatedAt: fixedNow.Unix(), Health: 100, DiseaseProtectionUntil: fixedNow.Unix() + 600},
			},
			{
				SlotID: "0_1", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 200, GrowthStartedAt: fixedNow.Unix() - 200, LastCalculatedAt: fixedNow.Unix(), Health: 100},
			},
			{
				SlotID: "0_2", PotItemID: "chaudong",
				Plant: &PotPlant{SeedItemID: "seed_rose", PlantedAt: fixedNow.Unix() - 200, GrowthStartedAt: fixedNow.Unix() - 200, LastCalculatedAt: fixedNow.Unix(), Health: 100},
			},
		},
	})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerGardenKey)] = friendMockStorageRecord{value: string(gRaw), version: "v1"}

	// Protected plant rejected
	if _, err := FriendDropBugRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_0"}`); err == nil {
		t.Fatal("expected protected plant to reject drop bug")
	}

	// Simulate 1 optimistic lock conflict on u2's garden -> retry must succeed on attempt 2!
	mock.failNextGardenWriteByUser["u2"] = 1
	raw, err := FriendDropBugRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_1"}`)
	if err != nil {
		t.Fatalf("FriendDropBugRPC with 1 version conflict should succeed via retry, got: %v", err)
	}
	var resp FriendInteractResponse
	_ = json.Unmarshal([]byte(raw), &resp)
	if resp.DiseaseType != "buom" || resp.InteractionQuota.DropBugRemainingForFriend != 0 {
		t.Fatalf("unexpected drop bug response: %+v", resp)
	}

	// Second drop bug on u2 same day fails (limit & cooldown)
	if _, err := FriendDropBugRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_2"}`); err == nil {
		t.Fatal("expected drop bug limit/cooldown error")
	}

	// Advance clock to next ICT day -> daily quota resets!
	fixedNow = fixedNow.Add(24 * time.Hour)
	if _, err := FriendDropBugRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_2"}`); err != nil {
		t.Fatalf("expected drop bug allowed on next ICT day, got: %v", err)
	}
}

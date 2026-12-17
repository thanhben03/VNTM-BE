package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestFriendSendListClaimGiftAndICTReset(t *testing.T) {
	mock := newFriendInteractMockNakama()
	mock.addUserWithWallet("u1", "alice", "Alice", true, 10, 500)
	mock.addUserWithWallet("u2", "bob", "Bob", true, 12, 300)
	mock.addUserWithWallet("u3", "charlie", "Charlie", true, 14, 400)

	mock.setEdge("u1", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u1", nakamaFriendStateFriend)
	mock.setEdge("u3", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u3", nakamaFriendStateFriend)

	fixedNow := time.Date(2026, 12, 17, 15, 0, 0, 0, ictLocation)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	// 1. u1 sends gift to u2 on WingedGift slot 0_3
	sendRaw, err := FriendSendGiftRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_3"}`)
	if err != nil {
		t.Fatalf("FriendSendGiftRPC failed: %v", err)
	}
	var sendResp FriendSendGiftResponse
	if err := json.Unmarshal([]byte(sendRaw), &sendResp); err != nil {
		t.Fatal(err)
	}
	if !sendResp.Sent || sendResp.Gift.SlotID != "0_3" || sendResp.Gift.SenderUserID != "u1" {
		t.Fatalf("unexpected sendResp: %+v", sendResp)
	}
	if sendResp.Friendship.Points != 10 || sendResp.Friendship.Level != 1 {
		t.Fatalf("expected 10 friendship points, got %+v", sendResp.Friendship)
	}
	if sendResp.InteractionQuota.CanSendGiftToday {
		t.Fatal("expected canSendGiftToday=false after sending gift")
	}
	if len(mock.notifications) != 1 || mock.notifications[0].code != notificationCodeFriendGift {
		t.Fatalf("expected notification code 101, got %+v", mock.notifications)
	}

	// Duplicate same-day gift to u2 rejected
	if _, err := FriendSendGiftRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_4"}`); err == nil {
		t.Fatal("expected duplicate gift same day error")
	}

	// NPC gift rejected
	if _, err := FriendSendGiftRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi","slotId":"0_0"}`); err == nil {
		t.Fatal("expected NPC gift rejection")
	}

	// 2. u3 also tries slot 0_3 (already occupied by u1's gift) -> auto-assigns open slot 0_0!
	send3Raw, err := FriendSendGiftRPC(ctxWithUser("u3"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_3"}`)
	if err != nil {
		t.Fatalf("u3 send gift failed: %v", err)
	}
	var send3Resp FriendSendGiftResponse
	_ = json.Unmarshal([]byte(send3Raw), &send3Resp)
	if send3Resp.Gift.SlotID != "0_0" {
		t.Fatalf("expected occupied slot 0_3 to reassign to 0_0, got %q", send3Resp.Gift.SlotID)
	}

	// 3. Visiting u2's garden exposes both pendingGifts for WingedGift display
	visitRaw, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`)
	if err != nil {
		t.Fatalf("FriendGetGardenRPC failed: %v", err)
	}
	var visitResp FriendGetGardenResponse
	_ = json.Unmarshal([]byte(visitRaw), &visitResp)
	if len(visitResp.PendingGifts) != 2 {
		t.Fatalf("expected 2 pendingGifts on u2 garden, got %d", len(visitResp.PendingGifts))
	}

	// 4. u2 lists gifts
	listRaw, err := FriendListGiftsRPC(ctxWithUser("u2"), nil, nil, mock, `{}`)
	if err != nil {
		t.Fatalf("FriendListGiftsRPC failed: %v", err)
	}
	var listResp FriendListGiftsResponse
	_ = json.Unmarshal([]byte(listRaw), &listResp)
	if len(listResp.Gifts) != 2 || listResp.ReceivedToday != 0 || listResp.MaxReceivePerDay != 20 {
		t.Fatalf("unexpected gift inbox: %+v", listResp)
	}

	// 5. u2 claims u1's single gift -> gets +100 coin (300 -> 400)
	claimRaw, err := FriendClaimGiftRPC(ctxWithUser("u2"), nil, nil, mock, `{"giftId":"`+sendResp.Gift.ID+`"}`)
	if err != nil {
		t.Fatalf("FriendClaimGiftRPC single failed: %v", err)
	}
	var claimResp FriendClaimGiftResponse
	_ = json.Unmarshal([]byte(claimRaw), &claimResp)
	if claimResp.ClaimedCount != 1 || len(claimResp.RemainingGifts) != 1 || claimResp.Resources == nil || claimResp.Resources.Coin != 400 {
		t.Fatalf("unexpected single claim resp: %+v", claimResp)
	}

	// Double-claim same giftId must fail
	if _, err := FriendClaimGiftRPC(ctxWithUser("u2"), nil, nil, mock, `{"giftId":"`+sendResp.Gift.ID+`"}`); err == nil {
		t.Fatal("expected double claim error")
	}

	// Claim all remaining gifts -> claims u3's gift (+100 coin -> 500)
	claimAllRaw, err := FriendClaimGiftRPC(ctxWithUser("u2"), nil, nil, mock, `{"claimAll":true}`)
	if err != nil {
		t.Fatalf("FriendClaimGiftRPC claimAll failed: %v", err)
	}
	var claimAllResp FriendClaimGiftResponse
	_ = json.Unmarshal([]byte(claimAllRaw), &claimAllResp)
	if claimAllResp.ClaimedCount != 1 || len(claimAllResp.RemainingGifts) != 0 || claimAllResp.Resources.Coin != 500 || claimAllResp.ReceivedToday != 2 {
		t.Fatalf("unexpected claimAll resp: %+v", claimAllResp)
	}

	// 6. Advance to next ICT day -> u1 can send gift to u2 again!
	fixedNow = fixedNow.Add(24 * time.Hour)
	if _, err := FriendSendGiftRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_5"}`); err != nil {
		t.Fatalf("expected gift allowed next ICT day, got: %v", err)
	}
}

func TestFriendshipLevelProgressionAndDailyQuestSocialHooks(t *testing.T) {
	cfg := getFriendConfig()
	if lvl, title := computeFriendshipLevel(cfg, 0); lvl != 1 || title != "Mới quen" {
		t.Fatalf("0 pts -> %d %q", lvl, title)
	}
	if lvl, title := computeFriendshipLevel(cfg, 100); lvl != 2 || title != "Bạn thân" {
		t.Fatalf("100 pts -> %d %q", lvl, title)
	}
	if lvl, title := computeFriendshipLevel(cfg, 300); lvl != 3 || title != "Tri kỷ" {
		t.Fatalf("300 pts -> %d %q", lvl, title)
	}
	if lvl, title := computeFriendshipLevel(cfg, 700); lvl != 4 || title != "Hàng xóm vàng" {
		t.Fatalf("700 pts -> %d %q", lvl, title)
	}

	// All 5 social actions must be valid Daily Quest actions.
	socialActions := []string{
		QuestActionAddFriend,
		QuestActionVisitFriend,
		QuestActionHelpWaterFriend,
		QuestActionHelpTreatFriend,
		QuestActionSendFriendGift,
	}
	for _, action := range socialActions {
		if !isValidDailyQuestAction(action) {
			t.Fatalf("expected %q to be a valid daily quest action", action)
		}
	}

	// Verify recordDailyQuestProgress advances a social task when active.
	mock := newFriendInteractMockNakama()
	mock.addUserWithWallet("u1", "alice", "Alice", true, 5, 100)
	mock.addUserWithWallet("u2", "bob", "Bob", true, 5, 100)
	mock.setEdge("u1", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u1", nakamaFriendStateFriend)

	fixedNow := time.Date(2026, 12, 17, 16, 0, 0, 0, ictLocation)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	day := ictDayKey(fixedNow)
	questRecord := DailyQuestDayRecord{
		CurrentRound: 1,
		TotalRounds:  1,
		Tasks: []DailyQuestTaskState{
			{TaskID: "t_visit", Action: QuestActionVisitFriend, Target: 1, Description: "Thăm vườn bạn"},
			{TaskID: "t_gift", Action: QuestActionSendFriendGift, Target: 1, Description: "Tặng quà bạn"},
		},
		Reward: QuestReward{Type: QuestRewardTypeCoin, Quantity: 100},
	}
	rawQuest, _ := json.Marshal(questRecord)
	mock.storage[mock.sKey(dailyQuestCollection, "u1", day)] = friendMockStorageRecord{value: string(rawQuest), version: "v1"}

	visitRaw, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`)
	if err != nil {
		t.Fatalf("visit failed: %v", err)
	}
	var visitResp FriendGetGardenResponse
	_ = json.Unmarshal([]byte(visitRaw), &visitResp)
	if visitResp.DailyQuest == nil || visitResp.DailyQuest.CanClaim {
		t.Fatalf("expected dailyQuest summary with canClaim=false after 1/2 tasks, got %+v", visitResp.DailyQuest)
	}

	giftRaw, err := FriendSendGiftRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2","slotId":"0_1"}`)
	if err != nil {
		t.Fatalf("send gift failed: %v", err)
	}
	var giftResp FriendSendGiftResponse
	_ = json.Unmarshal([]byte(giftRaw), &giftResp)
	if giftResp.DailyQuest == nil || !giftResp.DailyQuest.CanClaim {
		t.Fatalf("expected dailyQuest summary with canClaim=true after 2/2 tasks, got %+v", giftResp.DailyQuest)
	}
}

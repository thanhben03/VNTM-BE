package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type friendMockStorageRecord struct {
	value   string
	version string
}

type friendMockNakama struct {
	runtime.NakamaModule
	users   map[string]*api.User
	storage map[string]friendMockStorageRecord // key: collection|userID|key
	edges   map[string]map[string]int32        // source -> dest -> state
	verSeq  int
}

func newFriendMockNakama() *friendMockNakama {
	return &friendMockNakama{
		users:   make(map[string]*api.User),
		storage: make(map[string]friendMockStorageRecord),
		edges:   make(map[string]map[string]int32),
	}
}

func (m *friendMockNakama) LeaderboardRecordWrite(_ context.Context, id, ownerID, _ string, score, subscore int64, _ map[string]interface{}, _ *int) (*api.LeaderboardRecord, error) {
	return &api.LeaderboardRecord{LeaderboardId: id, OwnerId: ownerID, Score: score, Subscore: subscore}, nil
}

func (m *friendMockNakama) addUser(id, username, displayName string, online bool, level int) {
	m.users[id] = &api.User{
		Id:          id,
		Username:    username,
		DisplayName: displayName,
		Online:      online,
		UpdateTime:  timestamppb.New(time.Unix(1700000000, 0)),
	}
	rawRes, _ := json.Marshal(PlayerResources{Level: level, UnlockedCloudLayers: 1})
	m.storage[m.sKey(playerStateCollection, id, playerStateKey)] = friendMockStorageRecord{
		value:   string(rawRes),
		version: "v1",
	}
}

func (m *friendMockNakama) sKey(collection, userID, key string) string {
	return collection + "|" + userID + "|" + key
}

func (m *friendMockNakama) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	var out []*api.StorageObject
	for _, r := range reads {
		rec, ok := m.storage[m.sKey(r.Collection, r.UserID, r.Key)]
		if !ok {
			continue
		}
		out = append(out, &api.StorageObject{
			Collection: r.Collection,
			Key:        r.Key,
			UserId:     r.UserID,
			Value:      rec.value,
			Version:    rec.version,
		})
	}
	return out, nil
}

func (m *friendMockNakama) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		sk := m.sKey(w.Collection, w.UserID, w.Key)
		existing, exists := m.storage[sk]
		if w.Version == "*" && exists {
			return nil, errors.New("version check failed: already exists")
		}
		if w.Version != "" && w.Version != "*" && (!exists || existing.version != w.Version) {
			return nil, errors.New("version check failed: mismatch")
		}
		m.verSeq++
		nextVer := fmt.Sprintf("v%d", m.verSeq)
		m.storage[sk] = friendMockStorageRecord{
			value:   w.Value,
			version: nextVer,
		}
		acks = append(acks, &api.StorageObjectAck{
			Collection: w.Collection,
			Key:        w.Key,
			UserId:     w.UserID,
			Version:    nextVer,
		})
	}
	return acks, nil
}

func (m *friendMockNakama) StorageDelete(_ context.Context, deletes []*runtime.StorageDelete) error {
	for _, d := range deletes {
		delete(m.storage, m.sKey(d.Collection, d.UserID, d.Key))
	}
	return nil
}

func (m *friendMockNakama) UsersGetId(_ context.Context, userIDs []string, _ []string) ([]*api.User, error) {
	var out []*api.User
	for _, id := range userIDs {
		if u, ok := m.users[id]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *friendMockNakama) AccountGetId(_ context.Context, userID string) (*api.Account, error) {
	return &api.Account{
		User:   m.users[userID],
		Wallet: "{}",
	}, nil
}

func (m *friendMockNakama) setEdge(src, dst string, state int32) {
	if m.edges[src] == nil {
		m.edges[src] = make(map[string]int32)
	}
	m.edges[src][dst] = state
}

func (m *friendMockNakama) delEdge(src, dst string) {
	if m.edges[src] != nil {
		delete(m.edges[src], dst)
	}
}

func (m *friendMockNakama) FriendsList(_ context.Context, userID string, _ int, state *int, _ string) ([]*api.Friend, string, error) {
	var out []*api.Friend
	for dst, st := range m.edges[userID] {
		if state != nil && int(st) != *state {
			continue
		}
		u := m.users[dst]
		if u == nil {
			continue
		}
		out = append(out, &api.Friend{
			User:       u,
			State:      wrapperspb.Int32(st),
			UpdateTime: timestamppb.New(time.Unix(1700000100, 0)),
		})
	}
	return out, "", nil
}

func (m *friendMockNakama) FriendsAdd(_ context.Context, userID string, _ string, ids []string, _ []string, _ map[string]any) error {
	for _, dst := range ids {
		if m.edges[userID] != nil && m.edges[userID][dst] == nakamaFriendStateInviteReceived {
			m.setEdge(userID, dst, nakamaFriendStateFriend)
			m.setEdge(dst, userID, nakamaFriendStateFriend)
			continue
		}
		m.setEdge(userID, dst, nakamaFriendStateInviteSent)
		m.setEdge(dst, userID, nakamaFriendStateInviteReceived)
	}
	return nil
}

func (m *friendMockNakama) FriendsDelete(_ context.Context, userID string, _ string, ids []string, _ []string) error {
	for _, dst := range ids {
		if m.edges[userID] != nil && m.edges[userID][dst] == nakamaFriendStateBlocked {
			m.delEdge(userID, dst)
			continue
		}
		m.delEdge(userID, dst)
		if m.edges[dst] != nil && m.edges[dst][userID] != nakamaFriendStateBlocked {
			m.delEdge(dst, userID)
		}
	}
	return nil
}

func (m *friendMockNakama) FriendsBlock(_ context.Context, userID string, _ string, ids []string, _ []string) error {
	for _, dst := range ids {
		m.setEdge(userID, dst, nakamaFriendStateBlocked)
		if m.edges[dst] != nil && m.edges[dst][userID] != nakamaFriendStateBlocked {
			m.delEdge(dst, userID)
		}
	}
	return nil
}

func ctxWithUser(userID string) context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
}

func TestFriendConfigValidation(t *testing.T) {
	cfg, err := parseFriendConfig(defaultFriendConfigRaw)
	if err != nil {
		t.Fatalf("default friend_config.json invalid: %v", err)
	}
	if cfg.MaxFriends != 100 || cfg.FriendCodeLength != 8 || len(cfg.NPCFriends) == 0 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	invalidPayloads := []string{
		`{"maxFriends":0,"maxPendingSent":10,"searchLimit":10,"recommendLimit":10,"friendCodeLength":8,"friendshipLevels":[{"level":1,"minPoints":0,"title":"A"}]}`,
		`{"maxFriends":10,"maxPendingSent":10,"searchLimit":10,"recommendLimit":10,"friendCodeLength":4,"friendshipLevels":[{"level":1,"minPoints":0,"title":"A"}]}`,
		`{"maxFriends":10,"maxPendingSent":10,"searchLimit":10,"recommendLimit":10,"friendCodeLength":8,"friendshipLevels":[]}`,
		`{"maxFriends":10,"maxPendingSent":10,"searchLimit":10,"recommendLimit":10,"friendCodeLength":8,"friendshipLevels":[{"level":1,"minPoints":0,"title":"A"},{"level":2,"minPoints":0,"title":"B"}]}`,
		`{"maxFriends":10,"maxPendingSent":10,"searchLimit":10,"recommendLimit":10,"friendCodeLength":8,"friendshipLevels":[{"level":1,"minPoints":0,"title":"A"}],"npcFriends":[{"npcId":"n1","displayName":"A","level":1,"unlockedCloudLayers":1},{"npcId":"n1","displayName":"B","level":1,"unlockedCloudLayers":1}]}`,
	}
	for i, raw := range invalidPayloads {
		if _, err := parseFriendConfig([]byte(raw)); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

func TestFriendCodeNormalizationAndCollisionRetry(t *testing.T) {
	if got := normalizeFriendCode(" k7m9-p2xq "); got != "K7M9P2XQ" {
		t.Fatalf("normalizeFriendCode=%q", got)
	}
	if !isValidFriendCodeFormat("K7M9P2XQ", 8) {
		t.Fatal("expected valid friend code")
	}
	// Ambiguous chars 0, O, 1, I, L must be rejected.
	for _, bad := range []string{"K7M9P2X0", "K7M9P2XO", "K7M9P2X1", "K7M9P2XI", "K7M9P2XL", "SHORT"} {
		if isValidFriendCodeFormat(bad, 8) {
			t.Fatalf("expected %q to be invalid", bad)
		}
	}

	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 10)
	mock.addUser("u2", "bob", "Bob", false, 5)

	seq := []string{"AAAA2222", "AAAA2222", "BBBB3333"}
	idx := 0
	origGen := friendCodeGeneratorFn
	friendCodeGeneratorFn = func(int) (string, error) {
		c := seq[idx]
		idx++
		return c, nil
	}
	t.Cleanup(func() { friendCodeGeneratorFn = origGen })

	now := time.Unix(1700001000, 0)
	p1, err := ensurePlayerSocialProfile(context.Background(), mock, "u1", now)
	if err != nil || p1.FriendCode != "AAAA2222" {
		t.Fatalf("p1=%+v err=%v", p1, err)
	}
	// Second user collides on AAAA2222 and retries to BBBB3333.
	p2, err := ensurePlayerSocialProfile(context.Background(), mock, "u2", now)
	if err != nil || p2.FriendCode != "BBBB3333" {
		t.Fatalf("p2=%+v err=%v", p2, err)
	}
	// Idempotent call returns existing code without allocating another.
	p1Again, err := ensurePlayerSocialProfile(context.Background(), mock, "u1", now)
	if err != nil || p1Again.FriendCode != "AAAA2222" {
		t.Fatalf("p1Again=%+v err=%v", p1Again, err)
	}

	foundID, ok, err := lookupUserIDByFriendCode(context.Background(), mock, "bbbb-3333")
	if err != nil || !ok || foundID != "u2" {
		t.Fatalf("lookup foundID=%q ok=%v err=%v", foundID, ok, err)
	}
}

func TestFriendProfileSendRespondListAndRemoveFlow(t *testing.T) {
	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 15)
	mock.addUser("u2", "bob", "Bob", true, 22)
	mock.addUser("u3", "charlie", "Charlie", false, 30)

	// Lazy backfill via friend_get_profile
	rawProf2, err := FriendGetProfileRPC(ctxWithUser("u2"), nil, nil, mock, "{}")
	if err != nil {
		t.Fatalf("FriendGetProfileRPC u2 failed: %v", err)
	}
	var prof2 FriendProfileResponse
	if err := json.Unmarshal([]byte(rawProf2), &prof2); err != nil {
		t.Fatal(err)
	}
	if prof2.Level != 22 || !isValidFriendCodeFormat(prof2.FriendCode, 8) {
		t.Fatalf("unexpected prof2: %+v", prof2)
	}

	// Self request rejected
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u1"}`); err == nil {
		t.Fatal("expected self request error")
	}

	// Send request by hyphenated Friend Code
	formattedCode := prof2.FriendCode[:4] + "-" + prof2.FriendCode[4:]
	sendRaw, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, fmt.Sprintf(`{"friendCode":%q}`, formattedCode))
	if err != nil {
		t.Fatalf("FriendSendRequestRPC failed: %v", err)
	}
	var sendResp FriendSendRequestResponse
	if err := json.Unmarshal([]byte(sendRaw), &sendResp); err != nil {
		t.Fatal(err)
	}
	if sendResp.Status != "sent" || sendResp.Friend == nil || sendResp.Friend.UserID != "u2" {
		t.Fatalf("unexpected sendResp: %+v", sendResp)
	}

	// Duplicate send rejected
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err == nil {
		t.Fatal("expected duplicate send error")
	}

	// Profile of u2 shows incomingRequestCount == 1
	rawProf2Again, err := FriendGetProfileRPC(ctxWithUser("u2"), nil, nil, mock, "{}")
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(rawProf2Again), &prof2)
	if prof2.IncomingRequestCount != 1 {
		t.Fatalf("expected 1 incoming request, got %d", prof2.IncomingRequestCount)
	}

	// u2 accepts u1
	accRaw, err := FriendRespondRequestRPC(ctxWithUser("u2"), nil, nil, mock, `{"targetUserId":"u1","action":"accept"}`)
	if err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	var accResp FriendRespondRequestResponse
	_ = json.Unmarshal([]byte(accRaw), &accResp)
	if accResp.Status != "accepted" || accResp.Friend == nil || accResp.Friend.Relation != friendRelationFriend {
		t.Fatalf("unexpected accept resp: %+v", accResp)
	}

	// Mutual auto-accept: u3 sends to u1, then u1 sends to u3 -> auto-accepted!
	if _, err := FriendSendRequestRPC(ctxWithUser("u3"), nil, nil, mock, `{"targetUserId":"u1"}`); err != nil {
		t.Fatalf("u3->u1 send failed: %v", err)
	}
	autoRaw, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u3"}`)
	if err != nil {
		t.Fatalf("u1->u3 auto-accept failed: %v", err)
	}
	var autoResp FriendSendRequestResponse
	_ = json.Unmarshal([]byte(autoRaw), &autoResp)
	if autoResp.Status != "accepted" {
		t.Fatalf("expected auto-accept, got %+v", autoResp)
	}

	// FriendListRPC sorting: NPC (Chú Cuội) first, then online (u2, lv22) before offline (u3, lv30)
	listRaw, err := FriendListRPC(ctxWithUser("u1"), nil, nil, mock, `{"filter":"all"}`)
	if err != nil {
		t.Fatalf("FriendListRPC failed: %v", err)
	}
	var listResp FriendListResponse
	if err := json.Unmarshal([]byte(listRaw), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Friends) != 3 {
		t.Fatalf("expected 3 friends (1 NPC + 2 players), got %d", len(listResp.Friends))
	}
	if !listResp.Friends[0].IsNPC || listResp.Friends[0].UserID != "npc_chu_cuoi" || !listResp.Friends[0].Online {
		t.Fatalf("expected NPC Chu Cuoi first and online, got %+v", listResp.Friends[0])
	}
	if listResp.Friends[1].UserID != "u2" || listResp.Friends[2].UserID != "u3" {
		t.Fatalf("expected online u2 before offline u3 after NPC, got %+v", listResp.Friends)
	}

	// Remove friend u3
	if _, err := FriendRemoveRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u3"}`); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	// Removing non-friend fails
	if _, err := FriendRemoveRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u3"}`); err == nil {
		t.Fatal("expected error removing non-friend")
	}

	// Test decline and cancel
	if _, err := FriendSendRequestRPC(ctxWithUser("u3"), nil, nil, mock, `{"targetUserId":"u1"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := FriendRespondRequestRPC(ctxWithUser("u3"), nil, nil, mock, `{"targetUserId":"u1","action":"cancel"}`); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	if _, err := FriendSendRequestRPC(ctxWithUser("u3"), nil, nil, mock, `{"targetUserId":"u1"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := FriendRespondRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u3","action":"decline"}`); err != nil {
		t.Fatalf("decline failed: %v", err)
	}
}

func TestFriendBlockTwoWayAndUnblock(t *testing.T) {
	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 10)
	mock.addUser("u2", "bob", "Bob", true, 12)

	p2, err := ensurePlayerSocialProfile(context.Background(), mock, "u2", time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}

	// Become friends first
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := FriendRespondRequestRPC(ctxWithUser("u2"), nil, nil, mock, `{"targetUserId":"u1","action":"accept"}`); err != nil {
		t.Fatal(err)
	}

	// u1 blocks u2
	if _, err := FriendBlockRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err != nil {
		t.Fatalf("block failed: %v", err)
	}

	// u2 cannot send request to u1 (reverse block check)
	if _, err := FriendSendRequestRPC(ctxWithUser("u2"), nil, nil, mock, `{"targetUserId":"u1"}`); err == nil {
		t.Fatal("expected blocked user u2 to be rejected when sending request to u1")
	}
	// u1 cannot send request to u2 either
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err == nil {
		t.Fatal("expected blocker u1 to be rejected when sending request to u2")
	}

	// Search by Friend Code must hide blocked user
	origSearch := friendSearchUsersFn
	friendSearchUsersFn = func(context.Context, *sql.DB, string, string, int) ([]friendUserCandidate, error) {
		return nil, nil
	}
	t.Cleanup(func() { friendSearchUsersFn = origSearch })

	searchRaw, err := FriendSearchRPC(ctxWithUser("u1"), nil, nil, mock, fmt.Sprintf(`{"query":%q}`, p2.FriendCode))
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	var searchResp FriendSearchResponse
	_ = json.Unmarshal([]byte(searchRaw), &searchResp)
	if len(searchResp.Items) != 0 {
		t.Fatalf("expected blocked user hidden from code search, got %+v", searchResp.Items)
	}

	// Unblock u2
	if _, err := FriendUnblockRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err != nil {
		t.Fatalf("unblock failed: %v", err)
	}
	// Now u2 can send request again
	if _, err := FriendSendRequestRPC(ctxWithUser("u2"), nil, nil, mock, `{"targetUserId":"u1"}`); err != nil {
		t.Fatalf("expected request allowed after unblock, got %v", err)
	}
}

func TestFriendLimitsEnforced(t *testing.T) {
	origCfg := getFriendConfig()
	t.Cleanup(func() {
		masterDataMu.Lock()
		activeFriendConfig = origCfg
		masterDataMu.Unlock()
	})
	masterDataMu.Lock()
	activeFriendConfig.MaxFriends = 1
	activeFriendConfig.MaxPendingSent = 1
	masterDataMu.Unlock()

	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 10)
	mock.addUser("u2", "bob", "Bob", true, 10)
	mock.addUser("u3", "charlie", "Charlie", true, 10)

	// Send 1 pending request (reaches maxPendingSent=1)
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err != nil {
		t.Fatal(err)
	}
	// Second pending request blocked
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u3"}`); err == nil {
		t.Fatal("expected maxPendingSent error")
	}

	// u2 accepts -> now u1 has 1 friend (reaches maxFriends=1)
	if _, err := FriendRespondRequestRPC(ctxWithUser("u2"), nil, nil, mock, `{"targetUserId":"u1","action":"accept"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u3"}`); err == nil {
		t.Fatal("expected maxFriends error for caller")
	}
	if _, err := FriendSendRequestRPC(ctxWithUser("u3"), nil, nil, mock, `{"targetUserId":"u1"}`); err == nil {
		t.Fatal("expected maxFriends error for target")
	}
}

func TestFriendSearchAndRecommendations(t *testing.T) {
	if got := escapeSQLLikePattern(`a%b_c\d`); got != `%a\%b\_c\\d%` {
		t.Fatalf("escapeSQLLikePattern=%q", got)
	}

	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 10)
	mock.addUser("u2", "bob_garden", "Bob", true, 11)
	mock.addUser("u3", "bobby", "Bobby", false, 12)
	mock.addUser("u4", "dave", "Dave", false, 9)

	p2, err := ensurePlayerSocialProfile(context.Background(), mock, "u2", time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}

	// Make u3 already friend with u1
	mock.setEdge("u1", "u3", nakamaFriendStateFriend)
	mock.setEdge("u3", "u1", nakamaFriendStateFriend)

	origSearch := friendSearchUsersFn
	origRec := friendRecommendCandidatesFn
	t.Cleanup(func() {
		friendSearchUsersFn = origSearch
		friendRecommendCandidatesFn = origRec
	})

	// Search by Friend Code also returns duplicate in SQL -> must deduplicate and place code match first.
	friendSearchUsersFn = func(_ context.Context, _ *sql.DB, _ string, _ string, _ int) ([]friendUserCandidate, error) {
		return []friendUserCandidate{
			{UserID: "u3", Username: "bobby", DisplayName: "Bobby", UpdatedUnix: 1700000000},
			{UserID: "u2", Username: "bob_garden", DisplayName: "Bob", UpdatedUnix: 1700000000},
		}, nil
	}
	rawSearch, err := FriendSearchRPC(ctxWithUser("u1"), nil, nil, mock, fmt.Sprintf(`{"query":%q}`, p2.FriendCode))
	if err != nil {
		t.Fatalf("FriendSearchRPC failed: %v", err)
	}
	var searchResp FriendSearchResponse
	if err := json.Unmarshal([]byte(rawSearch), &searchResp); err != nil {
		t.Fatal(err)
	}
	if len(searchResp.Items) != 2 || searchResp.Items[0].UserID != "u2" {
		t.Fatalf("expected u2 first and deduplicated, got %+v", searchResp.Items)
	}
	if searchResp.Items[0].Level != 11 || searchResp.Items[1].Relation != friendRelationFriend {
		t.Fatalf("unexpected search enrichment: %+v", searchResp.Items)
	}

	// Short query rejected
	if _, err := FriendSearchRPC(ctxWithUser("u1"), nil, nil, mock, `{"query":"a"}`); err == nil {
		t.Fatal("expected short query error")
	}

	// Recommendations exclude existing friend u3 and self u1
	friendRecommendCandidatesFn = func(_ context.Context, _ *sql.DB, _ string, _ int, _ int) ([]friendUserCandidate, error) {
		return []friendUserCandidate{
			{UserID: "u1", Username: "alice", DisplayName: "Alice", Level: 10},
			{UserID: "u2", Username: "bob_garden", DisplayName: "Bob", Level: 11},
			{UserID: "u3", Username: "bobby", DisplayName: "Bobby", Level: 12},
			{UserID: "u4", Username: "dave", DisplayName: "Dave", Level: 9},
		}, nil
	}
	rawRec, err := FriendGetRecommendationsRPC(ctxWithUser("u1"), nil, nil, mock, `{"limit":5}`)
	if err != nil {
		t.Fatalf("FriendGetRecommendationsRPC failed: %v", err)
	}
	var recResp FriendRecommendResponse
	if err := json.Unmarshal([]byte(rawRec), &recResp); err != nil {
		t.Fatal(err)
	}
	if len(recResp.Items) != 2 {
		t.Fatalf("expected 2 recommendations (u2, u4), got %+v", recResp.Items)
	}
	for _, it := range recResp.Items {
		if it.UserID == "u1" || it.UserID == "u3" || it.Relation != friendRelationNone {
			t.Fatalf("unexpected recommended item: %+v", it)
		}
		if strings.TrimSpace(it.DisplayName) == "" || it.Level < 1 {
			t.Fatalf("missing enriched fields: %+v", it)
		}
	}
}

func TestFriendVisitNPCGardenAndProtection(t *testing.T) {
	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 3)

	fixedNow := time.Unix(1750000000, 0)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	// Even a brand-new player with 0 real friends sees Chú Cuội at the start of friend_list.
	listRaw, err := FriendListRPC(ctxWithUser("u1"), nil, nil, mock, `{"filter":"friends"}`)
	if err != nil {
		t.Fatalf("FriendListRPC failed: %v", err)
	}
	var listResp FriendListResponse
	if err := json.Unmarshal([]byte(listRaw), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Friends) != 1 || !listResp.Friends[0].IsNPC || listResp.Friends[0].UserID != "npc_chu_cuoi" {
		t.Fatalf("expected NPC Chu Cuoi for newcomer, got %+v", listResp.Friends)
	}

	// NPC cannot be removed, blocked, or sent a friend request.
	if _, err := FriendRemoveRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi"}`); err == nil {
		t.Fatal("expected error removing NPC friend")
	}
	if _, err := FriendBlockRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi"}`); err == nil {
		t.Fatal("expected error blocking NPC friend")
	}
	if _, err := FriendSendRequestRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi"}`); err == nil {
		t.Fatal("expected error sending request to NPC friend")
	}

	// Visiting NPC garden succeeds and returns 3 cloud layers, pots/plants, decors, pets, and quota.
	rawGarden, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"npc_chu_cuoi"}`)
	if err != nil {
		t.Fatalf("FriendGetGardenRPC NPC failed: %v", err)
	}
	var resp FriendGetGardenResponse
	if err := json.Unmarshal([]byte(rawGarden), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Owner.IsNPC || resp.Owner.UserID != "npc_chu_cuoi" || resp.Owner.DisplayName != "Chú Cuội" {
		t.Fatalf("unexpected NPC owner: %+v", resp.Owner)
	}
	if resp.UnlockedCloudLayers != 3 {
		t.Fatalf("expected 3 unlocked cloud layers for NPC, got %d", resp.UnlockedCloudLayers)
	}
	if len(resp.Garden.Placements) == 0 || len(resp.Decor.Placements) == 0 || len(resp.Pets.Placements) == 0 {
		t.Fatalf("expected non-empty NPC garden/decor/pets, got pots=%d decor=%d pets=%d",
			len(resp.Garden.Placements), len(resp.Decor.Placements), len(resp.Pets.Placements))
	}

	hasNeedsWater := false
	hasDisease := false
	hasCoins := false
	for _, p := range resp.Garden.Placements {
		if p.Plant == nil {
			continue
		}
		if _, err := flowerDefinitionForSeed(p.Plant.SeedItemID); err != nil {
			t.Fatalf("NPC seed %q not in flower catalog: %v", p.Plant.SeedItemID, err)
		}
		if p.Plant.GrowthStartedAt == 0 {
			hasNeedsWater = true
		}
		if p.Plant.Disease != nil && p.Plant.Disease.Type != "" {
			hasDisease = true
		}
		if p.Plant.Coins != nil && p.Plant.Coins.Available > 0 {
			hasCoins = true
		}
	}
	if !hasNeedsWater || !hasDisease || !hasCoins {
		t.Fatalf("expected NPC garden to showcase needsWater=%v disease=%v coins=%v", hasNeedsWater, hasDisease, hasCoins)
	}
	if resp.InteractionQuota.WaterRemainingForFriend <= 0 || resp.InteractionQuota.CanSendGiftToday {
		t.Fatalf("unexpected NPC interaction quota: %+v", resp.InteractionQuota)
	}
}

func TestFriendVisitRealPlayerGardenAuthorizationAndSnapshot(t *testing.T) {
	mock := newFriendMockNakama()
	mock.addUser("u1", "alice", "Alice", true, 10)
	mock.addUser("u2", "bob", "Bob", true, 18)
	mock.addUser("u3", "stranger", "Stranger", false, 20)

	fixedNow := time.Unix(1750000000, 0)
	origNow := friendNowFn
	friendNowFn = func() time.Time { return fixedNow }
	t.Cleanup(func() { friendNowFn = origNow })

	// Populate u2's garden state in storage
	clRaw, _ := json.Marshal(PlayerCloudLayers{UnlockedCount: 2})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerCloudLayersKey)] = friendMockStorageRecord{value: string(clRaw), version: "v1"}

	gardenRaw, _ := json.Marshal(PlayerGarden{
		Placements: []SlotPlacement{
			{
				SlotID:    "0_0",
				PotItemID: "chaudong",
				Plant: &PotPlant{
					SeedItemID:       "seed_rose",
					PlantedAt:        fixedNow.Unix() - 1200,
					WateredAt:        fixedNow.Unix() - 1200,
					GrowthStartedAt:  fixedNow.Unix() - 1200,
					LastCalculatedAt: fixedNow.Unix() - 30,
					Health:           90,
					DiseaseOccurred:  true,
					Disease:          &PlantDisease{Type: "buom", Severity: 1, StartedAt: fixedNow.Unix() - 60},
					CoinBanked:       2,
					CoinAccrualAt:    fixedNow.Unix() - 600,
				},
			},
		},
	})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerGardenKey)] = friendMockStorageRecord{value: string(gardenRaw), version: "v1"}

	decorRaw, _ := json.Marshal(PlayerDecor{
		Placements: []DecorPlacement{{SlotID: "1_0", ItemID: "decor_chuong_gio"}},
	})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerDecorKey)] = friendMockStorageRecord{value: string(decorRaw), version: "v1"}

	petsRaw, _ := json.Marshal(PlayerPets{
		Placements: []PetPlacement{{LayerIndex: 0, ItemID: "pet_fox"}},
	})
	mock.storage[mock.sKey(playerStateCollection, "u2", playerPetsKey)] = friendMockStorageRecord{value: string(petsRaw), version: "v1"}

	// Self-visit rejected
	if _, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u1"}`); err == nil {
		t.Fatal("expected error visiting own garden")
	}

	// Non-friend visit rejected
	if _, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err == nil {
		t.Fatal("expected error visiting non-friend")
	}

	// Make u1 and u2 friends
	mock.setEdge("u1", "u2", nakamaFriendStateFriend)
	mock.setEdge("u2", "u1", nakamaFriendStateFriend)

	raw, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`)
	if err != nil {
		t.Fatalf("FriendGetGardenRPC real friend failed: %v", err)
	}
	var resp FriendGetGardenResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Owner.UserID != "u2" || resp.Owner.Level != 18 || resp.Owner.IsNPC {
		t.Fatalf("unexpected real friend owner: %+v", resp.Owner)
	}
	if resp.UnlockedCloudLayers != 2 {
		t.Fatalf("expected 2 unlocked cloud layers, got %d", resp.UnlockedCloudLayers)
	}
	if len(resp.Garden.Placements) != 1 || resp.Garden.Placements[0].Plant == nil {
		t.Fatalf("expected 1 planted slot, got %+v", resp.Garden.Placements)
	}
	// Existing disease damage advanced 2 ticks (30s / 15s * 4 = 8): 90 - 8 = 82.
	if resp.Garden.Placements[0].Plant.Health != 82 {
		t.Fatalf("expected read-only disease health 82, got %d", resp.Garden.Placements[0].Plant.Health)
	}
	if resp.Garden.Placements[0].Plant.Coins == nil || resp.Garden.Placements[0].Plant.Coins.Available < 2 {
		t.Fatalf("expected decorated coins >= 2, got %+v", resp.Garden.Placements[0].Plant.Coins)
	}
	if len(resp.Decor.Placements) != 1 || resp.Decor.Placements[0].ItemID != "decor_chuong_gio" {
		t.Fatalf("unexpected decor: %+v", resp.Decor.Placements)
	}
	if len(resp.Pets.Placements) != 1 || resp.Pets.Placements[0].ItemID != "pet_fox" {
		t.Fatalf("unexpected pets: %+v", resp.Pets.Placements)
	}
	// Visiting must NOT overwrite u2's persisted garden record.
	if mock.storage[mock.sKey(playerStateCollection, "u2", playerGardenKey)].version != "v1" {
		t.Fatal("friend_get_garden must be read-only and not mutate owner's garden storage")
	}

	// If u2 blocks u1, visiting is rejected.
	mock.setEdge("u2", "u1", nakamaFriendStateBlocked)
	mock.delEdge("u1", "u2")
	if _, err := FriendGetGardenRPC(ctxWithUser("u1"), nil, nil, mock, `{"targetUserId":"u2"}`); err == nil {
		t.Fatal("expected error visiting blocked user")
	}
}

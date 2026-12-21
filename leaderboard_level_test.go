package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type leaderboardWriteCall struct {
	id       string
	ownerID  string
	username string
	score    int64
	subscore int64
}

type stubLevelLeaderboardNakama struct {
	runtime.NakamaModule
	createdID       string
	createdAuth     bool
	createdSort     string
	createdOp       string
	createdReset    string
	createdRanks    bool
	writes          []leaderboardWriteCall
	records         []*api.LeaderboardRecord
	ownerRecords    []*api.LeaderboardRecord
	usersByID       map[string]*api.User
	storageByUser   map[string]map[string]string
	listErr         error
	listCallCount   int
	lastListLimit   int
	lastListOwners  []string
	afterWriteOwner *api.LeaderboardRecord
}

func (s *stubLevelLeaderboardNakama) LeaderboardCreate(
	_ context.Context,
	id string,
	authoritative bool,
	sortOrder, operator, resetSchedule string,
	_ map[string]interface{},
	enableRanks bool,
) error {
	s.createdID = id
	s.createdAuth = authoritative
	s.createdSort = sortOrder
	s.createdOp = operator
	s.createdReset = resetSchedule
	s.createdRanks = enableRanks
	return nil
}

func (s *stubLevelLeaderboardNakama) LeaderboardRecordWrite(
	_ context.Context,
	id, ownerID, username string,
	score, subscore int64,
	_ map[string]interface{},
	_ *int,
) (*api.LeaderboardRecord, error) {
	s.writes = append(s.writes, leaderboardWriteCall{
		id:       id,
		ownerID:  ownerID,
		username: username,
		score:    score,
		subscore: subscore,
	})
	rec := &api.LeaderboardRecord{
		LeaderboardId: id,
		OwnerId:       ownerID,
		Username:      wrapperspb.String(username),
		Score:         score,
		Subscore:      subscore,
		Rank:          int64(len(s.records) + 1),
	}
	if s.afterWriteOwner != nil {
		s.ownerRecords = []*api.LeaderboardRecord{s.afterWriteOwner}
	}
	return rec, nil
}

func (s *stubLevelLeaderboardNakama) LeaderboardRecordsList(
	_ context.Context,
	_ string,
	ownerIDs []string,
	limit int,
	_ string,
	_ int64,
) ([]*api.LeaderboardRecord, []*api.LeaderboardRecord, string, string, error) {
	s.listCallCount++
	s.lastListLimit = limit
	s.lastListOwners = ownerIDs
	if s.listErr != nil {
		return nil, nil, "", "", s.listErr
	}
	return s.records, s.ownerRecords, "", "", nil
}

func (s *stubLevelLeaderboardNakama) UsersGetId(_ context.Context, ids []string, _ []string) ([]*api.User, error) {
	out := make([]*api.User, 0, len(ids))
	for _, id := range ids {
		if u, ok := s.usersByID[id]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

func (s *stubLevelLeaderboardNakama) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	out := make([]*api.StorageObject, 0, len(reads))
	for _, r := range reads {
		if r == nil || s.storageByUser == nil {
			continue
		}
		keyMap, ok := s.storageByUser[r.UserID]
		if !ok {
			continue
		}
		val, ok := keyMap[r.Collection+"/"+r.Key]
		if !ok {
			continue
		}
		out = append(out, &api.StorageObject{
			Collection: r.Collection,
			Key:        r.Key,
			UserId:     r.UserID,
			Value:      val,
			Version:    "v1",
		})
	}
	return out, nil
}

func (s *stubLevelLeaderboardNakama) AccountGetId(_ context.Context, userID string) (*api.Account, error) {
	return &api.Account{
		User:   &api.User{Id: userID},
		Wallet: `{"coin":100,"gem":5}`,
	}, nil
}

func withTestFriendConfig(t *testing.T, cfg FriendConfig) {
	t.Helper()
	masterDataMu.Lock()
	prev := activeFriendConfig
	activeFriendConfig = cfg
	masterDataMu.Unlock()
	t.Cleanup(func() {
		masterDataMu.Lock()
		activeFriendConfig = prev
		masterDataMu.Unlock()
	})
}

func TestBootstrapLevelLeaderboardCreatesAndBackfillsExcludingNPCAndSystem(t *testing.T) {
	oldQueryFn := levelLeaderboardBackfillQueryFn
	t.Cleanup(func() { levelLeaderboardBackfillQueryFn = oldQueryFn })

	withTestFriendConfig(t, FriendConfig{
		NPCFriends: []NPCFriendDefinition{
			{NPCID: "npc_cuoi", DisplayName: "Chú Cuội", Enabled: true},
		},
	})

	levelLeaderboardBackfillQueryFn = func(_ context.Context, _ *sql.DB) ([]levelLeaderboardBackfillRow, error) {
		return []levelLeaderboardBackfillRow{
			{UserID: "u1", Username: "alice", Level: 12, Exp: 340},
			{UserID: "npc_cuoi", Username: "npc_cuoi", Level: 99, Exp: 999},
			{UserID: nakamaSystemUserID, Username: "system", Level: 50, Exp: 0},
			{UserID: "u2", Username: "bob", Level: 0, Exp: -5},
		}, nil
	}

	nk := &stubLevelLeaderboardNakama{}
	if err := bootstrapLevelLeaderboard(context.Background(), nil, &sql.DB{}, nk); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if nk.createdID != levelLeaderboardID || !nk.createdAuth || nk.createdSort != "desc" || nk.createdOp != "best" || nk.createdReset != "" || !nk.createdRanks {
		t.Fatalf("unexpected LeaderboardCreate args: id=%q auth=%v sort=%q op=%q reset=%q ranks=%v",
			nk.createdID, nk.createdAuth, nk.createdSort, nk.createdOp, nk.createdReset, nk.createdRanks)
	}

	if len(nk.writes) != 2 {
		t.Fatalf("expected 2 backfilled writes (excluding NPC & system), got %d: %+v", len(nk.writes), nk.writes)
	}
	if nk.writes[0].ownerID != "u1" || nk.writes[0].score != 12 || nk.writes[0].subscore != 340 {
		t.Fatalf("unexpected first write: %+v", nk.writes[0])
	}
	if nk.writes[1].ownerID != "u2" || nk.writes[1].score != 1 || nk.writes[1].subscore != 0 {
		t.Fatalf("expected normalized level=1 exp=0 for second write, got %+v", nk.writes[1])
	}
}

func TestSyncPlayerLevelLeaderboardSkipsNPCAndSystem(t *testing.T) {
	withTestFriendConfig(t, FriendConfig{
		NPCFriends: []NPCFriendDefinition{
			{NPCID: "npc_cuoi", DisplayName: "Chú Cuội", Enabled: true},
		},
	})

	nk := &stubLevelLeaderboardNakama{}
	syncPlayerLevelLeaderboard(context.Background(), nil, nk, "npc_cuoi", "npc", PlayerResources{Level: 50, Exp: 10})
	syncPlayerLevelLeaderboard(context.Background(), nil, nk, nakamaSystemUserID, "sys", PlayerResources{Level: 50, Exp: 10})
	syncPlayerLevelLeaderboard(context.Background(), nil, nk, "u1", "alice", PlayerResources{Level: 7, Exp: 120})

	if len(nk.writes) != 1 {
		t.Fatalf("expected only 1 write, got %d", len(nk.writes))
	}
	if nk.writes[0].ownerID != "u1" || nk.writes[0].score != 7 || nk.writes[0].subscore != 120 {
		t.Fatalf("unexpected write: %+v", nk.writes[0])
	}
}

func TestGetLevelLeaderboardRPCPaginationEnrichmentAndMyEntryOutsideTop100(t *testing.T) {
	withTestFriendConfig(t, FriendConfig{
		NPCFriends: []NPCFriendDefinition{
			{NPCID: "npc_cuoi", DisplayName: "Chú Cuội", Enabled: true},
		},
	})

	records := make([]*api.LeaderboardRecord, 0, 12)
	users := make(map[string]*api.User, 13)
	storage := make(map[string]map[string]string, 13)

	for i := 1; i <= 12; i++ {
		uid := fmt.Sprintf("user-%02d", i)
		records = append(records, &api.LeaderboardRecord{
			OwnerId:  uid,
			Username: wrapperspb.String(fmt.Sprintf("user_%02d", i)),
			Score:    int64(100 - i),
			Subscore: int64(i * 10),
			Rank:     int64(i),
		})
		users[uid] = &api.User{
			Id:          uid,
			Username:    fmt.Sprintf("user_%02d", i),
			DisplayName: fmt.Sprintf("Người chơi %02d", i),
			AvatarUrl:   fmt.Sprintf("https://cdn.example/%02d.png", i),
		}
		storage[uid] = map[string]string{
			"player_social/profile": fmt.Sprintf(`{"avatarId":"avatar_%02d","friendCode":"ABCD12%02d"}`, i, i),
		}
	}

	callerID := "user-135"
	users[callerID] = &api.User{
		Id:          callerID,
		Username:    "me_user",
		DisplayName: "Bản Thân",
	}
	storage[callerID] = map[string]string{
		"player_social/profile": `{"avatarId":"pet_shiba","friendCode":"ME123456"}`,
	}

	nk := &stubLevelLeaderboardNakama{
		records: records,
		ownerRecords: []*api.LeaderboardRecord{{
			OwnerId:  callerID,
			Username: wrapperspb.String("me_user"),
			Score:    5,
			Subscore: 25,
			Rank:     135,
		}},
		usersByID:     users,
		storageByUser: storage,
	}

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, callerID)
	raw, err := GetLevelLeaderboardRPC(ctx, nil, nil, nk, `{"page":2,"pageSize":10}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var resp GetLevelLeaderboardResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.LeaderboardID != levelLeaderboardID {
		t.Fatalf("unexpected leaderboardId: %q", resp.LeaderboardID)
	}
	if resp.CurrentPage != 2 || resp.TotalPages != 2 || resp.TotalEntries != 12 {
		t.Fatalf("unexpected pagination: page=%d totalPages=%d totalEntries=%d",
			resp.CurrentPage, resp.TotalPages, resp.TotalEntries)
	}
	if len(resp.Entries) != 2 {
		t.Fatalf("expected 2 entries on page 2, got %d", len(resp.Entries))
	}
	if resp.Entries[0].Rank != 11 || resp.Entries[0].UserID != "user-11" || resp.Entries[0].DisplayName != "Người chơi 11" || resp.Entries[0].AvatarID != "avatar_11" {
		t.Fatalf("unexpected entry[0]: %+v", resp.Entries[0])
	}
	if resp.MyEntry == nil || resp.MyEntry.Rank != 135 || !resp.MyEntry.IsCurrentPlayer || resp.MyEntry.Level != 5 || resp.MyEntry.Exp != 25 || resp.MyEntry.AvatarID != "pet_shiba" {
		t.Fatalf("unexpected myEntry: %+v", resp.MyEntry)
	}

	// Out-of-range page clamps to TotalPages.
	rawClamped, err := GetLevelLeaderboardRPC(ctx, nil, nil, nk, `{"page":99,"pageSize":10}`)
	if err != nil {
		t.Fatalf("unexpected error on clamped page: %v", err)
	}
	var clamped GetLevelLeaderboardResponse
	if err := json.Unmarshal([]byte(rawClamped), &clamped); err != nil {
		t.Fatalf("unmarshal clamped: %v", err)
	}
	if clamped.CurrentPage != 2 {
		t.Fatalf("expected clamped currentPage=2, got %d", clamped.CurrentPage)
	}
}

func TestGetLevelLeaderboardRPCLazySyncsMissingCaller(t *testing.T) {
	callerID := "legacy-user"
	nk := &stubLevelLeaderboardNakama{
		records: []*api.LeaderboardRecord{},
		afterWriteOwner: &api.LeaderboardRecord{
			OwnerId:  callerID,
			Username: wrapperspb.String("legacy"),
			Score:    9,
			Subscore: 42,
			Rank:     1,
		},
		usersByID: map[string]*api.User{
			callerID: {Id: callerID, Username: "legacy", DisplayName: "Legacy"},
		},
		storageByUser: map[string]map[string]string{
			callerID: {
				"player_state/resources": `{"level":9,"exp":42,"unlockedCloudLayers":1,"walletMigrated":true}`,
			},
		},
	}

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, callerID)
	raw, err := GetLevelLeaderboardRPC(ctx, nil, nil, nk, `{}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(nk.writes) != 1 || nk.writes[0].ownerID != callerID || nk.writes[0].score != 9 || nk.writes[0].subscore != 42 {
		t.Fatalf("expected lazy sync write (lv=9 exp=42), got %+v", nk.writes)
	}
	if nk.listCallCount != 2 {
		t.Fatalf("expected 2 list calls after lazy sync, got %d", nk.listCallCount)
	}

	var resp GetLevelLeaderboardResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.MyEntry == nil || resp.MyEntry.Rank != 1 || resp.MyEntry.Level != 9 || resp.MyEntry.Exp != 42 {
		t.Fatalf("unexpected myEntry after lazy sync: %+v", resp.MyEntry)
	}
}

func TestGetLevelLeaderboardRPCErrors(t *testing.T) {
	nk := &stubLevelLeaderboardNakama{}
	if _, err := GetLevelLeaderboardRPC(context.Background(), nil, nil, nk, `{}`); err == nil {
		t.Fatal("expected unauthorized error")
	}

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "u1")
	if _, err := GetLevelLeaderboardRPC(ctx, nil, nil, nk, `{bad`); err == nil {
		t.Fatal("expected invalid json error")
	}

	nk.listErr = errors.New("boom")
	if _, err := GetLevelLeaderboardRPC(ctx, nil, nil, nk, `{}`); err == nil {
		t.Fatal("expected list failure error")
	}
}

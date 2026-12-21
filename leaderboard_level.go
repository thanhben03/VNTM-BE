package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	levelLeaderboardID              = "level_global"
	levelLeaderboardSortOrder       = "desc"
	levelLeaderboardOperator        = "best"
	levelLeaderboardResetSchedule   = ""
	levelLeaderboardTopLimit        = 100
	levelLeaderboardDefaultPageSize = 10
	levelLeaderboardMaxPageSize     = 50
)

type levelLeaderboardBackfillRow struct {
	UserID   string
	Username string
	Level    int
	Exp      int
}

// Function hook for unit tests.
var levelLeaderboardBackfillQueryFn = queryLevelLeaderboardBackfillSQL

type GetLevelLeaderboardRequest struct {
	Page     int `json:"page"`
	PageSize int `json:"pageSize"`
}

type LeaderboardEntryDTO struct {
	Rank            int    `json:"rank"`
	UserID          string `json:"userId"`
	Username        string `json:"username"`
	DisplayName     string `json:"displayName"`
	AvatarID        string `json:"avatarId"`
	AvatarURL       string `json:"avatarUrl"`
	Level           int    `json:"level"`
	Exp             int    `json:"exp"`
	Score           int64  `json:"score"`
	Subscore        int64  `json:"subscore"`
	IsCurrentPlayer bool   `json:"isCurrentPlayer"`
}

type GetLevelLeaderboardResponse struct {
	LeaderboardID string                `json:"leaderboardId"`
	CurrentPage   int                   `json:"currentPage"`
	TotalPages    int                   `json:"totalPages"`
	TotalEntries  int                   `json:"totalEntries"`
	Entries       []LeaderboardEntryDTO `json:"entries"`
	MyEntry       *LeaderboardEntryDTO  `json:"myEntry,omitempty"`
}

func bootstrapLevelLeaderboard(
	ctx context.Context,
	logger runtime.Logger,
	db *sql.DB,
	nk runtime.NakamaModule,
) error {
	if nk == nil {
		return nil
	}

	metadata := map[string]interface{}{
		"type":  "level",
		"title": "Bảng xếp hạng cấp độ",
	}
	if err := nk.LeaderboardCreate(
		ctx,
		levelLeaderboardID,
		true,
		levelLeaderboardSortOrder,
		levelLeaderboardOperator,
		levelLeaderboardResetSchedule,
		metadata,
		true,
	); err != nil {
		return err
	}

	backfillLevelLeaderboard(ctx, logger, db, nk)
	return nil
}

func queryLevelLeaderboardBackfillSQL(ctx context.Context, db *sql.DB) ([]levelLeaderboardBackfillRow, error) {
	if db == nil {
		return nil, nil
	}

	const q = `
		SELECT u.id::text,
		       COALESCE(u.username, ''),
		       CASE
		           WHEN (s.value->>'level') ~ '^[0-9]+$' THEN GREATEST((s.value->>'level')::int, 1)
		           ELSE 1
		       END AS player_level,
		       CASE
		           WHEN (s.value->>'exp') ~ '^[0-9]+$' THEN GREATEST((s.value->>'exp')::int, 0)
		           ELSE 0
		       END AS player_exp
		FROM users u
		LEFT JOIN storage s
		  ON s.user_id = u.id
		 AND s.collection = 'player_state'
		 AND s.key = 'resources'
		WHERE u.id <> $1::uuid
		ORDER BY player_level DESC, player_exp DESC, u.update_time DESC`

	rows, err := db.QueryContext(ctx, q, nakamaSystemUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []levelLeaderboardBackfillRow
	for rows.Next() {
		var r levelLeaderboardBackfillRow
		if err := rows.Scan(&r.UserID, &r.Username, &r.Level, &r.Exp); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func backfillLevelLeaderboard(
	ctx context.Context,
	logger runtime.Logger,
	db *sql.DB,
	nk runtime.NakamaModule,
) {
	if db == nil || nk == nil {
		return
	}

	rows, err := levelLeaderboardBackfillQueryFn(ctx, db)
	if err != nil {
		if logger != nil {
			logger.Warn("backfill level leaderboard query failed: %v", err)
		}
		return
	}

	synced := 0
	for _, r := range rows {
		uid := strings.TrimSpace(r.UserID)
		if uid == "" || uid == nakamaSystemUserID || isNPCFriendID(uid) {
			continue
		}
		res := normalizePlayerResources(PlayerResources{
			Level: r.Level,
			Exp:   r.Exp,
		})
		if _, err := nk.LeaderboardRecordWrite(ctx, levelLeaderboardID, uid, r.Username, int64(res.Level), int64(res.Exp), nil, nil); err != nil {
			if logger != nil {
				logger.Warn("backfill level leaderboard write failed for user %s: %v", uid, err)
			}
			continue
		}
		synced++
	}

	if logger != nil {
		logger.Info("Level leaderboard %q initialized; backfilled %d players", levelLeaderboardID, synced)
	}
}

// syncPlayerLevelLeaderboard writes (level, exp) to the authoritative level leaderboard.
// Errors are logged as warnings so gameplay RPCs do not fail if leaderboard sync hiccups.
func syncPlayerLevelLeaderboard(
	ctx context.Context,
	logger runtime.Logger,
	nk runtime.NakamaModule,
	userID string,
	username string,
	resources PlayerResources,
) {
	uid := strings.TrimSpace(userID)
	if nk == nil || uid == "" || uid == nakamaSystemUserID || isNPCFriendID(uid) {
		return
	}

	normalized := normalizePlayerResources(resources)
	if username == "" {
		if ctxUsername, ok := ctx.Value(runtime.RUNTIME_CTX_USERNAME).(string); ok {
			username = strings.TrimSpace(ctxUsername)
		}
	}

	if _, err := nk.LeaderboardRecordWrite(
		ctx,
		levelLeaderboardID,
		uid,
		username,
		int64(normalized.Level),
		int64(normalized.Exp),
		nil,
		nil,
	); err != nil {
		if logger != nil {
			logger.Warn("sync level leaderboard failed for user %s (lv=%d exp=%d): %v",
				uid, normalized.Level, normalized.Exp, err)
		}
	}
}

func normalizeLevelLeaderboardRequest(req GetLevelLeaderboardRequest) (page int, pageSize int) {
	page = req.Page
	if page < 1 {
		page = 1
	}

	pageSize = req.PageSize
	if pageSize < 1 {
		pageSize = levelLeaderboardDefaultPageSize
	}
	if pageSize > levelLeaderboardMaxPageSize {
		pageSize = levelLeaderboardMaxPageSize
	}
	return page, pageSize
}

func filterEligibleLeaderboardRecords(records []*api.LeaderboardRecord) []*api.LeaderboardRecord {
	if len(records) == 0 {
		return nil
	}
	out := make([]*api.LeaderboardRecord, 0, len(records))
	for _, rec := range records {
		if rec == nil {
			continue
		}
		uid := strings.TrimSpace(rec.GetOwnerId())
		if uid == "" || uid == nakamaSystemUserID || isNPCFriendID(uid) {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func findLeaderboardRecordByOwner(records []*api.LeaderboardRecord, ownerID string) *api.LeaderboardRecord {
	for _, rec := range records {
		if rec != nil && strings.TrimSpace(rec.GetOwnerId()) == ownerID {
			return rec
		}
	}
	return nil
}

func GetLevelLeaderboardRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req GetLevelLeaderboardRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return "", runtime.NewError("invalid json payload", 3)
		}
	}

	requestedPage, pageSize := normalizeLevelLeaderboardRequest(req)

	records, ownerRecords, _, _, err := nk.LeaderboardRecordsList(
		ctx,
		levelLeaderboardID,
		[]string{callerID},
		levelLeaderboardTopLimit,
		"",
		0,
	)
	if err != nil {
		if logger != nil {
			logger.Error("get_level_leaderboard list failed: %v", err)
		}
		return "", runtime.NewError("Không thể tải bảng xếp hạng", 13)
	}

	// Lazy-sync caller if they don't have a leaderboard record yet (e.g., created before leaderboard existed).
	myRecord := findLeaderboardRecordByOwner(ownerRecords, callerID)
	if myRecord == nil && !isNPCFriendID(callerID) && callerID != nakamaSystemUserID {
		callerRes, _, resErr := readPlayerResources(ctx, nk, callerID)
		if resErr == nil {
			syncPlayerLevelLeaderboard(ctx, logger, nk, callerID, "", callerRes)
			if r2, o2, _, _, err2 := nk.LeaderboardRecordsList(ctx, levelLeaderboardID, []string{callerID}, levelLeaderboardTopLimit, "", 0); err2 == nil {
				records = r2
				ownerRecords = o2
				myRecord = findLeaderboardRecordByOwner(ownerRecords, callerID)
			}
		}
	}

	eligible := filterEligibleLeaderboardRecords(records)
	if len(eligible) > levelLeaderboardTopLimit {
		eligible = eligible[:levelLeaderboardTopLimit]
	}

	totalEntries := len(eligible)
	totalPages := 1
	if totalEntries > 0 {
		totalPages = int(math.Ceil(float64(totalEntries) / float64(pageSize)))
	}
	currentPage := requestedPage
	if currentPage > totalPages {
		currentPage = totalPages
	}

	startIdx := (currentPage - 1) * pageSize
	if startIdx < 0 {
		startIdx = 0
	}
	if startIdx > totalEntries {
		startIdx = totalEntries
	}
	endIdx := startIdx + pageSize
	if endIdx > totalEntries {
		endIdx = totalEntries
	}
	pageRecords := eligible[startIdx:endIdx]

	// Collect unique user IDs needed for live profile enrichment (only page entries + caller).
	userIDs := make([]string, 0, len(pageRecords)+1)
	seen := make(map[string]bool, len(pageRecords)+1)
	for _, rec := range pageRecords {
		uid := strings.TrimSpace(rec.GetOwnerId())
		if uid != "" && !seen[uid] {
			seen[uid] = true
			userIDs = append(userIDs, uid)
		}
	}
	if myRecord != nil {
		uid := strings.TrimSpace(myRecord.GetOwnerId())
		if uid != "" && !seen[uid] {
			seen[uid] = true
			userIDs = append(userIDs, uid)
		}
	}

	usersByID := make(map[string]*api.User, len(userIDs))
	socialsByID := make(map[string]PlayerSocialProfile, len(userIDs))
	if len(userIDs) > 0 {
		if users, userErr := nk.UsersGetId(ctx, userIDs, nil); userErr != nil {
			if logger != nil {
				logger.Warn("get_level_leaderboard UsersGetId failed: %v", userErr)
			}
		} else {
			for _, u := range users {
				if u != nil && u.GetId() != "" {
					usersByID[u.GetId()] = u
				}
			}
		}

		if _, socials, socialErr := batchReadPlayerLevelsAndSocial(ctx, nk, userIDs); socialErr != nil {
			if logger != nil {
				logger.Warn("get_level_leaderboard social read failed: %v", socialErr)
			}
		} else {
			socialsByID = socials
		}
	}

	entries := make([]LeaderboardEntryDTO, 0, len(pageRecords))
	for i, rec := range pageRecords {
		fallbackRank := startIdx + i + 1
		entries = append(entries, buildLeaderboardEntryDTO(rec, fallbackRank, callerID, usersByID, socialsByID))
	}

	var myEntry *LeaderboardEntryDTO
	if myRecord != nil {
		dto := buildLeaderboardEntryDTO(myRecord, int(myRecord.GetRank()), callerID, usersByID, socialsByID)
		myEntry = &dto
	}

	raw, err := json.Marshal(GetLevelLeaderboardResponse{
		LeaderboardID: levelLeaderboardID,
		CurrentPage:   currentPage,
		TotalPages:    totalPages,
		TotalEntries:  totalEntries,
		Entries:       entries,
		MyEntry:       myEntry,
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func buildLeaderboardEntryDTO(
	rec *api.LeaderboardRecord,
	fallbackRank int,
	callerID string,
	usersByID map[string]*api.User,
	socialsByID map[string]PlayerSocialProfile,
) LeaderboardEntryDTO {
	uid := strings.TrimSpace(rec.GetOwnerId())
	username := ""
	if rec.GetUsername() != nil {
		username = strings.TrimSpace(rec.GetUsername().GetValue())
	}
	displayName := ""
	avatarURL := ""
	if u, ok := usersByID[uid]; ok && u != nil {
		if strings.TrimSpace(u.GetUsername()) != "" {
			username = strings.TrimSpace(u.GetUsername())
		}
		displayName = strings.TrimSpace(u.GetDisplayName())
		avatarURL = strings.TrimSpace(u.GetAvatarUrl())
	}

	avatarID := ""
	if social, ok := socialsByID[uid]; ok {
		avatarID = strings.TrimSpace(social.AvatarID)
	}
	if avatarID == "" {
		avatarID = avatarURL
	}
	if avatarID == "" {
		avatarID = defaultPlayerAvatarID
	}

	rank := int(rec.GetRank())
	if rank < 1 {
		rank = fallbackRank
	}

	score := rec.GetScore()
	if score < 1 {
		score = 1
	}
	subscore := rec.GetSubscore()
	if subscore < 0 {
		subscore = 0
	}

	return LeaderboardEntryDTO{
		Rank:            rank,
		UserID:          uid,
		Username:        username,
		DisplayName:     resolveDisplayName(displayName, username),
		AvatarID:        avatarID,
		AvatarURL:       avatarURL,
		Level:           int(score),
		Exp:             int(subscore),
		Score:           score,
		Subscore:        subscore,
		IsCurrentPlayer: uid == callerID,
	}
}

package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"math/big"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	nakamaSystemUserID = "00000000-0000-0000-0000-000000000000"
	minSearchQueryLen  = 2
	maxSearchQueryLen  = 64
)

type FriendSearchRequest struct {
	Query string `json:"query"`
}

type FriendSearchResponse struct {
	Items []FriendSummaryDTO `json:"items"`
}

type FriendRecommendRequest struct {
	Limit int `json:"limit"`
}

type FriendRecommendResponse struct {
	Items []FriendSummaryDTO `json:"items"`
}

type friendUserCandidate struct {
	UserID      string
	Username    string
	DisplayName string
	AvatarURL   string
	Level       int
	UpdatedUnix int64
}

var friendSearchUsersFn = queryUsersByPatternSQL
var friendRecommendCandidatesFn = queryRecommendCandidatesSQL

func escapeSQLLikePattern(input string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	)
	return "%" + r.Replace(input) + "%"
}

func queryUsersByPatternSQL(
	ctx context.Context,
	db *sql.DB,
	callerID string,
	rawQuery string,
	limit int,
) ([]friendUserCandidate, error) {
	if db == nil {
		return nil, nil
	}
	pattern := escapeSQLLikePattern(rawQuery)
	const q = `
		SELECT u.id::text,
		       COALESCE(u.username, ''),
		       COALESCE(u.display_name, ''),
		       COALESCE(u.avatar_url, ''),
		       EXTRACT(EPOCH FROM u.update_time)::bigint
		FROM users u
		WHERE u.id <> $1::uuid
		  AND u.id <> $2::uuid
		  AND (u.username ILIKE $3 ESCAPE '\' OR COALESCE(u.display_name, '') ILIKE $3 ESCAPE '\')
		  AND NOT EXISTS (
		      SELECT 1 FROM user_edge ue
		      WHERE (ue.source_id = $1::uuid AND ue.destination_id = u.id AND ue.state = 3)
		         OR (ue.source_id = u.id AND ue.destination_id = $1::uuid AND ue.state = 3)
		  )
		ORDER BY u.update_time DESC
		LIMIT $4`

	rows, err := db.QueryContext(ctx, q, callerID, nakamaSystemUserID, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []friendUserCandidate
	for rows.Next() {
		var c friendUserCandidate
		if err := rows.Scan(&c.UserID, &c.Username, &c.DisplayName, &c.AvatarURL, &c.UpdatedUnix); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func queryRecommendCandidatesSQL(
	ctx context.Context,
	db *sql.DB,
	callerID string,
	callerLevel int,
	poolSize int,
) ([]friendUserCandidate, error) {
	if db == nil {
		return nil, nil
	}
	const q = `
		SELECT u.id::text,
		       COALESCE(u.username, ''),
		       COALESCE(u.display_name, ''),
		       COALESCE(u.avatar_url, ''),
		       CASE
		           WHEN (s.value->>'level') ~ '^[0-9]+$' THEN GREATEST((s.value->>'level')::int, 1)
		           ELSE 1
		       END AS player_level,
		       EXTRACT(EPOCH FROM u.update_time)::bigint
		FROM users u
		LEFT JOIN storage s
		  ON s.user_id = u.id
		 AND s.collection = 'player_state'
		 AND s.key = 'resources'
		WHERE u.id <> $1::uuid
		  AND u.id <> $2::uuid
		  AND NOT EXISTS (
		      SELECT 1 FROM user_edge ue
		      WHERE (ue.source_id = $1::uuid AND ue.destination_id = u.id)
		         OR (ue.source_id = u.id AND ue.destination_id = $1::uuid AND ue.state = 3)
		  )
		ORDER BY ABS(
		             CASE
		                 WHEN (s.value->>'level') ~ '^[0-9]+$' THEN GREATEST((s.value->>'level')::int, 1)
		                 ELSE 1
		             END - $3
		         ) ASC,
		         u.update_time DESC
		LIMIT $4`

	rows, err := db.QueryContext(ctx, q, callerID, nakamaSystemUserID, callerLevel, poolSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []friendUserCandidate
	for rows.Next() {
		var c friendUserCandidate
		if err := rows.Scan(&c.UserID, &c.Username, &c.DisplayName, &c.AvatarURL, &c.Level, &c.UpdatedUnix); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func shuffleFriendCandidates(items []friendUserCandidate) {
	for i := len(items) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return
		}
		j := int(n.Int64())
		items[i], items[j] = items[j], items[i]
	}
}

func buildRelationMapForCaller(ctx context.Context, nk runtime.NakamaModule, callerID string) (map[string]string, error) {
	edges, err := listAllFriendsForUser(ctx, nk, callerID, nil)
	if err != nil {
		return nil, err
	}
	relMap := make(map[string]string, len(edges))
	for _, f := range edges {
		if f == nil || f.GetUser() == nil || f.GetState() == nil {
			continue
		}
		relMap[f.GetUser().GetId()] = friendRelationFromState(f.GetState().GetValue())
	}
	return relMap, nil
}

func FriendSearchRPC(
	ctx context.Context,
	logger runtime.Logger,
	db *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req FriendSearchRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	query := strings.TrimSpace(req.Query)
	if len(query) < minSearchQueryLen || len(query) > maxSearchQueryLen {
		return "", runtime.NewError("search query must be between 2 and 64 characters", 3)
	}

	cfg := getFriendConfig()
	limit := cfg.SearchLimit
	if limit < 1 {
		limit = 20
	}

	candidates := make([]friendUserCandidate, 0, limit)
	seen := make(map[string]bool, limit)

	// 1) Exact Friend Code match takes priority.
	if codeUserID, ok, lookupErr := lookupUserIDByFriendCode(ctx, nk, query); lookupErr != nil {
		if logger != nil {
			logger.Warn("friend_search code lookup failed: %v", lookupErr)
		}
	} else if ok && codeUserID != callerID {
		blocked, blkErr := isBlockedBetween(ctx, nk, callerID, codeUserID)
		if blkErr == nil && !blocked {
			users, userErr := nk.UsersGetId(ctx, []string{codeUserID}, nil)
			if userErr == nil && len(users) > 0 && users[0] != nil {
				u := users[0]
				var updatedUnix int64
				if u.GetUpdateTime() != nil {
					updatedUnix = u.GetUpdateTime().AsTime().Unix()
				}
				candidates = append(candidates, friendUserCandidate{
					UserID:      u.GetId(),
					Username:    u.GetUsername(),
					DisplayName: u.GetDisplayName(),
					AvatarURL:   u.GetAvatarUrl(),
					UpdatedUnix: updatedUnix,
				})
				seen[u.GetId()] = true
			}
		}
	}

	// 2) Username / DisplayName match via SQL.
	sqlCandidates, err := friendSearchUsersFn(ctx, db, callerID, query, limit)
	if err != nil {
		if logger != nil {
			logger.Error("friend_search sql failed: %v", err)
		}
		return "", runtime.NewError("failed to search players", 13)
	}
	for _, c := range sqlCandidates {
		if c.UserID == "" || c.UserID == callerID || seen[c.UserID] {
			continue
		}
		if len(candidates) >= limit {
			break
		}
		seen[c.UserID] = true
		candidates = append(candidates, c)
	}

	if len(candidates) == 0 {
		raw, err := json.Marshal(FriendSearchResponse{Items: []FriendSummaryDTO{}})
		return string(raw), err
	}

	relMap, err := buildRelationMapForCaller(ctx, nk, callerID)
	if err != nil {
		return "", runtime.NewError("failed to inspect friend relations", 13)
	}

	userIDs := make([]string, 0, len(candidates))
	for _, c := range candidates {
		userIDs = append(userIDs, c.UserID)
	}
	levels, socials, err := batchReadPlayerLevelsAndSocial(ctx, nk, userIDs)
	if err != nil {
		return "", runtime.NewError("failed to enrich search results", 13)
	}

	items := make([]FriendSummaryDTO, 0, len(candidates))
	for _, c := range candidates {
		rel := relMap[c.UserID]
		if rel == friendRelationBlocked {
			continue
		}
		if rel == "" {
			rel = friendRelationNone
		}
		social := socials[c.UserID]
		avatarID := strings.TrimSpace(social.AvatarID)
		if avatarID == "" {
			avatarID = strings.TrimSpace(c.AvatarURL)
		}
		if avatarID == "" {
			avatarID = defaultPlayerAvatarID
		}
		lastActive := social.LastActiveAt
		if lastActive <= 0 {
			lastActive = c.UpdatedUnix
		}
		lvl := levels[c.UserID]
		if lvl < 1 {
			lvl = 1
		}
		items = append(items, FriendSummaryDTO{
			UserID:           c.UserID,
			Username:         c.Username,
			DisplayName:      resolveDisplayName(c.DisplayName, c.Username),
			AvatarID:         avatarID,
			FriendCode:       social.FriendCode,
			Level:            lvl,
			Online:           false,
			LastActiveAt:     lastActive,
			Relation:         rel,
			IsNPC:            false,
			FriendshipLevel:  1,
			FriendshipPoints: 0,
			CanSendGiftToday: false,
		})
	}

	raw, err := json.Marshal(FriendSearchResponse{Items: items})
	return string(raw), err
}

func FriendGetRecommendationsRPC(
	ctx context.Context,
	logger runtime.Logger,
	db *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req FriendRecommendRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return "", runtime.NewError("invalid json payload", 3)
		}
	}

	cfg := getFriendConfig()
	limit := req.Limit
	if limit < 1 || limit > cfg.RecommendLimit {
		limit = cfg.RecommendLimit
	}
	if limit < 1 {
		limit = 15
	}

	callerLevels, _, err := batchReadPlayerLevelsAndSocial(ctx, nk, []string{callerID})
	if err != nil {
		return "", runtime.NewError("failed to read player level", 13)
	}
	myLevel := callerLevels[callerID]
	if myLevel < 1 {
		myLevel = 1
	}

	poolSize := limit * 3
	if poolSize < 50 {
		poolSize = 50
	}
	candidates, err := friendRecommendCandidatesFn(ctx, db, callerID, myLevel, poolSize)
	if err != nil {
		if logger != nil {
			logger.Error("friend_get_recommendations sql failed: %v", err)
		}
		return "", runtime.NewError("failed to load recommendations", 13)
	}
	if len(candidates) == 0 {
		raw, err := json.Marshal(FriendRecommendResponse{Items: []FriendSummaryDTO{}})
		return string(raw), err
	}

	// Filter defensively against existing edges (also helps unit tests with stubbed SQL).
	relMap, err := buildRelationMapForCaller(ctx, nk, callerID)
	if err != nil {
		return "", runtime.NewError("failed to inspect friend relations", 13)
	}
	filtered := make([]friendUserCandidate, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		if c.UserID == "" || c.UserID == callerID || seen[c.UserID] {
			continue
		}
		if _, hasEdge := relMap[c.UserID]; hasEdge {
			continue
		}
		seen[c.UserID] = true
		filtered = append(filtered, c)
	}
	if len(filtered) == 0 {
		raw, err := json.Marshal(FriendRecommendResponse{Items: []FriendSummaryDTO{}})
		return string(raw), err
	}

	shuffleFriendCandidates(filtered)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}

	userIDs := make([]string, 0, len(filtered))
	for _, c := range filtered {
		userIDs = append(userIDs, c.UserID)
	}
	levels, socials, err := batchReadPlayerLevelsAndSocial(ctx, nk, userIDs)
	if err != nil {
		return "", runtime.NewError("failed to enrich recommendations", 13)
	}

	items := make([]FriendSummaryDTO, 0, len(filtered))
	for _, c := range filtered {
		social := socials[c.UserID]
		avatarID := strings.TrimSpace(social.AvatarID)
		if avatarID == "" {
			avatarID = strings.TrimSpace(c.AvatarURL)
		}
		if avatarID == "" {
			avatarID = defaultPlayerAvatarID
		}
		lastActive := social.LastActiveAt
		if lastActive <= 0 {
			lastActive = c.UpdatedUnix
		}
		lvl := levels[c.UserID]
		if lvl < 1 {
			lvl = c.Level
		}
		if lvl < 1 {
			lvl = 1
		}
		items = append(items, FriendSummaryDTO{
			UserID:           c.UserID,
			Username:         c.Username,
			DisplayName:      resolveDisplayName(c.DisplayName, c.Username),
			AvatarID:         avatarID,
			FriendCode:       social.FriendCode,
			Level:            lvl,
			Online:           false,
			LastActiveAt:     lastActive,
			Relation:         friendRelationNone,
			IsNPC:            false,
			FriendshipLevel:  1,
			FriendshipPoints: 0,
			CanSendGiftToday: false,
		})
	}

	raw, err := json.Marshal(FriendRecommendResponse{Items: items})
	return string(raw), err
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	nakamaFriendStateFriend         = 0
	nakamaFriendStateInviteSent     = 1
	nakamaFriendStateInviteReceived = 2
	nakamaFriendStateBlocked        = 3

	friendRelationNone           = "none"
	friendRelationFriend         = "friend"
	friendRelationInviteSent     = "invite_sent"
	friendRelationInviteReceived = "invite_received"
	friendRelationBlocked        = "blocked"
)

type FriendSummaryDTO struct {
	UserID           string `json:"userId"`
	Username         string `json:"username"`
	DisplayName      string `json:"displayName"`
	AvatarID         string `json:"avatarId"`
	FriendCode       string `json:"friendCode"`
	Level            int    `json:"level"`
	Online           bool   `json:"online"`
	LastActiveAt     int64  `json:"lastActiveAt"`
	Relation         string `json:"relation"`
	IsNPC            bool   `json:"isNpc"`
	FriendshipLevel  int    `json:"friendshipLevel"`
	FriendshipPoints int    `json:"friendshipPoints"`
	CanSendGiftToday bool   `json:"canSendGiftToday"`
}

type FriendProfileResponse struct {
	UserID               string `json:"userId"`
	Username             string `json:"username"`
	DisplayName          string `json:"displayName"`
	AvatarID             string `json:"avatarId"`
	Level                int    `json:"level"`
	FriendCode           string `json:"friendCode"`
	FriendCount          int    `json:"friendCount"`
	MaxFriends           int    `json:"maxFriends"`
	IncomingRequestCount int    `json:"incomingRequestCount"`
}

type FriendListRequest struct {
	Filter string `json:"filter"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

type FriendListResponse struct {
	MyFriendCode       string             `json:"myFriendCode"`
	MaxFriends         int                `json:"maxFriends"`
	UnclaimedGiftCount int                `json:"unclaimedGiftCount"`
	Friends            []FriendSummaryDTO `json:"friends"`
	Incoming           []FriendSummaryDTO `json:"incoming"`
	Outgoing           []FriendSummaryDTO `json:"outgoing"`
	Blocked            []FriendSummaryDTO `json:"blocked"`
}

type FriendSendRequestPayload struct {
	TargetUserID string `json:"targetUserId"`
	FriendCode   string `json:"friendCode"`
}

type FriendSendRequestResponse struct {
	Status     string             `json:"status"`
	Friend     *FriendSummaryDTO  `json:"friend,omitempty"`
	DailyQuest *DailyQuestSummary `json:"dailyQuest,omitempty"`
}

type FriendRespondRequestPayload struct {
	TargetUserID string `json:"targetUserId"`
	Action       string `json:"action"`
}

type FriendRespondRequestResponse struct {
	Status       string             `json:"status"`
	TargetUserID string             `json:"targetUserId"`
	Friend       *FriendSummaryDTO  `json:"friend,omitempty"`
	DailyQuest   *DailyQuestSummary `json:"dailyQuest,omitempty"`
}

type FriendTargetPayload struct {
	TargetUserID string `json:"targetUserId"`
}

type FriendRemoveResponse struct {
	Removed      bool   `json:"removed"`
	TargetUserID string `json:"targetUserId"`
}

type FriendBlockResponse struct {
	Blocked      bool   `json:"blocked"`
	TargetUserID string `json:"targetUserId"`
}

type FriendUnblockResponse struct {
	Unblocked    bool   `json:"unblocked"`
	TargetUserID string `json:"targetUserId"`
}

func friendRelationFromState(state int32) string {
	switch state {
	case nakamaFriendStateFriend:
		return friendRelationFriend
	case nakamaFriendStateInviteSent:
		return friendRelationInviteSent
	case nakamaFriendStateInviteReceived:
		return friendRelationInviteReceived
	case nakamaFriendStateBlocked:
		return friendRelationBlocked
	default:
		return friendRelationNone
	}
}

func resolveDisplayName(displayName, username string) string {
	if trimmed := strings.TrimSpace(displayName); trimmed != "" {
		return trimmed
	}
	if trimmed := strings.TrimSpace(username); trimmed != "" {
		return trimmed
	}
	return "Player"
}

func sortFriendSummaries(items []FriendSummaryDTO) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].IsNPC != items[j].IsNPC {
			return items[i].IsNPC
		}
		if items[i].Online != items[j].Online {
			return items[i].Online
		}
		if items[i].Level != items[j].Level {
			return items[i].Level > items[j].Level
		}
		ni := strings.ToLower(resolveDisplayName(items[i].DisplayName, items[i].Username))
		nj := strings.ToLower(resolveDisplayName(items[j].DisplayName, items[j].Username))
		if ni != nj {
			return ni < nj
		}
		return items[i].UserID < items[j].UserID
	})
}

func listAllFriendsForUser(
	ctx context.Context,
	nk runtime.NakamaModule,
	userID string,
	stateFilter *int,
) ([]*api.Friend, error) {
	var all []*api.Friend
	cursor := ""
	for page := 0; page < 20; page++ {
		batch, nextCursor, err := nk.FriendsList(ctx, userID, 1000, stateFilter, cursor)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if nextCursor == "" || len(batch) == 0 {
			break
		}
		cursor = nextCursor
	}
	return all, nil
}

func countFriendsByState(ctx context.Context, nk runtime.NakamaModule, userID string, state int) (int, error) {
	s := state
	items, err := listAllFriendsForUser(ctx, nk, userID, &s)
	if err != nil {
		return 0, err
	}
	return len(items), nil
}

func getFriendRelationState(ctx context.Context, nk runtime.NakamaModule, sourceID, targetID string) (int, bool, error) {
	items, err := listAllFriendsForUser(ctx, nk, sourceID, nil)
	if err != nil {
		return -1, false, err
	}
	for _, f := range items {
		if f == nil || f.GetUser() == nil {
			continue
		}
		if f.GetUser().GetId() == targetID {
			if f.GetState() == nil {
				return -1, false, nil
			}
			return int(f.GetState().GetValue()), true, nil
		}
	}
	return -1, false, nil
}

func isBlockedBetween(ctx context.Context, nk runtime.NakamaModule, userA, userB string) (bool, error) {
	blockedState := nakamaFriendStateBlocked
	aBlocked, err := listAllFriendsForUser(ctx, nk, userA, &blockedState)
	if err != nil {
		return false, err
	}
	for _, f := range aBlocked {
		if f != nil && f.GetUser() != nil && f.GetUser().GetId() == userB {
			return true, nil
		}
	}
	bBlocked, err := listAllFriendsForUser(ctx, nk, userB, &blockedState)
	if err != nil {
		return false, err
	}
	for _, f := range bBlocked {
		if f != nil && f.GetUser() != nil && f.GetUser().GetId() == userA {
			return true, nil
		}
	}
	return false, nil
}

func buildFriendSummaryFromUser(
	user *api.User,
	relation string,
	level int,
	social PlayerSocialProfile,
	fallbackActiveAt int64,
) FriendSummaryDTO {
	if level < 1 {
		level = 1
	}
	avatarID := strings.TrimSpace(social.AvatarID)
	if avatarID == "" {
		avatarID = strings.TrimSpace(user.GetAvatarUrl())
	}
	if avatarID == "" {
		avatarID = defaultPlayerAvatarID
	}
	lastActive := social.LastActiveAt
	if lastActive <= 0 {
		if user.GetUpdateTime() != nil {
			lastActive = user.GetUpdateTime().AsTime().Unix()
		} else {
			lastActive = fallbackActiveAt
		}
	}
	return FriendSummaryDTO{
		UserID:           user.GetId(),
		Username:         user.GetUsername(),
		DisplayName:      resolveDisplayName(user.GetDisplayName(), user.GetUsername()),
		AvatarID:         avatarID,
		FriendCode:       social.FriendCode,
		Level:            level,
		Online:           user.GetOnline(),
		LastActiveAt:     lastActive,
		Relation:         relation,
		IsNPC:            false,
		FriendshipLevel:  1,
		FriendshipPoints: 0,
		CanSendGiftToday: false,
	}
}

func buildSingleFriendSummary(
	ctx context.Context,
	nk runtime.NakamaModule,
	targetUserID string,
	relation string,
) (*FriendSummaryDTO, error) {
	users, err := nk.UsersGetId(ctx, []string{targetUserID}, nil)
	if err != nil || len(users) == 0 || users[0] == nil {
		return nil, err
	}
	levels, socials, err := batchReadPlayerLevelsAndSocial(ctx, nk, []string{targetUserID})
	if err != nil {
		return nil, err
	}
	dto := buildFriendSummaryFromUser(users[0], relation, levels[targetUserID], socials[targetUserID], 0)
	return &dto, nil
}

func requireCallerUserID(ctx context.Context) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if strings.TrimSpace(userID) == "" {
		return "", runtime.NewError("unauthorized", 16)
	}
	return userID, nil
}

func FriendGetProfileRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	_ string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	now := friendNowFn()
	profile, err := ensurePlayerSocialProfile(ctx, nk, callerID, now)
	if err != nil {
		if logger != nil {
			logger.Error("friend_get_profile ensure profile failed: user=%s err=%v", callerID, err)
		}
		return "", runtime.NewError("failed to initialize friend profile", 13)
	}

	users, err := nk.UsersGetId(ctx, []string{callerID}, nil)
	if err != nil {
		return "", runtime.NewError("failed to read user account", 13)
	}
	var username, displayName, avatarURL string
	if len(users) > 0 && users[0] != nil {
		username = users[0].GetUsername()
		displayName = users[0].GetDisplayName()
		avatarURL = users[0].GetAvatarUrl()
	}

	levels, _, err := batchReadPlayerLevelsAndSocial(ctx, nk, []string{callerID})
	if err != nil {
		return "", runtime.NewError("failed to read player level", 13)
	}
	level := levels[callerID]
	if level < 1 {
		level = 1
	}

	allEdges, err := listAllFriendsForUser(ctx, nk, callerID, nil)
	if err != nil {
		return "", runtime.NewError("failed to list friends", 13)
	}
	friendCount := 0
	incomingCount := 0
	for _, f := range allEdges {
		if f == nil || f.GetState() == nil {
			continue
		}
		switch f.GetState().GetValue() {
		case nakamaFriendStateFriend:
			friendCount++
		case nakamaFriendStateInviteReceived:
			incomingCount++
		}
	}

	avatarID := profile.AvatarID
	if avatarID == "" {
		avatarID = avatarURL
	}
	if avatarID == "" {
		avatarID = defaultPlayerAvatarID
	}

	cfg := getFriendConfig()
	resp := FriendProfileResponse{
		UserID:               callerID,
		Username:             username,
		DisplayName:          resolveDisplayName(displayName, username),
		AvatarID:             avatarID,
		Level:                level,
		FriendCode:           profile.FriendCode,
		FriendCount:          friendCount,
		MaxFriends:           cfg.MaxFriends,
		IncomingRequestCount: incomingCount,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendListRPC(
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

	var req FriendListRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return "", runtime.NewError("invalid json payload", 3)
		}
	}
	filter := strings.ToLower(strings.TrimSpace(req.Filter))
	if filter == "" {
		filter = "all"
	}

	var statePtr *int
	switch filter {
	case "all":
		statePtr = nil
	case "friends":
		s := nakamaFriendStateFriend
		statePtr = &s
	case "incoming":
		s := nakamaFriendStateInviteReceived
		statePtr = &s
	case "outgoing":
		s := nakamaFriendStateInviteSent
		statePtr = &s
	case "blocked":
		s := nakamaFriendStateBlocked
		statePtr = &s
	default:
		return "", runtime.NewError("invalid filter value", 3)
	}

	now := friendNowFn()
	myProfile, err := ensurePlayerSocialProfile(ctx, nk, callerID, now)
	if err != nil {
		if logger != nil {
			logger.Error("friend_list ensure profile failed: user=%s err=%v", callerID, err)
		}
		return "", runtime.NewError("failed to load social profile", 13)
	}

	edges, err := listAllFriendsForUser(ctx, nk, callerID, statePtr)
	if err != nil {
		return "", runtime.NewError("failed to list friends", 13)
	}

	userIDs := make([]string, 0, len(edges))
	for _, f := range edges {
		if f != nil && f.GetUser() != nil && f.GetUser().GetId() != "" {
			userIDs = append(userIDs, f.GetUser().GetId())
		}
	}
	levels, socials, err := batchReadPlayerLevelsAndSocial(ctx, nk, userIDs)
	if err != nil {
		return "", runtime.NewError("failed to enrich friend list", 13)
	}

	cfg := getFriendConfig()
	dailyRec, _, day, dailyErr := readFriendDailyRecord(ctx, nk, callerID, now)
	if dailyErr != nil {
		dailyRec = defaultFriendDailyRecord()
	}
	friendships := batchReadFriendships(ctx, nk, cfg, callerID, userIDs)
	inbox, _, inboxErr := readFriendGiftInbox(ctx, nk, callerID, day)
	unclaimedGifts := 0
	if inboxErr == nil {
		unclaimedGifts = len(inbox.Gifts)
	}

	resp := FriendListResponse{
		MyFriendCode:       myProfile.FriendCode,
		MaxFriends:         cfg.MaxFriends,
		UnclaimedGiftCount: unclaimedGifts,
		Friends:            []FriendSummaryDTO{},
		Incoming:           []FriendSummaryDTO{},
		Outgoing:           []FriendSummaryDTO{},
		Blocked:            []FriendSummaryDTO{},
	}

	if filter == "all" || filter == "friends" {
		resp.Friends = append(resp.Friends, buildNPCFriendSummaries(cfg, now.Unix())...)
	}

	for _, f := range edges {
		if f == nil || f.GetUser() == nil || f.GetState() == nil {
			continue
		}
		uid := f.GetUser().GetId()
		state := f.GetState().GetValue()
		var fallbackTime int64
		if f.GetUpdateTime() != nil {
			fallbackTime = f.GetUpdateTime().AsTime().Unix()
		}
		dto := buildFriendSummaryFromUser(
			f.GetUser(),
			friendRelationFromState(state),
			levels[uid],
			socials[uid],
			fallbackTime,
		)
		if state == nakamaFriendStateFriend {
			if rel, ok := friendships[uid]; ok {
				dto.FriendshipLevel = rel.Level
				dto.FriendshipPoints = rel.Points
			}
			dto.CanSendGiftToday = !dailyRec.GiftedFriends[uid]
		}
		switch state {
		case nakamaFriendStateFriend:
			resp.Friends = append(resp.Friends, dto)
		case nakamaFriendStateInviteReceived:
			resp.Incoming = append(resp.Incoming, dto)
		case nakamaFriendStateInviteSent:
			resp.Outgoing = append(resp.Outgoing, dto)
		case nakamaFriendStateBlocked:
			resp.Blocked = append(resp.Blocked, dto)
		}
	}

	sortFriendSummaries(resp.Friends)
	sortFriendSummaries(resp.Incoming)
	sortFriendSummaries(resp.Outgoing)
	sortFriendSummaries(resp.Blocked)

	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendSendRequestRPC(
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

	var req FriendSendRequestPayload
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}

	targetID := strings.TrimSpace(req.TargetUserID)
	if targetID == "" && strings.TrimSpace(req.FriendCode) != "" {
		foundID, ok, lookupErr := lookupUserIDByFriendCode(ctx, nk, req.FriendCode)
		if lookupErr != nil {
			return "", runtime.NewError("failed to lookup friend code", 13)
		}
		if !ok {
			return "", runtime.NewError("friend code not found", 5)
		}
		targetID = foundID
	}
	if targetID == "" {
		return "", runtime.NewError("targetUserId or friendCode is required", 3)
	}
	if targetID == callerID {
		return "", runtime.NewError("cannot send friend request to yourself", 3)
	}
	if isNPCFriendID(targetID) {
		return "", runtime.NewError("npc friend is already in your friend list", 9)
	}

	users, err := nk.UsersGetId(ctx, []string{targetID}, nil)
	if err != nil {
		return "", runtime.NewError("failed to verify target user", 13)
	}
	if len(users) == 0 || users[0] == nil {
		return "", runtime.NewError("target user not found", 5)
	}

	blocked, err := isBlockedBetween(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to check block status", 13)
	}
	if blocked {
		return "", runtime.NewError("cannot send friend request to this player", 7)
	}

	existingState, hasEdge, err := getFriendRelationState(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to inspect existing relationship", 13)
	}
	if hasEdge {
		switch existingState {
		case nakamaFriendStateFriend:
			return "", runtime.NewError("already friends", 9)
		case nakamaFriendStateInviteSent:
			return "", runtime.NewError("friend request already sent", 9)
		case nakamaFriendStateBlocked:
			return "", runtime.NewError("cannot send friend request to this player", 7)
		}
	}

	cfg := getFriendConfig()
	callerFriendCount, err := countFriendsByState(ctx, nk, callerID, nakamaFriendStateFriend)
	if err != nil {
		return "", runtime.NewError("failed to check friend count", 13)
	}
	if callerFriendCount >= cfg.MaxFriends {
		return "", runtime.NewError("friend list is full", 9)
	}

	targetFriendCount, err := countFriendsByState(ctx, nk, targetID, nakamaFriendStateFriend)
	if err != nil {
		return "", runtime.NewError("failed to check target friend count", 13)
	}
	if targetFriendCount >= cfg.MaxFriends {
		return "", runtime.NewError("target player's friend list is full", 9)
	}

	isAutoAccept := hasEdge && existingState == nakamaFriendStateInviteReceived
	if !isAutoAccept {
		pendingSentCount, err := countFriendsByState(ctx, nk, callerID, nakamaFriendStateInviteSent)
		if err != nil {
			return "", runtime.NewError("failed to check pending request count", 13)
		}
		if pendingSentCount >= cfg.MaxPendingSent {
			return "", runtime.NewError("too many pending friend requests", 9)
		}
	}

	if err := nk.FriendsAdd(ctx, callerID, "", []string{targetID}, nil, nil); err != nil {
		if logger != nil {
			logger.Error("friend_send_request failed: caller=%s target=%s err=%v", callerID, targetID, err)
		}
		return "", runtime.NewError("failed to send friend request", 13)
	}

	status := "sent"
	relation := friendRelationInviteSent
	var questSummary *DailyQuestSummary
	if isAutoAccept {
		status = "accepted"
		relation = friendRelationFriend
		now := friendNowFn()
		questSummary = recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{Action: QuestActionAddFriend, Delta: 1}, now)
		_ = recordDailyQuestProgress(ctx, logger, nk, targetID, DailyQuestEvent{Action: QuestActionAddFriend, Delta: 1}, now)
	}

	summary, _ := buildSingleFriendSummary(ctx, nk, targetID, relation)
	resp := FriendSendRequestResponse{
		Status:     status,
		Friend:     summary,
		DailyQuest: questSummary,
	}
	raw, err := json.Marshal(resp)
	return string(raw), err
}

func FriendRespondRequestRPC(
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

	var req FriendRespondRequestPayload
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if targetID == "" || targetID == callerID {
		return "", runtime.NewError("valid targetUserId is required", 3)
	}

	state, hasEdge, err := getFriendRelationState(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to check request state", 13)
	}

	switch action {
	case "accept":
		if !hasEdge || state != nakamaFriendStateInviteReceived {
			return "", runtime.NewError("no incoming friend request from this player", 9)
		}
		blocked, err := isBlockedBetween(ctx, nk, callerID, targetID)
		if err != nil {
			return "", runtime.NewError("failed to check block status", 13)
		}
		if blocked {
			return "", runtime.NewError("cannot accept friend request from this player", 7)
		}
		cfg := getFriendConfig()
		callerCount, err := countFriendsByState(ctx, nk, callerID, nakamaFriendStateFriend)
		if err != nil {
			return "", runtime.NewError("failed to check friend count", 13)
		}
		if callerCount >= cfg.MaxFriends {
			return "", runtime.NewError("friend list is full", 9)
		}
		targetCount, err := countFriendsByState(ctx, nk, targetID, nakamaFriendStateFriend)
		if err != nil {
			return "", runtime.NewError("failed to check target friend count", 13)
		}
		if targetCount >= cfg.MaxFriends {
			return "", runtime.NewError("target player's friend list is full", 9)
		}

		if err := nk.FriendsAdd(ctx, callerID, "", []string{targetID}, nil, nil); err != nil {
			if logger != nil {
				logger.Error("friend_respond_request accept failed: caller=%s target=%s err=%v", callerID, targetID, err)
			}
			return "", runtime.NewError("failed to accept friend request", 13)
		}
		now := friendNowFn()
		questSummary := recordDailyQuestProgress(ctx, logger, nk, callerID, DailyQuestEvent{Action: QuestActionAddFriend, Delta: 1}, now)
		_ = recordDailyQuestProgress(ctx, logger, nk, targetID, DailyQuestEvent{Action: QuestActionAddFriend, Delta: 1}, now)
		summary, _ := buildSingleFriendSummary(ctx, nk, targetID, friendRelationFriend)
		raw, err := json.Marshal(FriendRespondRequestResponse{
			Status:       "accepted",
			TargetUserID: targetID,
			Friend:       summary,
			DailyQuest:   questSummary,
		})
		return string(raw), err

	case "decline":
		if !hasEdge || state != nakamaFriendStateInviteReceived {
			return "", runtime.NewError("no incoming friend request from this player", 9)
		}
		if err := nk.FriendsDelete(ctx, callerID, "", []string{targetID}, nil); err != nil {
			return "", runtime.NewError("failed to decline friend request", 13)
		}
		raw, err := json.Marshal(FriendRespondRequestResponse{
			Status:       "declined",
			TargetUserID: targetID,
		})
		return string(raw), err

	case "cancel":
		if !hasEdge || state != nakamaFriendStateInviteSent {
			return "", runtime.NewError("no outgoing friend request to this player", 9)
		}
		if err := nk.FriendsDelete(ctx, callerID, "", []string{targetID}, nil); err != nil {
			return "", runtime.NewError("failed to cancel friend request", 13)
		}
		raw, err := json.Marshal(FriendRespondRequestResponse{
			Status:       "cancelled",
			TargetUserID: targetID,
		})
		return string(raw), err

	default:
		return "", runtime.NewError("invalid action: expected accept, decline, or cancel", 3)
	}
}

func FriendRemoveRPC(
	ctx context.Context,
	_ runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req FriendTargetPayload
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	if targetID == "" || targetID == callerID {
		return "", runtime.NewError("valid targetUserId is required", 3)
	}
	if isNPCFriendID(targetID) {
		return "", runtime.NewError("cannot remove npc friend", 9)
	}

	state, hasEdge, err := getFriendRelationState(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to check friend relationship", 13)
	}
	if !hasEdge || state != nakamaFriendStateFriend {
		return "", runtime.NewError("player is not in your friend list", 9)
	}

	if err := nk.FriendsDelete(ctx, callerID, "", []string{targetID}, nil); err != nil {
		return "", runtime.NewError("failed to remove friend", 13)
	}

	raw, err := json.Marshal(FriendRemoveResponse{
		Removed:      true,
		TargetUserID: targetID,
	})
	return string(raw), err
}

func FriendBlockRPC(
	ctx context.Context,
	_ runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req FriendTargetPayload
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	if targetID == "" || targetID == callerID {
		return "", runtime.NewError("valid targetUserId is required", 3)
	}
	if isNPCFriendID(targetID) {
		return "", runtime.NewError("cannot block npc friend", 9)
	}

	users, err := nk.UsersGetId(ctx, []string{targetID}, nil)
	if err != nil {
		return "", runtime.NewError("failed to verify target user", 13)
	}
	if len(users) == 0 || users[0] == nil {
		return "", runtime.NewError("target user not found", 5)
	}

	if err := nk.FriendsBlock(ctx, callerID, "", []string{targetID}, nil); err != nil {
		return "", runtime.NewError("failed to block player", 13)
	}

	raw, err := json.Marshal(FriendBlockResponse{
		Blocked:      true,
		TargetUserID: targetID,
	})
	return string(raw), err
}

func FriendUnblockRPC(
	ctx context.Context,
	_ runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	callerID, err := requireCallerUserID(ctx)
	if err != nil {
		return "", err
	}

	var req FriendTargetPayload
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", runtime.NewError("invalid json payload", 3)
	}
	targetID := strings.TrimSpace(req.TargetUserID)
	if targetID == "" || targetID == callerID {
		return "", runtime.NewError("valid targetUserId is required", 3)
	}

	state, hasEdge, err := getFriendRelationState(ctx, nk, callerID, targetID)
	if err != nil {
		return "", runtime.NewError("failed to check block state", 13)
	}
	if !hasEdge || state != nakamaFriendStateBlocked {
		return "", runtime.NewError("player is not blocked", 9)
	}

	if err := nk.FriendsDelete(ctx, callerID, "", []string{targetID}, nil); err != nil {
		return "", runtime.NewError("failed to unblock player", 13)
	}

	raw, err := json.Marshal(FriendUnblockResponse{
		Unblocked:    true,
		TargetUserID: targetID,
	})
	return string(raw), err
}

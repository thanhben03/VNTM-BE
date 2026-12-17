package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	playerSocialCollection        = "player_social"
	playerSocialProfileKey        = "profile"
	friendCodeCollection          = "friend_code"
	friendCodeAlphabet            = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	friendCodeMaxGenerateAttempts = 8
	defaultPlayerAvatarID         = "default"
)

var friendNowFn = func() time.Time {
	return time.Now()
}

var friendCodeGeneratorFn = generateRandomFriendCode

type PlayerSocialProfile struct {
	FriendCode   string `json:"friendCode"`
	AvatarID     string `json:"avatarId"`
	LastActiveAt int64  `json:"lastActiveAt"`
}

type FriendCodeIndex struct {
	UserID string `json:"userId"`
	Code   string `json:"code"`
}

func normalizeFriendCode(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range strings.ToUpper(trimmed) {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isValidFriendCodeFormat(normalized string, expectedLen int) bool {
	if expectedLen < 6 {
		expectedLen = 8
	}
	if len(normalized) != expectedLen {
		return false
	}
	for i := 0; i < len(normalized); i++ {
		if !strings.ContainsRune(friendCodeAlphabet, rune(normalized[i])) {
			return false
		}
	}
	return true
}

func generateRandomFriendCode(length int) (string, error) {
	if length < 6 {
		length = 8
	}
	max := big.NewInt(int64(len(friendCodeAlphabet)))
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = friendCodeAlphabet[n.Int64()]
	}
	return string(out), nil
}

func readPlayerSocialProfile(
	ctx context.Context,
	nk runtime.NakamaModule,
	userID string,
) (PlayerSocialProfile, string, bool, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: playerSocialCollection,
		Key:        playerSocialProfileKey,
		UserID:     userID,
	}})
	if err != nil {
		return PlayerSocialProfile{}, "", false, err
	}
	for _, o := range objs {
		if o == nil || o.GetCollection() != playerSocialCollection || o.GetKey() != playerSocialProfileKey {
			continue
		}
		var profile PlayerSocialProfile
		if err := json.Unmarshal([]byte(o.GetValue()), &profile); err != nil {
			return PlayerSocialProfile{}, "", false, fmt.Errorf("corrupt player social profile: %w", err)
		}
		if strings.TrimSpace(profile.AvatarID) == "" {
			profile.AvatarID = defaultPlayerAvatarID
		}
		profile.FriendCode = normalizeFriendCode(profile.FriendCode)
		return profile, o.GetVersion(), true, nil
	}
	return PlayerSocialProfile{}, "", false, nil
}

// ensurePlayerSocialProfile guarantees the player has a persisted social profile and a unique Friend Code.
// Safe for both new players (auth hook) and legacy players (lazy backfill) under concurrent calls.
func ensurePlayerSocialProfile(
	ctx context.Context,
	nk runtime.NakamaModule,
	userID string,
	now time.Time,
) (PlayerSocialProfile, error) {
	if userID == "" {
		return PlayerSocialProfile{}, fmt.Errorf("userID is required")
	}

	existing, existingVersion, found, err := readPlayerSocialProfile(ctx, nk, userID)
	if err != nil {
		return PlayerSocialProfile{}, err
	}
	if found && existing.FriendCode != "" {
		return existing, nil
	}

	cfg := getFriendConfig()
	codeLen := cfg.FriendCodeLength
	if codeLen < 6 {
		codeLen = 8
	}

	var reservedCode string
	for attempt := 0; attempt < friendCodeMaxGenerateAttempts; attempt++ {
		candidate, genErr := friendCodeGeneratorFn(codeLen)
		if genErr != nil {
			return PlayerSocialProfile{}, genErr
		}
		candidate = normalizeFriendCode(candidate)
		idxRaw, marshalErr := json.Marshal(FriendCodeIndex{
			UserID: userID,
			Code:   candidate,
		})
		if marshalErr != nil {
			return PlayerSocialProfile{}, marshalErr
		}
		_, writeErr := nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection:      friendCodeCollection,
			Key:             candidate,
			UserID:          "",
			Value:           string(idxRaw),
			Version:         "*",
			PermissionRead:  0,
			PermissionWrite: 0,
		}})
		if writeErr == nil {
			reservedCode = candidate
			break
		}
	}
	if reservedCode == "" {
		return PlayerSocialProfile{}, fmt.Errorf("failed to allocate unique friend code after %d attempts", friendCodeMaxGenerateAttempts)
	}

	profile := PlayerSocialProfile{
		FriendCode:   reservedCode,
		AvatarID:     defaultPlayerAvatarID,
		LastActiveAt: now.Unix(),
	}
	if found && strings.TrimSpace(existing.AvatarID) != "" {
		profile.AvatarID = existing.AvatarID
	}
	rawProfile, err := json.Marshal(profile)
	if err != nil {
		return PlayerSocialProfile{}, err
	}

	version := "*"
	if found && existingVersion != "" {
		version = existingVersion
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      playerSocialCollection,
		Key:             playerSocialProfileKey,
		UserID:          userID,
		Value:           string(rawProfile),
		Version:         version,
		PermissionRead:  1,
		PermissionWrite: 0,
	}})
	if err != nil {
		// Another concurrent request may have created the profile first. Clean up our unused code and re-read.
		_ = nk.StorageDelete(ctx, []*runtime.StorageDelete{{
			Collection: friendCodeCollection,
			Key:        reservedCode,
			UserID:     "",
		}})
		reread, _, rereadFound, rereadErr := readPlayerSocialProfile(ctx, nk, userID)
		if rereadErr == nil && rereadFound && reread.FriendCode != "" {
			return reread, nil
		}
		return PlayerSocialProfile{}, err
	}

	return profile, nil
}

func touchPlayerSocialLastActive(
	ctx context.Context,
	nk runtime.NakamaModule,
	userID string,
	now time.Time,
) error {
	profile, version, found, err := readPlayerSocialProfile(ctx, nk, userID)
	if err != nil {
		return err
	}
	if !found || profile.FriendCode == "" {
		_, err = ensurePlayerSocialProfile(ctx, nk, userID, now)
		return err
	}

	// Avoid unnecessary writes if updated within the last 60 seconds.
	if now.Unix()-profile.LastActiveAt < 60 {
		return nil
	}
	profile.LastActiveAt = now.Unix()
	raw, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      playerSocialCollection,
		Key:             playerSocialProfileKey,
		UserID:          userID,
		Value:           string(raw),
		Version:         version,
		PermissionRead:  1,
		PermissionWrite: 0,
	}})
	return err
}

func lookupUserIDByFriendCode(
	ctx context.Context,
	nk runtime.NakamaModule,
	rawCode string,
) (string, bool, error) {
	cfg := getFriendConfig()
	normalized := normalizeFriendCode(rawCode)
	if !isValidFriendCodeFormat(normalized, cfg.FriendCodeLength) {
		return "", false, nil
	}

	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: friendCodeCollection,
		Key:        normalized,
		UserID:     "",
	}})
	if err != nil {
		return "", false, err
	}
	for _, o := range objs {
		if o == nil || o.GetCollection() != friendCodeCollection || o.GetKey() != normalized {
			continue
		}
		var idx FriendCodeIndex
		if err := json.Unmarshal([]byte(o.GetValue()), &idx); err != nil {
			return "", false, fmt.Errorf("corrupt friend code index: %w", err)
		}
		uid := strings.TrimSpace(idx.UserID)
		if uid != "" {
			return uid, true, nil
		}
	}
	return "", false, nil
}

// batchReadPlayerLevelsAndSocial fetches level (player_state/resources) and social profile
// (player_social/profile) for a set of users in a single Nakama StorageRead call.
func batchReadPlayerLevelsAndSocial(
	ctx context.Context,
	nk runtime.NakamaModule,
	userIDs []string,
) (map[string]int, map[string]PlayerSocialProfile, error) {
	levels := make(map[string]int, len(userIDs))
	socials := make(map[string]PlayerSocialProfile, len(userIDs))
	if len(userIDs) == 0 {
		return levels, socials, nil
	}

	seen := make(map[string]bool, len(userIDs))
	reads := make([]*runtime.StorageRead, 0, len(userIDs)*2)
	for _, rawID := range userIDs {
		uid := strings.TrimSpace(rawID)
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		levels[uid] = 1
		reads = append(reads,
			&runtime.StorageRead{
				Collection: playerStateCollection,
				Key:        playerStateKey,
				UserID:     uid,
			},
			&runtime.StorageRead{
				Collection: playerSocialCollection,
				Key:        playerSocialProfileKey,
				UserID:     uid,
			},
		)
	}
	if len(reads) == 0 {
		return levels, socials, nil
	}

	objs, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return nil, nil, err
	}
	for _, o := range objs {
		if o == nil {
			continue
		}
		uid := o.GetUserId()
		switch {
		case o.GetCollection() == playerStateCollection && o.GetKey() == playerStateKey:
			var res PlayerResources
			if err := json.Unmarshal([]byte(o.GetValue()), &res); err == nil {
				if res.Level < 1 {
					res.Level = 1
				}
				levels[uid] = res.Level
			}
		case o.GetCollection() == playerSocialCollection && o.GetKey() == playerSocialProfileKey:
			var prof PlayerSocialProfile
			if err := json.Unmarshal([]byte(o.GetValue()), &prof); err == nil {
				if strings.TrimSpace(prof.AvatarID) == "" {
					prof.AvatarID = defaultPlayerAvatarID
				}
				prof.FriendCode = normalizeFriendCode(prof.FriendCode)
				socials[uid] = prof
			}
		}
	}
	return levels, socials, nil
}

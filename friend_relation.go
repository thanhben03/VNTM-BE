package main

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

const friendRelationCollection = "friend_relation"

type FriendRelationRecord struct {
	Points    int    `json:"points"`
	Level     int    `json:"level"`
	Title     string `json:"title"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type FriendFriendshipDTO struct {
	Level  int    `json:"level"`
	Points int    `json:"points"`
	Title  string `json:"title"`
}

func friendPairStorageKey(userA, userB string) string {
	a := strings.TrimSpace(userA)
	b := strings.TrimSpace(userB)
	if a <= b {
		return a + "_" + b
	}
	return b + "_" + a
}

func computeFriendshipLevel(cfg FriendConfig, points int) (int, string) {
	if points < 0 {
		points = 0
	}
	level := 1
	title := "Mới quen"
	for _, def := range cfg.FriendshipLevels {
		if points >= def.MinPoints {
			level = def.Level
			title = def.Title
		}
	}
	return level, title
}

func readFriendshipRecord(ctx context.Context, nk runtime.NakamaModule, cfg FriendConfig, userA, userB string) (FriendRelationRecord, string, error) {
	key := friendPairStorageKey(userA, userB)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: friendRelationCollection,
		Key:        key,
		UserID:     "",
	}})
	if err != nil {
		return FriendRelationRecord{}, "", err
	}
	if len(objs) == 0 || objs[0] == nil || strings.TrimSpace(objs[0].GetValue()) == "" {
		lvl, title := computeFriendshipLevel(cfg, 0)
		return FriendRelationRecord{Points: 0, Level: lvl, Title: title}, "", nil
	}
	var rec FriendRelationRecord
	if err := json.Unmarshal([]byte(objs[0].GetValue()), &rec); err != nil {
		return FriendRelationRecord{}, "", err
	}
	rec.Level, rec.Title = computeFriendshipLevel(cfg, rec.Points)
	return rec, objs[0].GetVersion(), nil
}

func batchReadFriendships(
	ctx context.Context,
	nk runtime.NakamaModule,
	cfg FriendConfig,
	callerID string,
	friendUserIDs []string,
) map[string]FriendRelationRecord {
	out := make(map[string]FriendRelationRecord, len(friendUserIDs))
	if len(friendUserIDs) == 0 {
		return out
	}

	reads := make([]*runtime.StorageRead, 0, len(friendUserIDs))
	keyToFriendID := make(map[string]string, len(friendUserIDs))
	for _, uid := range friendUserIDs {
		if strings.TrimSpace(uid) == "" || isNPCFriendID(uid) {
			continue
		}
		key := friendPairStorageKey(callerID, uid)
		if _, dup := keyToFriendID[key]; dup {
			continue
		}
		keyToFriendID[key] = uid
		reads = append(reads, &runtime.StorageRead{
			Collection: friendRelationCollection,
			Key:        key,
			UserID:     "",
		})
	}
	if len(reads) == 0 {
		return out
	}

	objs, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return out
	}
	for _, o := range objs {
		if o == nil || strings.TrimSpace(o.GetValue()) == "" {
			continue
		}
		uid, ok := keyToFriendID[o.GetKey()]
		if !ok {
			continue
		}
		var rec FriendRelationRecord
		if json.Unmarshal([]byte(o.GetValue()), &rec) == nil {
			rec.Level, rec.Title = computeFriendshipLevel(cfg, rec.Points)
			out[uid] = rec
		}
	}
	return out
}

func addFriendshipPoints(
	ctx context.Context,
	nk runtime.NakamaModule,
	cfg FriendConfig,
	userA, userB string,
	delta int,
	nowUnix int64,
) (FriendFriendshipDTO, error) {
	if isNPCFriendID(userA) || isNPCFriendID(userB) {
		lvl, title := computeFriendshipLevel(cfg, 0)
		return FriendFriendshipDTO{Level: lvl, Points: 0, Title: title}, nil
	}

	key := friendPairStorageKey(userA, userB)
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		rec, ver, err := readFriendshipRecord(ctx, nk, cfg, userA, userB)
		if err != nil {
			return FriendFriendshipDTO{}, err
		}
		if delta <= 0 {
			return FriendFriendshipDTO{Level: rec.Level, Points: rec.Points, Title: rec.Title}, nil
		}
		if rec.CreatedAt == 0 {
			rec.CreatedAt = nowUnix
		}
		rec.Points += delta
		rec.Level, rec.Title = computeFriendshipLevel(cfg, rec.Points)
		rec.UpdatedAt = nowUnix

		raw, err := json.Marshal(rec)
		if err != nil {
			return FriendFriendshipDTO{}, err
		}
		writeVer := ver
		if writeVer == "" {
			writeVer = "*"
		}
		_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection:      friendRelationCollection,
			Key:             key,
			UserID:          "",
			Value:           string(raw),
			Version:         writeVer,
			PermissionRead:  0,
			PermissionWrite: 0,
		}})
		if err == nil {
			return FriendFriendshipDTO{Level: rec.Level, Points: rec.Points, Title: rec.Title}, nil
		}
		lastErr = err
	}
	return FriendFriendshipDTO{}, lastErr
}

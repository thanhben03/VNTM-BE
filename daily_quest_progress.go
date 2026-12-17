package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

const dailyQuestMaxRetries = 3

var dailyQuestNowFn = func() time.Time {
	return time.Now()
}

func readDailyQuestDayRecord(
	ctx context.Context,
	nk runtime.NakamaModule,
	userID string,
	day string,
) (DailyQuestDayRecord, string, bool, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: dailyQuestCollection,
		Key:        day,
		UserID:     userID,
	}})
	if err != nil {
		return DailyQuestDayRecord{}, "", false, err
	}

	for _, o := range objs {
		if o.GetCollection() != dailyQuestCollection || o.GetKey() != day {
			continue
		}
		var record DailyQuestDayRecord
		if err := json.Unmarshal([]byte(o.GetValue()), &record); err != nil {
			return DailyQuestDayRecord{}, "", false, fmt.Errorf("corrupt daily quest record: %w", err)
		}
		return record, o.GetVersion(), true, nil
	}

	return DailyQuestDayRecord{}, "", false, nil
}

// recordDailyQuestProgress updates the active round's progress for a committed gameplay action.
// Failures are logged and never fail the already-committed gameplay RPC.
func recordDailyQuestProgress(
	ctx context.Context,
	logger runtime.Logger,
	nk runtime.NakamaModule,
	userID string,
	event DailyQuestEvent,
	now time.Time,
) *DailyQuestSummary {
	if nk == nil || userID == "" || event.Delta < 1 || !isValidDailyQuestAction(event.Action) {
		return nil
	}

	day := ictDayKey(now)
	var lastErr error
	for attempt := 0; attempt < dailyQuestMaxRetries; attempt++ {
		record, version, found, err := readDailyQuestDayRecord(ctx, nk, userID, day)
		if err != nil {
			lastErr = err
			break
		}

		if !found {
			round1, totalRounds, ok := getDailyQuestRound(1)
			if !ok {
				return nil
			}
			record = newDailyQuestDayRecord(round1, totalRounds)
			version = "*"
		}

		if record.AllCompleted {
			summary := buildDailyQuestSummary(day, record)
			return &summary
		}

		changed := applyDailyQuestEvent(&record, event)
		if !changed {
			summary := buildDailyQuestSummary(day, record)
			return &summary
		}

		raw, err := json.Marshal(record)
		if err != nil {
			lastErr = err
			break
		}

		_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection:      dailyQuestCollection,
			Key:             day,
			UserID:          userID,
			Value:           string(raw),
			Version:         version,
			PermissionRead:  1,
			PermissionWrite: 0,
		}})
		if err == nil {
			summary := buildDailyQuestSummary(day, record)
			return &summary
		}
		lastErr = err
	}

	if logger != nil && lastErr != nil {
		logger.Error("record daily quest progress failed: user=%s action=%s err=%v", userID, event.Action, lastErr)
	}
	return nil
}

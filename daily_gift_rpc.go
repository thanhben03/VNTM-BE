package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"math/big"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

const dailyGiftCount = 6
const dailyGiftCollection = "daily_gift"

//go:embed daily_gifts.json
var dailyGiftConfig []byte

var dailyGiftRewards []InventoryItemStack

func registerDailyGift(initializer runtime.Initializer) error {
	if err := json.Unmarshal(dailyGiftConfig, &dailyGiftRewards); err != nil {
		return err
	}
	if len(dailyGiftRewards) != dailyGiftCount {
		return fmt.Errorf("daily gift config requires six rewards")
	}
	for _, reward := range dailyGiftRewards {
		if reward.ItemID == "" || reward.Quantity < 1 {
			return fmt.Errorf("invalid daily gift: %+v", reward)
		}
	}
	if err := initializer.RegisterRpc("daily_gift_get_state", dailyGiftGetStateRPC); err != nil {
		return err
	}
	return initializer.RegisterRpc("daily_gift_claim", dailyGiftClaimRPC)
}

type dailyGiftBoard struct {
	Rewards     []InventoryItemStack `json:"rewards"`
	ClaimedSlot int                  `json:"claimedSlot"`
}

type dailyGiftResponse struct {
	Day         string              `json:"day"`
	SlotCount   int                 `json:"slotCount"`
	ClaimedSlot int                 `json:"claimedSlot"`
	Reward      *InventoryItemStack `json:"reward,omitempty"`
}

type dailyGiftRequest struct {
	Day  string `json:"day"`
	Slot int    `json:"slot"`
}

func dailyGiftDay(now time.Time) string {
	return now.In(time.FixedZone("ICT", 7*60*60)).Format(time.DateOnly)
}

func newDailyGiftBoard() (dailyGiftBoard, error) {
	board := dailyGiftBoard{Rewards: append([]InventoryItemStack(nil), dailyGiftRewards...)}
	for i := len(board.Rewards) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return dailyGiftBoard{}, err
		}
		j := int(n.Int64())
		board.Rewards[i], board.Rewards[j] = board.Rewards[j], board.Rewards[i]
	}
	return board, nil
}

func dailyGiftGetStateRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, _ string) (string, error) {
	return handleDailyGift(ctx, logger, nk, nil)
}

func dailyGiftClaimRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	var request dailyGiftRequest
	if err := json.Unmarshal([]byte(payload), &request); err != nil || request.Slot < 1 || request.Slot > dailyGiftCount {
		return "", runtime.NewError("invalid daily gift selection", 3)
	}
	return handleDailyGift(ctx, logger, nk, &request)
}

func handleDailyGift(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, request *dailyGiftRequest) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return "", runtime.NewError("unauthorized", 16)
	}
	day := dailyGiftDay(time.Now())
	if request != nil && request.Day != day {
		return "", runtime.NewError("daily gift day changed", 9)
	}

	var err error
	for attempt := 0; attempt < 3; attempt++ {
		var response dailyGiftResponse
		response, err = updateDailyGift(ctx, nk, userID, day, request)
		if err == nil {
			raw, marshalErr := json.Marshal(response)
			return string(raw), marshalErr
		}
	}
	logger.Error("daily gift: %v", err)
	return "", runtime.NewError("daily gift unavailable, retry", 13)
}

func updateDailyGift(ctx context.Context, nk runtime.NakamaModule, userID, day string, request *dailyGiftRequest) (dailyGiftResponse, error) {
	response := dailyGiftResponse{Day: day, SlotCount: dailyGiftCount}
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{Collection: dailyGiftCollection, Key: day, UserID: userID}})
	if err != nil {
		return response, err
	}

	var board dailyGiftBoard
	version := "*"
	if len(objects) > 0 {
		version = objects[0].GetVersion()
		if err := json.Unmarshal([]byte(objects[0].GetValue()), &board); err != nil {
			return response, err
		}
	} else {
		board, err = newDailyGiftBoard()
		if err != nil {
			return response, err
		}
	}
	if len(board.Rewards) != dailyGiftCount || board.ClaimedSlot < 0 || board.ClaimedSlot > dailyGiftCount {
		return response, fmt.Errorf("invalid daily gift board")
	}

	var writes []*runtime.StorageWrite
	if request != nil && board.ClaimedSlot == 0 {
		inventory, inventoryVersion, err := readPlayerInventory(ctx, nk, userID)
		if err != nil {
			return response, err
		}
		reward := board.Rewards[request.Slot-1]
		if err := AddInventoryItem(&inventory, reward.ItemID, reward.Quantity); err != nil {
			return response, err
		}
		raw, err := json.Marshal(inventory)
		if err != nil {
			return response, err
		}
		if inventoryVersion == "" {
			inventoryVersion = "*"
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection: playerStateCollection, Key: playerInventoryKey, UserID: userID,
			Version: inventoryVersion, Value: string(raw), PermissionRead: 1,
		})
		board.ClaimedSlot = request.Slot
	}
	if version == "*" || len(writes) > 0 {
		raw, err := json.Marshal(board)
		if err != nil {
			return response, err
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection: dailyGiftCollection, Key: day, UserID: userID, Version: version, Value: string(raw),
		})
		// Commit the private claim and inventory increment together using their storage versions.
		if _, err := nk.StorageWrite(ctx, writes); err != nil {
			return response, err
		}
	}
	response.ClaimedSlot = board.ClaimedSlot
	if board.ClaimedSlot > 0 {
		response.Reward = &board.Rewards[board.ClaimedSlot-1]
	}
	return response, nil
}

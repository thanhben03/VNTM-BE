package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	minPlayerDisplayNameLen = 2
	maxPlayerDisplayNameLen = 8
)

type UpdatePlayerDisplayNameRequest struct {
	DisplayName string `json:"displayName"`
}

type UpdatePlayerDisplayNameResponse struct {
	DisplayName string `json:"displayName"`
}

func normalizeAndValidateDisplayName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", runtime.NewError("Tên hiển thị không được để trống", 3)
	}

	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", runtime.NewError("Tên hiển thị chứa ký tự không hợp lệ", 3)
		}
	}

	length := utf8.RuneCountInString(trimmed)
	if length < minPlayerDisplayNameLen {
		return "", runtime.NewError("Tên hiển thị phải có ít nhất 2 ký tự", 3)
	}
	if length > maxPlayerDisplayNameLen {
		return "", runtime.NewError("Tên hiển thị tối đa 8 ký tự", 3)
	}

	return trimmed, nil
}

func UpdatePlayerDisplayNameRPC(
	ctx context.Context,
	logger runtime.Logger,
	_ *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || strings.TrimSpace(userID) == "" {
		return "", runtime.NewError("unauthorized", 16)
	}

	var req UpdatePlayerDisplayNameRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return "", runtime.NewError("invalid request payload", 3)
		}
	}

	displayName, err := normalizeAndValidateDisplayName(req.DisplayName)
	if err != nil {
		return "", err
	}

	if err := nk.AccountUpdateId(ctx, userID, "", nil, displayName, "", "", "", ""); err != nil {
		if logger != nil {
			logger.Error("update display name failed for user %s: %v", userID, err)
		}
		return "", runtime.NewError("Không thể cập nhật tên hiển thị", 13)
	}

	raw, err := json.Marshal(UpdatePlayerDisplayNameResponse{
		DisplayName: displayName,
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

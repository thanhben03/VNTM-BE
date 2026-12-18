package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/heroiclabs/nakama-common/runtime"
)

type stubAccountUpdateNakama struct {
	runtime.NakamaModule
	called          bool
	lastUserID      string
	lastUsername    string
	lastDisplayName string
	errToReturn     error
}

func (s *stubAccountUpdateNakama) AccountUpdateId(
	_ context.Context,
	userID, username string,
	_ map[string]interface{},
	displayName, _, _, _, _ string,
) error {
	s.called = true
	s.lastUserID = userID
	s.lastUsername = username
	s.lastDisplayName = displayName
	return s.errToReturn
}

func TestUpdatePlayerDisplayNameRPCSuccess(t *testing.T) {
	nk := &stubAccountUpdateNakama{}
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "user-123")

	raw, err := UpdatePlayerDisplayNameRPC(ctx, nil, nil, nk, `{"displayName":"  Vườn Mây  "}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !nk.called {
		t.Fatal("expected AccountUpdateId to be called")
	}
	if nk.lastUserID != "user-123" || nk.lastUsername != "" || nk.lastDisplayName != "Vườn Mây" {
		t.Fatalf("unexpected AccountUpdateId args: userID=%q username=%q displayName=%q",
			nk.lastUserID, nk.lastUsername, nk.lastDisplayName)
	}

	var resp UpdatePlayerDisplayNameResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.DisplayName != "Vườn Mây" {
		t.Fatalf("unexpected response displayName %q", resp.DisplayName)
	}
}

func TestUpdatePlayerDisplayNameRPCValidation(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{name: "empty", payload: `{"displayName":""}`},
		{name: "spaces_only", payload: `{"displayName":"   "}`},
		{name: "too_short", payload: `{"displayName":"A"}`},
		{name: "too_long", payload: `{"displayName":"Vườn Mây9"}`},
		{name: "control_char", payload: "{\"displayName\":\"Abc\\nDef\"}"},
		{name: "invalid_json", payload: `{invalid`},
	}

	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "user-123")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := &stubAccountUpdateNakama{}
			if _, err := UpdatePlayerDisplayNameRPC(ctx, nil, nil, nk, tc.payload); err == nil {
				t.Fatalf("expected validation error for case %s", tc.name)
			}
			if nk.called {
				t.Fatalf("AccountUpdateId should not be called for invalid case %s", tc.name)
			}
		})
	}
}

func TestUpdatePlayerDisplayNameRPCUnauthorizedAndFailure(t *testing.T) {
	nk := &stubAccountUpdateNakama{}
	if _, err := UpdatePlayerDisplayNameRPC(context.Background(), nil, nil, nk, `{"displayName":"Player01"}`); err == nil {
		t.Fatal("expected unauthorized error without user id")
	}

	nk.errToReturn = errors.New("db unavailable")
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "user-123")
	if _, err := UpdatePlayerDisplayNameRPC(ctx, nil, nil, nk, `{"displayName":"Player01"}`); err == nil {
		t.Fatal("expected error when AccountUpdateId fails")
	}
}

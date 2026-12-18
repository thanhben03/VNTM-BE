package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

type masterDataStorageStub struct {
	runtime.NakamaModule
	objects []*api.StorageObject
	err     error
	writes  []*runtime.StorageWrite
}

func (s *masterDataStorageStub) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	if s.err != nil {
		return nil, s.err
	}
	s.writes = writes
	return nil, nil
}

func reloadFixture(t *testing.T, ctx context.Context, fixture masterDataStorageStub) (masterDataReloadResult, error) {
	t.Helper()
	dir := t.TempDir()
	for _, object := range fixture.objects {
		if err := os.WriteFile(filepath.Join(dir, object.Key+".json"), []byte(object.Value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := reloadMasterDataFromDirectory(ctx, &fixture, dir)
	if err == nil {
		if len(fixture.writes) != len(masterDataKeys) {
			t.Fatal("catalogs not persisted")
		}
		for i, write := range fixture.writes {
			if write.Key != masterDataKeys[i] || write.Collection != "catalog" || write.UserID != "" || write.PermissionRead != 2 || write.PermissionWrite != 0 || write.Value != fixture.objects[i].Value {
				t.Fatalf("unexpected write: %+v", write)
			}
		}
	} else if len(fixture.writes) != 0 {
		t.Fatal("invalid files persisted")
	}
	return result, err
}

func masterDataFixture(t *testing.T) masterDataStorageStub {
	t.Helper()
	s := masterDataStorageStub{}
	for _, key := range masterDataKeys {
		raw, err := os.ReadFile(key + ".json")
		if err != nil {
			t.Fatal(err)
		}
		s.objects = append(s.objects, &api.StorageObject{Collection: "catalog", Key: key, Value: string(raw)})
	}
	return s
}

func TestMasterDataReloadAuthorization(t *testing.T) {
	for _, allowlist := range []string{"", "admin-one,admin-two"} {
		t.Setenv("MASTER_DATA_ADMIN_USER_IDS", allowlist)
		for _, id := range []string{"player", "admin-two"} {
			if err := authorizeMasterDataReload(context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, id)); err != nil {
				t.Fatalf("authenticated user %q rejected: %v", id, err)
			}
		}
	}
	if err := authorizeMasterDataReload(context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "")); err == nil {
		t.Fatal("empty user ID accepted")
	}
	// Unauthorized requests must be rejected before any storage call.
	if _, err := ReloadMasterDataRPC(context.Background(), nil, nil, nil, "{}"); err == nil {
		t.Fatal("anonymous reload accepted")
	}
}

func TestMasterDataReloadPublicationAndFailure(t *testing.T) {
	fixture := masterDataFixture(t)
	ctx := context.Background()
	t.Cleanup(func() {
		if _, err := reloadFixture(t, ctx, fixture); err != nil {
			t.Error(err)
		}
	})
	result, err := reloadFixture(t, ctx, fixture)
	if err != nil || len(result.Version) != 64 || result.Counts["pets"] == 0 || result.Counts["dailyQuestRounds"] == 0 || result.Counts["friendMax"] == 0 || result.Counts["cloudUnlockMaxLayers"] == 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	changed := masterDataFixture(t)
	changed.objects[2].Value = `{"items":{"pet":[{"shopItemId":"pet_reload_test","grantType":"pet","grantItemId":"pet_reload_test","nameItem":"Test Pet","quantity":1,"coinPrice":100}]}}`
	changed.objects[3].Value = `{"pets":[{"id":"pet_reload_test","name":"Test","description":"Reloaded","rarity":"R"}]}`
	changed.objects[4].Value = `{"rounds":[{"round":1,"tasks":[{"taskId":"reload_t1","action":"plant_seed","target":1,"description":"Trồng 1 cây"},{"taskId":"reload_t2","action":"water_plant","target":1,"description":"Tưới 1 cây"},{"taskId":"reload_t3","action":"harvest_plant","target":1,"description":"Thu 1 cây"}],"reward":{"type":"coin","quantity":50}}]}`
	next, err := reloadFixture(t, ctx, changed)
	round1, totalRounds, foundRound1 := getDailyQuestRound(1)
	if err != nil || next.Version == result.Version || !isPetItemID("pet_reload_test") || !foundRound1 || totalRounds != 1 || round1.Tasks[0].TaskID != "reload_t1" {
		t.Fatalf("reload not applied: %+v %v round1=%+v total=%d", next, err, round1, totalRounds)
	}
	oldFlowers := listFlowerDefinitions()
	oldShop := listShopItemDefinitions()
	oldExp := expToNextLevel(1)
	oldDailyQuests := listDailyQuestRounds()
	oldFriendCfg := getFriendConfig()
	oldCloudUnlockCfg := getCloudUnlockConfig()
	for _, kind := range []string{"invalid", "invalid_shop_pet", "invalid_daily_quest", "invalid_friend_config", "invalid_cloud_unlock_config", "missing", "storage_error"} {
		bad := masterDataFixture(t)
		// Earlier catalogs differ, so a sequential partial publish is detectable.
		candidateFlowers, parseErr := parseFlowerDefinitions([]byte(bad.objects[0].Value))
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		candidateFlowers[0].GrowSeconds++
		raw, marshalErr := json.Marshal(flowerCatalogConfig{Flowers: candidateFlowers})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		bad.objects[0].Value = string(raw)
		switch kind {
		case "invalid":
			bad.objects[3].Value = `{"pets":[]}`
		case "invalid_shop_pet":
			bad.objects[2].Value = `{"items":{"pet":[{"shopItemId":"pet_unknown","grantType":"pet","grantItemId":"pet_unknown","nameItem":"Unknown","quantity":1,"coinPrice":100}]}}`
		case "invalid_daily_quest":
			bad.objects[4].Value = `{"rounds":[]}`
		case "invalid_friend_config":
			bad.objects[5].Value = `{"maxFriends":0}`
		case "invalid_cloud_unlock_config":
			bad.objects[6].Value = `{"maxLayers":1,"layers":[]}`
		case "missing":
			bad.objects = bad.objects[:len(masterDataKeys)-1]
		case "storage_error":
			bad.err = errors.New("unavailable")
		}
		if _, err := reloadFixture(t, ctx, bad); err == nil {
			t.Fatalf("accepted %s", kind)
		}
		if !isPetItemID("pet_reload_test") || !reflect.DeepEqual(oldFlowers, listFlowerDefinitions()) || !reflect.DeepEqual(oldShop, listShopItemDefinitions()) || oldExp != expToNextLevel(1) || !reflect.DeepEqual(oldDailyQuests, listDailyQuestRounds()) || !reflect.DeepEqual(oldFriendCfg, getFriendConfig()) || !reflect.DeepEqual(oldCloudUnlockCfg, getCloudUnlockConfig()) {
			t.Fatalf("%s changed active cache", kind)
		}
	}
}

func TestMasterDataConcurrentReadersAndReload(t *testing.T) {
	fixture := masterDataFixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				listFlowerDefinitions()
				flowerDefinitionForSeed("seed_rose")
				listShopItemDefinitions()
				listShopItemDefinitionsForCategory("seed")
				shopItemDefinitionForID("seed_rose")
				levelRewardsForLevel(1)
				expToNextLevel(1)
				isPetItemID("pet_monkey")
				listDailyQuestRounds()
				getDailyQuestRound(1)
				GetPetCatalogRPC(context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "reader"), nil, nil, nil, "")
			}
		}()
	}
	for i := 0; i < 20; i++ {
		if _, err := reloadFixture(t, context.Background(), fixture); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
}

func TestMasterDataDirectory(t *testing.T) {
	t.Setenv("MASTER_DATA_DIR", "")
	if got := masterDataDirectory(); got != "/nakama/data/modules" {
		t.Fatal(got)
	}
	t.Setenv("MASTER_DATA_DIR", "/data/modules")
	if got := masterDataDirectory(); got != "/data/modules" {
		t.Fatal(got)
	}
}

package main

import (
	"context"
	"database/sql"

	"github.com/heroiclabs/nakama-common/runtime"
)

func InitModule(
	ctx context.Context,
	logger runtime.Logger,
	db *sql.DB,
	nk runtime.NakamaModule,
	initializer runtime.Initializer,
) error {

	if err := initializer.RegisterRpc("reload_master_data", ReloadMasterDataRPC); err != nil {
		return err
	}

	logger.Info("Module loaded!")
	if err := bootstrapPetCatalog(ctx, nk); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_pet_catalog", GetPetCatalogRPC); err != nil {
		return err
	}

	if err := bootstrapFlowerDefinitionsStorage(ctx, nk); err != nil {
		return err
	}
	if err := validateFlowerDiseaseReferences(listFlowerDefinitions()); err != nil {
		logger.Warn("Active flower catalog cannot spawn some diseases: %v. Startup prefers persisted catalog Storage over the bundled JSON.", err)
	}
	if err := bootstrapShopItemDefinitionsStorage(ctx, nk); err != nil {
		return err
	}
	if err := validateShopPetReferences(listShopItemDefinitions(), currentPetCatalog()); err != nil {
		logger.Warn("Active shop catalog references unknown pets: %v. Startup prefers persisted catalog Storage over the bundled JSON.", err)
	}
	if err := bootstrapLevelDefinitionsStorage(ctx, nk); err != nil {
		return err
	}
	if err := bootstrapDailyQuestCatalog(ctx, nk); err != nil {
		return err
	}
	if err := bootstrapFriendConfig(ctx, nk); err != nil {
		return err
	}
	if err := bootstrapCloudUnlockConfig(ctx, nk); err != nil {
		return err
	}
	if err := bootstrapLevelLeaderboard(ctx, logger, db, nk); err != nil {
		return err
	}

	err := initializer.RegisterRpc("ping", PingRPC)
	if err != nil {
		return err
	}

	if err := initializer.RegisterRpc("get_player_inventory", GetPlayerInventoryRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_player_resources", GetPlayerResourcesRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_level_leaderboard", GetLevelLeaderboardRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("update_player_display_name", UpdatePlayerDisplayNameRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("debug_level_up", DebugLevelUpRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("debug_grant_pet", DebugGrantPetRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("set_player_inventory", SetPlayerInventoryRPC); err != nil {
		return err
	}

	if err := initializer.RegisterRpc("get_player_garden", GetPlayerGardenRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("place_pot_on_slot", PlacePotOnSlotRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("store_pot_in_inventory", StorePotInInventoryRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("store_layer_pots_in_inventory", StoreLayerPotsInInventoryRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("plant_seed_in_pot", PlantSeedInPotRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("plant_seeds_in_pots", PlantSeedsInPotsRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("water_plant_in_pot", WaterPlantInPotRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_flower_catalog", GetFlowerCatalogRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_shop_catalog", GetShopCatalogRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_shop_item", GetShopItemRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("purchase_shop_item", PurchaseShopItemRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("fertilize_plant_in_pot", FertilizePlantInPotRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("harvest_plant_in_pot", HarvestPlantInPotRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("collect_flower_coin", CollectFlowerCoinRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("destroy_dead_plant", DestroyDeadPlantRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("treat_plant_disease", TreatPlantDiseaseRPC); err != nil {
		return err
	}

	if err := initializer.RegisterRpc("get_player_cloud_layers", GetPlayerCloudLayersRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_cloud_unlock_config", GetCloudUnlockConfigRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("unlock_next_cloud_layer", UnlockNextCloudLayerRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_player_decor", GetPlayerDecorRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("get_player_pets", GetPlayerPetsRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("place_pet_on_layer", PlacePetOnLayerRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("store_pet_in_inventory", StorePetInInventoryRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("place_decor_on_slot", PlaceDecorOnSlotRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("store_decor_in_inventory", StoreDecorInInventoryRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("store_layer_decors_in_inventory", StoreLayerDecorsInInventoryRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("bau_cua_get_state", BauCuaGetStateRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("bau_cua_place_bet", BauCuaPlaceBetRPC); err != nil {
		return err
	}

	if err := registerDailyGift(initializer); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("daily_quest_get_state", DailyQuestGetStateRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("daily_quest_claim", DailyQuestClaimRPC); err != nil {
		return err
	}

	if err := initializer.RegisterRpc("friend_get_profile", FriendGetProfileRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_list", FriendListRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_search", FriendSearchRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_get_recommendations", FriendGetRecommendationsRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_send_request", FriendSendRequestRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_respond_request", FriendRespondRequestRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_remove", FriendRemoveRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_block", FriendBlockRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_unblock", FriendUnblockRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_get_garden", FriendGetGardenRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_help_water", FriendHelpWaterRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_help_treat_disease", FriendHelpTreatDiseaseRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_steal_coin", FriendStealCoinRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_drop_bug", FriendDropBugRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_get_garden_log", FriendGetGardenLogRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_send_gift", FriendSendGiftRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_list_gifts", FriendListGiftsRPC); err != nil {
		return err
	}
	if err := initializer.RegisterRpc("friend_claim_gift", FriendClaimGiftRPC); err != nil {
		return err
	}

	err = RegisterAuthHooks(initializer)
	if err != nil {
		return err
	}

	return nil
}

func PingRPC(
	ctx context.Context,
	logger runtime.Logger,
	db *sql.DB,
	nk runtime.NakamaModule,
	payload string,
) (string, error) {

	logger.Info("Ping RPC called")

	return `{"message":"pong"}`, nil
}

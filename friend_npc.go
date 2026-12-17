package main

import (
	"strings"
)

func findEnabledNPCFriend(npcID string) (NPCFriendDefinition, bool) {
	trimmed := strings.TrimSpace(npcID)
	if trimmed == "" {
		return NPCFriendDefinition{}, false
	}
	cfg := getFriendConfig()
	for _, npc := range cfg.NPCFriends {
		if npc.Enabled && npc.NPCID == trimmed {
			return npc, true
		}
	}
	return NPCFriendDefinition{}, false
}

func isNPCFriendID(userID string) bool {
	trimmed := strings.TrimSpace(userID)
	if trimmed == "" {
		return false
	}
	cfg := getFriendConfig()
	for _, npc := range cfg.NPCFriends {
		if npc.NPCID == trimmed {
			return true
		}
	}
	return false
}

func buildNPCFriendSummary(npc NPCFriendDefinition, nowUnix int64) FriendSummaryDTO {
	avatarID := strings.TrimSpace(npc.AvatarID)
	if avatarID == "" {
		avatarID = npc.NPCID
	}
	level := npc.Level
	if level < 1 {
		level = 1
	}
	return FriendSummaryDTO{
		UserID:           npc.NPCID,
		Username:         npc.NPCID,
		DisplayName:      resolveDisplayName(npc.DisplayName, npc.NPCID),
		AvatarID:         avatarID,
		FriendCode:       "",
		Level:            level,
		Online:           true,
		LastActiveAt:     nowUnix,
		Relation:         friendRelationFriend,
		IsNPC:            true,
		FriendshipLevel:  1,
		FriendshipPoints: 0,
		CanSendGiftToday: false,
	}
}

func buildNPCFriendSummaries(cfg FriendConfig, nowUnix int64) []FriendSummaryDTO {
	out := make([]FriendSummaryDTO, 0, len(cfg.NPCFriends))
	for _, npc := range cfg.NPCFriends {
		if !npc.Enabled {
			continue
		}
		out = append(out, buildNPCFriendSummary(npc, nowUnix))
	}
	return out
}

// buildNPCGardenSnapshot generates a lively sample garden for an NPC friend (e.g. Chú Cuội)
// using valid catalog items so newcomers immediately have a rich garden to explore and interact with.
func buildNPCGardenSnapshot(npc NPCFriendDefinition, nowUnix int64) (int, PlayerGarden, PlayerDecor, PlayerPets) {
	unlockedLayers := npc.UnlockedCloudLayers
	if unlockedLayers < 1 {
		unlockedLayers = 1
	}
	if nowUnix < 1 {
		nowUnix = nowUnixSeconds()
	}

	matureStartedAt := nowUnix - 1800
	if matureStartedAt < 1 {
		matureStartedAt = 1
	}
	growingStartedAt := nowUnix - 30
	if growingStartedAt < 1 {
		growingStartedAt = 1
	}

	rawPlacements := []SlotPlacement{
		// Layer 0: mix of blooming flowers (with coins), thirsty seedling, and diseased plant.
		{
			SlotID:    "0_0",
			PotItemID: "pot_12",
			Plant: &PotPlant{
				SeedItemID:       "seed_rose",
				PlantedAt:        matureStartedAt - 60,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
				CoinBanked:       4,
				CoinAccrualAt:    nowUnix - 300,
			},
		},
		{
			SlotID:    "0_1",
			PotItemID: "pot_05",
			Plant: &PotPlant{
				SeedItemID:       "seed_sunflower",
				PlantedAt:        nowUnix - 120,
				WateredAt:        0,
				GrowthStartedAt:  0, // Needs water
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
			},
		},
		{
			SlotID:    "0_2",
			PotItemID: "pot_09",
			Plant: &PotPlant{
				SeedItemID:       "seed_lily",
				PlantedAt:        matureStartedAt - 120,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
				CoinBanked:       3,
				CoinAccrualAt:    nowUnix - 240,
			},
		},
		{
			SlotID:    "0_3",
			PotItemID: "pot_01",
			Plant: &PotPlant{
				SeedItemID:       "seed_tuyetduong",
				PlantedAt:        growingStartedAt - 30,
				WateredAt:        growingStartedAt,
				GrowthStartedAt:  growingStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           82,
				DiseaseOccurred:  true,
				Disease: &PlantDisease{
					Type:      "buom",
					Severity:  1,
					StartedAt: nowUnix - 45,
				},
			},
		},
		{
			SlotID:    "0_4",
			PotItemID: "pot_04",
			Plant: &PotPlant{
				SeedItemID:       "seed_violet",
				PlantedAt:        matureStartedAt - 90,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
			},
		},
		{
			SlotID:    "0_5",
			PotItemID: "pot_08",
			Plant: &PotPlant{
				SeedItemID:       "seed_maudon",
				PlantedAt:        matureStartedAt - 90,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
			},
		},

		// Layer 1
		{
			SlotID:    "1_0",
			PotItemID: "pot_10",
			Plant: &PotPlant{
				SeedItemID:       "seed_ngoctrai",
				PlantedAt:        matureStartedAt - 150,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
				CoinBanked:       5,
				CoinAccrualAt:    nowUnix - 300,
			},
		},
		{
			SlotID:    "1_1",
			PotItemID: "pot_07",
			Plant: &PotPlant{
				SeedItemID:       "seed_ngoclinh",
				PlantedAt:        matureStartedAt - 60,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
			},
		},
		{
			SlotID:    "1_2",
			PotItemID: "pot_11",
			Plant: &PotPlant{
				SeedItemID:       "seed_hoavang",
				PlantedAt:        matureStartedAt - 60,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
				CoinBanked:       3,
				CoinAccrualAt:    nowUnix - 180,
			},
		},
		{
			SlotID:    "1_3",
			PotItemID: "pot_06",
			Plant: &PotPlant{
				SeedItemID:       "seed_sunny",
				PlantedAt:        nowUnix - 90,
				WateredAt:        0,
				GrowthStartedAt:  0, // Needs water
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
			},
		},
		{
			SlotID:    "1_4",
			PotItemID: "pot_03",
			Plant: &PotPlant{
				SeedItemID:       "seed_daisy",
				PlantedAt:        matureStartedAt - 60,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
			},
		},

		// Layer 2
		{
			SlotID:    "2_0",
			PotItemID: "pot_12",
			Plant: &PotPlant{
				SeedItemID:       "seed_nhatquang",
				PlantedAt:        matureStartedAt - 200,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
				CoinBanked:       4,
				CoinAccrualAt:    nowUnix - 240,
			},
		},
		{
			SlotID:    "2_1",
			PotItemID: "pot_05",
			Plant: &PotPlant{
				SeedItemID:       "seed_sunflower",
				PlantedAt:        growingStartedAt - 40,
				WateredAt:        growingStartedAt,
				GrowthStartedAt:  growingStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           84,
				DiseaseOccurred:  true,
				Disease: &PlantDisease{
					Type:      "chuonchuon",
					Severity:  2,
					StartedAt: nowUnix - 30,
				},
			},
		},
		{
			SlotID:    "2_2",
			PotItemID: "pot_08",
			Plant: &PotPlant{
				SeedItemID:       "seed_lamanhsa",
				PlantedAt:        matureStartedAt - 120,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
			},
		},
		{
			SlotID:    "2_3",
			PotItemID: "pot_09",
			Plant: &PotPlant{
				SeedItemID:       "seed_khevang",
				PlantedAt:        matureStartedAt - 120,
				WateredAt:        matureStartedAt,
				GrowthStartedAt:  matureStartedAt,
				LastCalculatedAt: nowUnix,
				Health:           defaultPlantHealth,
				DiseaseOccurred:  true,
			},
		},
	}

	rawDecors := []DecorPlacement{
		// Layer 0 has default locked decor on client; place custom decors on layers 1+.
		{SlotID: "1_0", ItemID: "decor_chuong_gio"},
		{SlotID: "1_2", ItemID: "decor_den_ngoi_sao"},
		{SlotID: "1_4", ItemID: "decor_khung_tranh_tt"},
		{SlotID: "2_1", ItemID: "decor_quat"},
		{SlotID: "2_3", ItemID: "decor_picture"},
		{SlotID: "2_5", ItemID: "decor_den_ngoi_sao"},
	}

	rawPets := []PetPlacement{
		{LayerIndex: 0, ItemID: "pet_shiba"},
		{LayerIndex: 1, ItemID: "pet_fox"},
		{LayerIndex: 2, ItemID: "pet_meomay"},
	}

	filteredPlacements := make([]SlotPlacement, 0, len(rawPlacements))
	for _, p := range rawPlacements {
		if slotLayerIndex(p.SlotID) < unlockedLayers {
			filteredPlacements = append(filteredPlacements, p)
		}
	}

	filteredDecors := make([]DecorPlacement, 0, len(rawDecors))
	for _, d := range rawDecors {
		if slotLayerIndex(d.SlotID) < unlockedLayers {
			filteredDecors = append(filteredDecors, d)
		}
	}

	filteredPets := make([]PetPlacement, 0, len(rawPets))
	for _, pet := range rawPets {
		if pet.LayerIndex < unlockedLayers {
			filteredPets = append(filteredPets, pet)
		}
	}

	garden := PlayerGarden{Placements: normalizeGardenPlacements(filteredPlacements)}
	garden = decorateGardenCoins(garden, nowUnix)

	decor := PlayerDecor{Placements: normalizeDecorPlacements(filteredDecors)}
	pets := PlayerPets{Placements: normalizePetPlacements(filteredPets)}

	return unlockedLayers, garden, decor, pets
}

func slotLayerIndex(slotID string) int {
	layerStr := layerIDFromSlotID(slotID)
	if layerStr == "" {
		return 0
	}
	val := 0
	for _, ch := range layerStr {
		if ch < '0' || ch > '9' {
			return 0
		}
		val = val*10 + int(ch-'0')
	}
	return val
}

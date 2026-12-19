package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/heroiclabs/nakama-common/runtime"
)

// FlowerDefinition is backend-owned gameplay data for a seed/flower.
// Unity may mirror this by ID for visuals, but harvest validation uses this table.
type FlowerDefinition struct {
	SeedItemID     string   `json:"seedItemId"`
	FlowerItemID   string   `json:"flowerItemId"`
	GrowSeconds    int64    `json:"growSeconds"`
	RewardItemID   string   `json:"rewardItemId"`
	RewardQuantity int      `json:"rewardQuantity"`
	ExpReward      int      `json:"expReward,omitempty"`
	CoinReward     int      `json:"coinReward,omitempty"`
	Disease        []string `json:"disease,omitempty"`
	// Coins under the pot: CoinValue 0 disables them.
	CoinValue           int   `json:"coinValue,omitempty"`
	CoinIntervalSeconds int64 `json:"coinIntervalSeconds,omitempty"`
	// CoinMaxPending caps total production per plant. The JSON key is retained for existing catalogs.
	CoinMaxPending int `json:"coinMaxPending,omitempty"`
}

const flowerCatalogFileName = "flower_catalog.json"

const (
	flowerCatalogStorageCollection = "catalog"
	flowerCatalogStorageKey        = "flower_catalog"
	flowerCatalogStorageUserID     = ""
)

var errFlowerCatalogStorageNotFound = errors.New("flower catalog storage not found")

type flowerCatalogConfig struct {
	Flowers []FlowerDefinition `json:"flowers"`
}

var flowerDefinitions []FlowerDefinition
var flowerDefinitionBySeed = buildFlowerDefinitionBySeed(flowerDefinitions)

func init() {
	_ = loadFlowerDefinitions()
}

func loadFlowerDefinitions() error {
	path, err := resolveFlowerCatalogPath()
	if err != nil {
		return err
	}
	return loadFlowerDefinitionsFromFile(path)
}

func resolveFlowerCatalogPath() (string, error) {
	if path := strings.TrimSpace(os.Getenv("FLOWER_CATALOG_PATH")); path != "" {
		return path, nil
	}

	candidates := []string{
		flowerCatalogFileName,
		filepath.Join("modules", flowerCatalogFileName),
		filepath.Join("/nakama/data/modules", flowerCatalogFileName),
		filepath.Join("/nakama/data", flowerCatalogFileName),
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found", flowerCatalogFileName)
}

func loadFlowerDefinitionsFromFile(path string) error {
	_, defs, err := readFlowerDefinitionsFile(path)
	if err != nil {
		return err
	}
	setFlowerDefinitions(defs)
	return nil
}

func readFlowerDefinitionsFile(path string) ([]byte, []FlowerDefinition, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read flower catalog %q: %w", path, err)
	}
	defs, err := parseFlowerDefinitions(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("parse flower catalog %q: %w", path, err)
	}
	return raw, defs, nil
}

func loadFlowerDefinitionsFromStorage(ctx context.Context, nk runtime.NakamaModule) error {
	defs, err := readFlowerDefinitionsFromStorage(ctx, nk)
	if err != nil {
		return err
	}
	setFlowerDefinitions(defs)
	return nil
}

func bootstrapFlowerDefinitionsStorage(ctx context.Context, nk runtime.NakamaModule) error {
	storageDefs, err := readFlowerDefinitionsFromStorage(ctx, nk)
	if err == nil {
		path, fileErr := resolveFlowerCatalogPath()
		if fileErr == nil {
			raw, fileDefs, fileErr := readFlowerDefinitionsFile(path)
			if fileErr == nil && (flowerDefinitionsNeedExpRewardRefresh(storageDefs, fileDefs) || flowerDefinitionsNeedCoinRewardRefresh(storageDefs, fileDefs) || flowerDefinitionsNeedCoinRefresh(storageDefs, fileDefs)) {
				if err := writeFlowerDefinitionsStorage(ctx, nk, string(raw)); err != nil {
					return err
				}
				setFlowerDefinitions(fileDefs)
				return nil
			}
		}

		setFlowerDefinitions(storageDefs)
		return nil
	} else if !errors.Is(err, errFlowerCatalogStorageNotFound) {
		return err
	}

	path, err := resolveFlowerCatalogPath()
	if err != nil {
		return err
	}
	raw, _, err := readFlowerDefinitionsFile(path)
	if err != nil {
		return err
	}

	if err := writeFlowerDefinitionsStorage(ctx, nk, string(raw)); err != nil {
		return err
	}

	return loadFlowerDefinitionsFromStorage(ctx, nk)
}

func writeFlowerDefinitionsStorage(ctx context.Context, nk runtime.NakamaModule, value string) error {
	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection:      flowerCatalogStorageCollection,
			Key:             flowerCatalogStorageKey,
			UserID:          flowerCatalogStorageUserID,
			Value:           value,
			Version:         "",
			PermissionRead:  2,
			PermissionWrite: 0,
		},
	}); err != nil {
		return fmt.Errorf("write flower catalog storage: %w", err)
	}
	return nil
}

func flowerDefinitionsNeedExpRewardRefresh(storageDefs []FlowerDefinition, fileDefs []FlowerDefinition) bool {
	fileExpRewardBySeed := make(map[string]int, len(fileDefs))
	for _, def := range fileDefs {
		if def.ExpReward > 0 {
			fileExpRewardBySeed[def.SeedItemID] = def.ExpReward
		}
	}

	for _, def := range storageDefs {
		if def.ExpReward > 0 {
			continue
		}
		if fileExpRewardBySeed[def.SeedItemID] > 0 {
			return true
		}
	}
	return false
}

func flowerDefinitionsNeedCoinRewardRefresh(storageDefs []FlowerDefinition, fileDefs []FlowerDefinition) bool {
	fileCoinRewardBySeed := make(map[string]int, len(fileDefs))
	for _, def := range fileDefs {
		if def.CoinReward > 0 {
			fileCoinRewardBySeed[def.SeedItemID] = def.CoinReward
		}
	}

	for _, def := range storageDefs {
		if def.CoinReward > 0 {
			continue
		}
		if fileCoinRewardBySeed[def.SeedItemID] > 0 {
			return true
		}
	}
	return false
}

func readFlowerDefinitionsFromStorage(ctx context.Context, nk runtime.NakamaModule) ([]FlowerDefinition, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{
		{
			Collection: flowerCatalogStorageCollection,
			Key:        flowerCatalogStorageKey,
			UserID:     flowerCatalogStorageUserID,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("read flower catalog storage: %w", err)
	}
	if len(objs) == 0 {
		return nil, fmt.Errorf("%w: %s/%s", errFlowerCatalogStorageNotFound, flowerCatalogStorageCollection, flowerCatalogStorageKey)
	}

	defs, err := parseFlowerDefinitions([]byte(objs[0].GetValue()))
	if err != nil {
		return nil, fmt.Errorf("parse flower catalog storage: %w", err)
	}
	return defs, nil
}

func parseFlowerDefinitions(raw []byte) ([]FlowerDefinition, error) {
	var config flowerCatalogConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		var defs []FlowerDefinition
		if arrayErr := json.Unmarshal(raw, &defs); arrayErr != nil {
			return nil, err
		}
		config.Flowers = defs
	}
	return validateFlowerDefinitions(config.Flowers)
}

func validateFlowerDefinitions(defs []FlowerDefinition) ([]FlowerDefinition, error) {
	if len(defs) == 0 {
		return nil, errors.New("flowers must contain at least one definition")
	}

	out := make([]FlowerDefinition, 0, len(defs))
	seenSeeds := make(map[string]struct{}, len(defs))
	for i, def := range defs {
		def.SeedItemID = strings.TrimSpace(def.SeedItemID)
		def.FlowerItemID = strings.TrimSpace(def.FlowerItemID)
		def.RewardItemID = strings.TrimSpace(def.RewardItemID)
		def.Disease = normalizeDiseaseTypes(def.Disease)

		if def.SeedItemID == "" {
			return nil, fmt.Errorf("flowers[%d].seedItemId is required", i)
		}
		if def.FlowerItemID == "" {
			return nil, fmt.Errorf("flowers[%d].flowerItemId is required", i)
		}
		if def.GrowSeconds < 1 {
			return nil, fmt.Errorf("flowers[%d].growSeconds must be greater than 0", i)
		}
		if def.RewardItemID == "" {
			return nil, fmt.Errorf("flowers[%d].rewardItemId is required", i)
		}
		if def.RewardQuantity < 1 {
			return nil, fmt.Errorf("flowers[%d].rewardQuantity must be greater than 0", i)
		}
		if def.ExpReward < 0 {
			return nil, fmt.Errorf("flowers[%d].expReward cannot be negative", i)
		}
		if def.CoinReward < 0 {
			return nil, fmt.Errorf("flowers[%d].coinReward cannot be negative", i)
		}
		if def.CoinValue < 0 {
			return nil, fmt.Errorf("flowers[%d].coinValue cannot be negative", i)
		}
		if def.CoinIntervalSeconds < 0 {
			return nil, fmt.Errorf("flowers[%d].coinIntervalSeconds cannot be negative", i)
		}
		if def.CoinMaxPending < 0 {
			return nil, fmt.Errorf("flowers[%d].coinMaxPending cannot be negative", i)
		}
		if def.CoinValue > 0 {
			if def.CoinIntervalSeconds == 0 {
				def.CoinIntervalSeconds = defaultCoinIntervalSeconds
			}
			if def.CoinMaxPending == 0 {
				def.CoinMaxPending = defaultCoinMaxPending
			}
		}
		if _, ok := seenSeeds[def.SeedItemID]; ok {
			return nil, fmt.Errorf("duplicate seedItemId %q", def.SeedItemID)
		}

		seenSeeds[def.SeedItemID] = struct{}{}
		out = append(out, def)
	}
	return out, nil
}

func normalizeDiseaseTypes(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, diseaseType := range in {
		diseaseType = strings.TrimSpace(diseaseType)
		if diseaseType == "" {
			continue
		}
		if _, ok := seen[diseaseType]; ok {
			continue
		}
		seen[diseaseType] = struct{}{}
		out = append(out, diseaseType)
	}
	return out
}

func validateFlowerDiseaseReferences(defs []FlowerDefinition) error {
	known := make(map[string]bool, len(diseaseDefinitions))
	for _, disease := range diseaseDefinitions {
		known[disease.Type] = true
	}
	for _, flower := range defs {
		for _, diseaseType := range flower.Disease {
			if !known[diseaseType] {
				return fmt.Errorf("seed %q references undefined disease %q; update flower_catalog.json and call reload_master_data, or define this species in diseaseDefinitions", flower.SeedItemID, diseaseType)
			}
		}
	}
	return nil
}

func setFlowerDefinitions(defs []FlowerDefinition) {
	masterDataMu.Lock()
	defer masterDataMu.Unlock()
	setFlowerDefinitionsLocked(defs)
}

func setFlowerDefinitionsLocked(defs []FlowerDefinition) {
	flowerDefinitions = append([]FlowerDefinition(nil), defs...)
	flowerDefinitionBySeed = buildFlowerDefinitionBySeed(flowerDefinitions)
}

func buildFlowerDefinitionBySeed(defs []FlowerDefinition) map[string]FlowerDefinition {
	out := make(map[string]FlowerDefinition, len(defs))
	for _, def := range defs {
		seedID := strings.TrimSpace(def.SeedItemID)
		if seedID == "" {
			continue
		}
		def.SeedItemID = seedID
		def.FlowerItemID = strings.TrimSpace(def.FlowerItemID)
		def.RewardItemID = strings.TrimSpace(def.RewardItemID)
		out[seedID] = def
	}
	return out
}

func listFlowerDefinitions() []FlowerDefinition {
	masterDataMu.RLock()
	defer masterDataMu.RUnlock()
	out := append([]FlowerDefinition(nil), flowerDefinitions...)
	sort.Slice(out, func(i, j int) bool {
		return out[i].SeedItemID < out[j].SeedItemID
	})
	return out
}

func flowerDefinitionForSeed(seedItemID string) (FlowerDefinition, error) {
	masterDataMu.RLock()
	defer masterDataMu.RUnlock()
	seedID := strings.TrimSpace(seedItemID)
	if seedID == "" {
		return FlowerDefinition{}, runtime.NewError("seedItemId is required", 3)
	}
	def, ok := flowerDefinitionBySeed[seedID]
	if !ok {
		return FlowerDefinition{}, runtime.NewError("unknown seed item", 3)
	}
	if def.GrowSeconds < 1 {
		return FlowerDefinition{}, runtime.NewError("invalid flower growSeconds", 13)
	}
	if def.RewardItemID == "" || def.RewardQuantity < 1 {
		return FlowerDefinition{}, runtime.NewError("invalid flower reward", 13)
	}
	return def, nil
}

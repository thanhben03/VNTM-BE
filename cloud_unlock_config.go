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

const (
	cloudUnlockConfigFileName          = "cloud_unlock_config.json"
	cloudUnlockConfigStorageCollection = "catalog"
	cloudUnlockConfigStorageKey        = "cloud_unlock_config"
	cloudUnlockConfigStorageUserID     = ""
	defaultMaxCloudLayers              = 12
)

type CloudUnlockItemRequirement struct {
	ItemID   string `json:"itemId"`
	Quantity int    `json:"quantity"`
}

type CloudLayerUnlockRule struct {
	LayerNumber   int                          `json:"layerNumber"`
	RequiredLevel int                          `json:"requiredLevel"`
	RequiredItems []CloudUnlockItemRequirement `json:"requiredItems"`
}

type CloudUnlockConfig struct {
	MaxLayers int                    `json:"maxLayers"`
	Layers    []CloudLayerUnlockRule `json:"layers"`
}

var activeCloudUnlockConfig = defaultCloudUnlockConfig()
var errCloudUnlockConfigStorageNotFound = errors.New("cloud unlock config storage not found")

func init() {
	_ = loadCloudUnlockConfig()
}

func defaultCloudUnlockConfig() CloudUnlockConfig {
	rules := make([]CloudLayerUnlockRule, 0, defaultMaxCloudLayers-1)
	for layer := 2; layer <= defaultMaxCloudLayers; layer++ {
		rules = append(rules, CloudLayerUnlockRule{
			LayerNumber:   layer,
			RequiredLevel: (layer - 1) * 2,
			RequiredItems: []CloudUnlockItemRequirement{
				{ItemID: "vienngocthan", Quantity: 1},
			},
		})
	}
	return CloudUnlockConfig{
		MaxLayers: defaultMaxCloudLayers,
		Layers:    rules,
	}
}

func loadCloudUnlockConfig() error {
	path, err := resolveCloudUnlockConfigPath()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read cloud unlock config %q: %w", path, err)
	}
	cfg, err := parseCloudUnlockConfig(raw)
	if err != nil {
		return fmt.Errorf("parse cloud unlock config %q: %w", path, err)
	}
	setCloudUnlockConfig(cfg)
	return nil
}

func resolveCloudUnlockConfigPath() (string, error) {
	if path := strings.TrimSpace(os.Getenv("CLOUD_UNLOCK_CONFIG_PATH")); path != "" {
		return path, nil
	}
	candidates := []string{
		cloudUnlockConfigFileName,
		filepath.Join("modules", cloudUnlockConfigFileName),
		filepath.Join("/nakama/data/modules", cloudUnlockConfigFileName),
		filepath.Join("/nakama/data", cloudUnlockConfigFileName),
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found", cloudUnlockConfigFileName)
}

func bootstrapCloudUnlockConfig(ctx context.Context, nk runtime.NakamaModule) error {
	if err := loadCloudUnlockConfigFromStorage(ctx, nk); err == nil {
		return nil
	} else if !errors.Is(err, errCloudUnlockConfigStorageNotFound) {
		return err
	}

	path, err := resolveCloudUnlockConfigPath()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read cloud unlock config %q: %w", path, err)
	}
	if _, err := parseCloudUnlockConfig(raw); err != nil {
		return fmt.Errorf("parse cloud unlock config %q: %w", path, err)
	}

	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection:      cloudUnlockConfigStorageCollection,
			Key:             cloudUnlockConfigStorageKey,
			UserID:          cloudUnlockConfigStorageUserID,
			Value:           string(raw),
			Version:         "",
			PermissionRead:  2,
			PermissionWrite: 0,
		},
	}); err != nil {
		return fmt.Errorf("write cloud unlock config storage: %w", err)
	}

	return loadCloudUnlockConfigFromStorage(ctx, nk)
}

func loadCloudUnlockConfigFromStorage(ctx context.Context, nk runtime.NakamaModule) error {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{
		{
			Collection: cloudUnlockConfigStorageCollection,
			Key:        cloudUnlockConfigStorageKey,
			UserID:     cloudUnlockConfigStorageUserID,
		},
	})
	if err != nil {
		return fmt.Errorf("read cloud unlock config storage: %w", err)
	}
	if len(objs) == 0 {
		return fmt.Errorf("%w: %s/%s", errCloudUnlockConfigStorageNotFound, cloudUnlockConfigStorageCollection, cloudUnlockConfigStorageKey)
	}
	cfg, err := parseCloudUnlockConfig([]byte(objs[0].GetValue()))
	if err != nil {
		return fmt.Errorf("parse cloud unlock config storage: %w", err)
	}
	setCloudUnlockConfig(cfg)
	return nil
}

func parseCloudUnlockConfig(raw []byte) (CloudUnlockConfig, error) {
	var cfg CloudUnlockConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return CloudUnlockConfig{}, err
	}
	if cfg.MaxLayers < 2 {
		return CloudUnlockConfig{}, errors.New("maxLayers must be at least 2")
	}
	if len(cfg.Layers) == 0 {
		return CloudUnlockConfig{}, errors.New("layers must contain at least one rule")
	}

	byLayer := make(map[int]CloudLayerUnlockRule, len(cfg.Layers))
	for i, rule := range cfg.Layers {
		if rule.LayerNumber < 2 || rule.LayerNumber > cfg.MaxLayers {
			return CloudUnlockConfig{}, fmt.Errorf("layers[%d].layerNumber must be between 2 and %d", i, cfg.MaxLayers)
		}
		if _, dup := byLayer[rule.LayerNumber]; dup {
			return CloudUnlockConfig{}, fmt.Errorf("duplicate layerNumber %d", rule.LayerNumber)
		}
		if rule.RequiredLevel < 1 {
			return CloudUnlockConfig{}, fmt.Errorf("layers[%d].requiredLevel must be at least 1", i)
		}
		if len(rule.RequiredItems) == 0 {
			return CloudUnlockConfig{}, fmt.Errorf("layers[%d].requiredItems must contain at least one item", i)
		}

		seenItems := make(map[string]struct{}, len(rule.RequiredItems))
		items := make([]CloudUnlockItemRequirement, 0, len(rule.RequiredItems))
		for j, req := range rule.RequiredItems {
			itemID := strings.TrimSpace(req.ItemID)
			if itemID == "" {
				return CloudUnlockConfig{}, fmt.Errorf("layers[%d].requiredItems[%d].itemId is required", i, j)
			}
			if req.Quantity < 1 {
				return CloudUnlockConfig{}, fmt.Errorf("layers[%d].requiredItems[%d].quantity must be positive", i, j)
			}
			if _, dup := seenItems[itemID]; dup {
				return CloudUnlockConfig{}, fmt.Errorf("layers[%d].requiredItems has duplicate itemId %q", i, itemID)
			}
			seenItems[itemID] = struct{}{}
			items = append(items, CloudUnlockItemRequirement{
				ItemID:   itemID,
				Quantity: req.Quantity,
			})
		}

		byLayer[rule.LayerNumber] = CloudLayerUnlockRule{
			LayerNumber:   rule.LayerNumber,
			RequiredLevel: rule.RequiredLevel,
			RequiredItems: items,
		}
	}

	outLayers := make([]CloudLayerUnlockRule, 0, cfg.MaxLayers-1)
	for layer := 2; layer <= cfg.MaxLayers; layer++ {
		rule, ok := byLayer[layer]
		if !ok {
			return CloudUnlockConfig{}, fmt.Errorf("missing unlock rule for layer %d", layer)
		}
		outLayers = append(outLayers, rule)
	}
	sort.Slice(outLayers, func(i, j int) bool { return outLayers[i].LayerNumber < outLayers[j].LayerNumber })

	return CloudUnlockConfig{
		MaxLayers: cfg.MaxLayers,
		Layers:    outLayers,
	}, nil
}

func cloneCloudUnlockConfig(cfg CloudUnlockConfig) CloudUnlockConfig {
	out := CloudUnlockConfig{
		MaxLayers: cfg.MaxLayers,
		Layers:    make([]CloudLayerUnlockRule, len(cfg.Layers)),
	}
	for i, rule := range cfg.Layers {
		items := make([]CloudUnlockItemRequirement, len(rule.RequiredItems))
		copy(items, rule.RequiredItems)
		out.Layers[i] = CloudLayerUnlockRule{
			LayerNumber:   rule.LayerNumber,
			RequiredLevel: rule.RequiredLevel,
			RequiredItems: items,
		}
	}
	return out
}

func setCloudUnlockConfig(cfg CloudUnlockConfig) {
	masterDataMu.Lock()
	defer masterDataMu.Unlock()
	activeCloudUnlockConfig = cloneCloudUnlockConfig(cfg)
}

func getCloudUnlockConfig() CloudUnlockConfig {
	masterDataMu.RLock()
	defer masterDataMu.RUnlock()
	return cloneCloudUnlockConfig(activeCloudUnlockConfig)
}

func cloudUnlockRuleForLayer(cfg CloudUnlockConfig, layerNumber int) (CloudLayerUnlockRule, bool) {
	for _, rule := range cfg.Layers {
		if rule.LayerNumber == layerNumber {
			return rule, true
		}
	}
	return CloudLayerUnlockRule{}, false
}

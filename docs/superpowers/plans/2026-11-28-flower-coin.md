# Flower Coin BE Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Server-side coin dưới chậu: tính lười coin đang chờ theo thời gian, RPC nhặt 1 coin, thu hoạch gom hết coin, cộng wallet `coin` theo `coinValue` từng hoa.

**Architecture:** Trạng thái coin là 3 trường trên `PotPlant`; một hàm thuần tính snapshot từ `now`. Response garden được "decorate" bản sao với `coins` (không lưu). Ghi garden + wallet bằng một `nk.MultiUpdate`.

**Tech Stack:** Go, Nakama runtime (`nakama-common`), `go test`.

**Spec:** `docs/superpowers/specs/2026-11-28-flower-coin-design.md`

## Global Constraints

- Mặc định: `coinIntervalSeconds = 5`, `coinMaxPending = 10`; `coinValue = 0` nghĩa là không sinh coin.
- Wallet key: `shopCurrencyCoin` (`"coin"`). Metadata `source`: `"collect_flower_coin"` / `"harvest_plant_in_pot"`.
- Mã lỗi: tham số sai 3, `plant changed` 9, lưu lỗi 13 với thông báo `failed to save (retry)`.
- Không ghi trường `coins` vào storage.
- 3 test đang fail sẵn trước khi bắt đầu (`TestFertilizerShopCatalogAndDetail`, `TestPetCatalogValidation`, `TestPetCatalogRPCRequiresSession`) — ngoài phạm vi, không sửa; "test xanh" nghĩa là không thêm fail mới.

## Review Focus

1. Retry `collect_flower_coin` sau timeout (cùng `expectedCollected`) không được cộng tiền lần hai → test trong Task 3.
2. `coins` lọt vào storage khi RPC decorate rồi ghi → test trong Task 2 (snapshot storage không chứa `"coins"`).
3. Cây được bón phân (`GrowthReductionSeconds` lẻ) → `readyAt` làm tròn lên, không sinh coin sớm → test trong Task 1.
4. Thu hoạch khi 0 coin không gửi wallet changeset rỗng → test trong Task 4.
5. Nhặt coin trên slot đã trồng cây mới (`plantedAt` cũ) bị từ chối, không ghi → test trong Task 3.

---

### Task 1: Catalog + logic coin thuần

**Files:**
- Modify: `flower_catalog.go` (struct `FlowerDefinition`, `validateFlowerDefinitions`, refresh ở dòng ~112)
- Modify: `flower_catalog.json` (thêm `"coinValue": 1` cho cả 27 hoa)
- Modify: `player_garden.go` (3 trường mới trên `PotPlant`; tách `plantReadyAt`)
- Create: `flower_coin.go`
- Test: `flower_coin_test.go`, `flower_catalog_test.go`

**Interfaces:**
- Produces:
  - `FlowerDefinition.CoinValue int \`json:"coinValue,omitempty"\``, `CoinIntervalSeconds int64 \`json:"coinIntervalSeconds,omitempty"\``, `CoinMaxPending int \`json:"coinMaxPending,omitempty"\``
  - `PotPlant.CoinBanked int`, `CoinAccrualAt int64`, `CoinCollected int` (json `coinBanked`, `coinAccrualAt`, `coinCollected`, omitempty); `PotPlant.Coins *PlantCoinState \`json:"coins,omitempty"\``
  - `type PlantCoinState struct { Available int; NextAt int64; Value int; Max int; IntervalSeconds int64; Collected int }` (json `available,nextAt,value,max,intervalSeconds,collected`)
  - `func plantReadyAt(plant *PotPlant, def FlowerDefinition) float64`
  - `func computeCoinState(plant *PotPlant, def FlowerDefinition, now int64) PlantCoinState`
  - `func collectOneCoin(plant *PotPlant, def FlowerDefinition, now int64) error` — lỗi `runtime.NewError("no coin available", 9)`
  - `func collectAllCoins(plant *PotPlant, def FlowerDefinition, now int64) int` — trả số coin, cập nhật `CoinCollected += n`
  - `func flowerDefinitionsNeedCoinRefresh(storageDefs, fileDefs []FlowerDefinition) bool`

- [ ] **Step 1: Viết test thất bại** (`flower_coin_test.go`, def `{GrowSeconds:60, CoinValue:3, CoinIntervalSeconds:5, CoinMaxPending:10}`, cây `GrowthStartedAt:1000, Health:100` → readyAt 1060)

```go
func TestComputeCoinState(t *testing.T) {
	cases := []struct{ name string; now int64; mutate func(*PotPlant); def func(*FlowerDefinition); want, wantNext int64 }{
		{"not ready", 1059, nil, nil, 0, 0},
		{"just ready", 1060, nil, nil, 0, 1065},
		{"one", 1065, nil, nil, 1, 1070},
		{"nine", 1104, nil, nil, 8, 1105},
		{"full", 1110, nil, nil, 10, 0},
		{"capped", 99999, nil, nil, 10, 0},
		{"dead", 1110, func(p *PotPlant) { p.Health = 0 }, nil, 0, 0},
		{"unwatered", 1110, func(p *PotPlant) { p.GrowthStartedAt = 0 }, nil, 0, 0},
		{"no coin flower", 1110, nil, func(d *FlowerDefinition) { d.CoinValue = 0 }, 0, 0},
		{"fertilized rounds up", 1050, func(p *PotPlant) { p.GrowthReductionSeconds = 14.5 }, nil, 0, 1051}, // readyAt 1045.5 → start 1046
	}
	// assert state.Available == want, state.NextAt == wantNext, state.Value == def.CoinValue
}

func TestCollectOneCoinKeepsScheduleWhenNotFull(t *testing.T)  // now 1072 (2 coin, r=2): sau collect computeCoinState(1072).Available==1, NextAt==1075, CoinCollected==1
func TestCollectOneCoinRestartsCycleWhenFull(t *testing.T)     // now 2000 (10 coin): sau collect Available==9 tại 2000 và 2004, ==10 tại 2005
func TestCollectOneCoinRejectsEmpty(t *testing.T)              // now 1062: lỗi, plant không đổi
func TestCollectAllCoins(t *testing.T)                         // now 1110: trả 10, CoinCollected==10; now 1062: trả 0
```

Trong `flower_catalog_test.go`: `TestValidateFlowerCoinFields` — `coinValue:2` không có interval/max → được 5 và 10; `coinValue:-1`, `coinIntervalSeconds:-1`, `coinMaxPending:-1` → lỗi; `TestFlowerDefinitionsNeedCoinRefresh` — storage `CoinValue:0`, file `CoinValue:1` cùng seed → true; cả hai có coin → false.

- [ ] **Step 2: Chạy, xác nhận fail**

Run: `go test -run 'Coin' ./...`  Expected: FAIL (undefined: computeCoinState…)

- [ ] **Step 3: Cài đặt**
- `validateFlowerDefinitions`: lỗi khi bất kỳ trường coin < 0; khi `CoinValue > 0` điền mặc định cho trường bằng 0.
- Caller dòng ~112: `flowerDefinitionsNeedExpRewardRefresh(...) || flowerDefinitionsNeedCoinRefresh(...)`.
- `plantReadyAt` = `float64(GrowthStartedAt+def.GrowSeconds) - GrowthReductionSeconds`; dùng lại trong `gardenHarvestPlant`.
- `computeCoinState`: `start = CoinAccrualAt` nếu > 0, ngược lại `int64(math.Ceil(plantReadyAt))`; thuật toán theo spec mục "Trạng thái trên PotPlant". Luôn điền `Value/Max/IntervalSeconds/Collected` từ def/plant.
- `collectOneCoin`: theo spec (`n == max` → `CoinAccrualAt = now`, ngược lại `now - r`).
- `collectAllCoins`: `CoinCollected += n`; không cần reset banked vì cây bị xóa ngay sau.
- `flower_catalog.json`: chèn `"coinValue": 1,` sau mỗi dòng `"expReward"`.

- [ ] **Step 4: Chạy test** — Run: `go test ./...` Expected: chỉ còn 3 fail có sẵn.

- [ ] **Step 5: Commit** — `git add flower_catalog.go flower_catalog.json player_garden.go flower_coin.go flower_coin_test.go flower_catalog_test.go && git commit -m "feat(coin): add flower coin catalog fields and accrual logic"`

### Task 2: Decorate `coins` trong mọi response garden

**Files:**
- Modify: `flower_coin.go`, `garden_rpc.go` (mọi chỗ `out := ...Garden: gardenCopy` và `GetPlayerGardenRPC`), `fertilizer_rpc.go:162`
- Test: `flower_coin_test.go`

**Interfaces:**
- Consumes: `computeCoinState`, `flowerDefinitionForSeed`
- Produces: `func decorateGardenCoins(g PlayerGarden, now int64) PlayerGarden` — trả bản sao sâu (copy `Placements` và từng `*PotPlant`), gán `Plant.Coins` cho cây có def hợp lệ; bỏ qua seed không có trong catalog.

- [ ] **Step 1: Test thất bại** — `TestDecorateGardenCoinsDoesNotMutate`: garden có cây ready 10 coin; `out := decorateGardenCoins(g, now)` → `out...Plant.Coins.Available == 10`, `g...Plant.Coins == nil`. `TestGetPlayerGardenRPCIncludesCoins`: dùng `harvestBugStorage` với garden ready → response JSON có `"coins":{"available":`; mọi `store.writes` (nếu có) không chứa chuỗi `"coins"`.
- [ ] **Step 2: Chạy** `go test -run 'Decorate|GetPlayerGardenRPCIncludesCoins' ./...` → FAIL.
- [ ] **Step 3: Cài đặt** `decorateGardenCoins`; áp dụng ngay trước `json.Marshal(out)` ở mọi response có garden (sau khi đã ghi storage), dùng cùng `now` của RPC.
- [ ] **Step 4: Chạy** `go test ./...` → chỉ 3 fail có sẵn.
- [ ] **Step 5: Commit** `feat(coin): include computed coin state in garden responses`

### Task 3: RPC `collect_flower_coin`

**Files:**
- Create: `flower_coin_rpc.go`
- Modify: `main.go` (đăng ký sau `harvest_plant_in_pot`)
- Test: `flower_coin_rpc_test.go`

**Interfaces:**
- Consumes: `collectOneCoin`, `computeCoinState`, `decorateGardenCoins`, `readPlayerResources`, `applyWalletToResources`, `decoratePlayerResources`
- Produces: `func CollectFlowerCoinRPC(ctx, logger, db, nk, payload string) (string, error)`; payload `{slotId string, plantedAt int64, expectedCollected int}`; response `collectFlowerCoinResponse{Granted int \`json:"granted"\`; Garden PlayerGarden; Resources PlayerResources}`.

- [ ] **Step 1: Test thất bại** — fake `coinStore` nhúng `harvestBugStorage`, thêm `MultiUpdate` ghi lại `writes`/`wallets`, áp value vào `objects`, trả `Updated: {"coin": 100 + changeset}`; `conflict` → lỗi. Bảng test `TestCollectFlowerCoinRPC`:
  - `success`: 10 coin, `coinValue 3`, `expectedCollected 0` → `granted 3`, `wallets[0].Changeset["coin"] == 3`, write garden `Version == "g1"`, garden persisted `coinCollected == 1`, response `coins.available == 9`.
  - `retry`: plant đã `CoinCollected: 1`, gửi `expectedCollected 0` → `granted 0`, không gọi MultiUpdate.
  - `stale plant`: `plantedAt` khác → lỗi, không ghi.
  - `future expected`: `expectedCollected 5` khi server 0 → lỗi code 3, không ghi.
  - `empty`: cây chưa ready → lỗi, không ghi.
  - `conflict`: MultiUpdate lỗi → lỗi, `objects` không đổi.
- [ ] **Step 2: Chạy** `go test -run CollectFlowerCoin ./...` → FAIL.
- [ ] **Step 3: Cài đặt** — đọc garden (+ version), `updateGardenDiseaseState(&copy, now)`, tìm cây, kiểm `plantedAt`, so `expectedCollected` (lớn hơn server → lỗi 3; nhỏ hơn → trả snapshot `granted 0`), `collectOneCoin`, `MultiUpdate(garden write với version, wallet {coin: +coinValue, metadata source/slotId/seedItemId})`, đọc resources (`readPlayerResources`) rồi `applyWalletToResources` với `walletResults[0].Updated`. Đăng ký `"collect_flower_coin"` trong `main.go`.
- [ ] **Step 4: Chạy** `go test ./...` → chỉ 3 fail có sẵn; `go vet ./...` sạch.
- [ ] **Step 5: Commit** `feat(coin): add collect_flower_coin RPC`

### Task 4: Thu hoạch gom toàn bộ coin

**Files:**
- Modify: `garden_rpc.go` (`harvestPlantPayload`, `harvestPlantResponse`, `HarvestPlantInPotRPC`)
- Modify: `harvest_bug_test.go` (fake cần `MultiUpdate`)
- Test: `flower_coin_rpc_test.go`

**Interfaces:**
- Consumes: `collectAllCoins`, `coinStore` fake (Task 3)
- Produces: `harvestPlantPayload.PlantedAt int64 \`json:"plantedAt,omitempty"\``; `harvestPlantResponse.CoinReward *harvestCoinReward \`json:"coinReward,omitempty"\``; `type harvestCoinReward struct { Count int \`json:"count"\`; Amount int \`json:"amount"\` }`.

- [ ] **Step 1: Test thất bại** — `TestHarvestCollectsAllCoins`: cây ready lâu (10 coin), `coinValue 3` → response `coinReward {10, 30}`, `wallets[0].Changeset["coin"] == 30`, 3 storage writes vẫn có version `i1/g1/r1`. Trường hợp cây vừa ready (0 coin) → `coinReward` nil, `wallets` rỗng. `plantedAt` sai → lỗi, không ghi. Cập nhật `harvestBugStorage` thêm `MultiUpdate` ủy quyền sang `StorageWrite` để `TestHarvestBugRewardAtomicAndFree` vẫn chạy.
- [ ] **Step 2: Chạy** `go test -run 'Harvest' ./...` → FAIL.
- [ ] **Step 3: Cài đặt** — trước `gardenHarvestPlant`, nếu `PlantedAt > 0` và khác cây hiện tại → `runtime.NewError("plant changed", 9)`. Sau `updateGardenDiseaseState`, gọi `collectAllCoins` trên plant (cần def + now; tách logic trong `gardenHarvestPlant` để trả thêm `coinCount`, hoặc tính trong RPC trước khi gọi — chọn tính trong `gardenHarvestPlant` và thêm `CoinCount int` vào `harvestReward` với `json:"-"`). Đổi `StorageWrite` sang `MultiUpdate` với cùng 3 write, wallet update chỉ khi `amount > 0`; áp `walletResults` vào resources như shop.
- [ ] **Step 4: Chạy** `go test ./...` và `go vet ./...` → chỉ 3 fail có sẵn.
- [ ] **Step 5: Commit** `feat(coin): grant pending coins on harvest`

### Task 5: Tài liệu

**Files:** Modify `README.md` (mục mới "Flower coins": trường catalog, RPC `collect_flower_coin`, `coinReward`, cần `reload_master_data` hoặc refresh khi khởi động).

- [ ] **Step 1:** Viết mục README ngắn.
- [ ] **Step 2:** `go test ./...` lần cuối.
- [ ] **Step 3: Commit** `docs(coin): document flower coin catalog and RPCs`

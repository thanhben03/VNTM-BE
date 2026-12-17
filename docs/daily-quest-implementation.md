# Tài liệu Thiết kế & Triển khai Chức năng Nhiệm vụ Hàng ngày (Client + BE)

- **Ngày tạo:** 16/12/2026
- **Phạm vi:** Backend Go/Nakama (`D:\UnityProject\vntm-be`) và Client Unity (`D:\UnityProject\vntm`)
- **Tham chiếu giao diện:** Popup "Nhiệm vụ hàng ngày" (tiêu đề kèm số vòng, 3 dòng nhiệm vụ kèm tiến độ, 2 ô thưởng: `Phần thưởng` và `May Mắn Nhận thêm`, nút đóng `X`)

---

## 1. Tổng quan & Yêu cầu nghiệp vụ đã chốt

1. **Cấu trúc chuỗi vòng trong ngày (`round`):**
   - Mỗi ngày người chơi đi qua chuỗi các vòng nhiệm vụ: **Nhiệm vụ hàng ngày 1 → 2 → 3 → ...** (số lượng vòng cấu hình trong master data).
   - Mỗi vòng gồm **số lượng nhiệm vụ con linh hoạt (`>= 1`) tùy cấu hình BE** trong `daily_quest_catalog.json` (hiển thị đánh số tự động `1.`, `2.`, ..., `N.`, mô tả và tiến độ `progress/target`).
   - Hoàn thành **tất cả nhiệm vụ** của vòng hiện tại thì mở khóa nút **"Nhận thưởng"**.
   - Nhận thưởng xong sẽ tự động chuyển sang vòng kế tiếp (`round + 1`) với tiến độ mới bắt đầu từ `0` (không cộng dồn phần dư của vòng trước). Hoàn thành vòng cuối thì đánh dấu xong nhiệm vụ hôm nay và chờ ngày mới.
   - **Reset hàng ngày:** vào `00:00` theo múi giờ **ICT (`UTC+7`)**, dùng chung quy ước ngày với `daily_gift_rpc.go`.

2. **Cơ chế phần thưởng & "May Mắn Nhận thêm":**
   - Khi bấm **"Nhận thưởng"** cho một vòng đã hoàn thành:
     - **Chắc chắn nhận:** `Phần thưởng` (`reward`).
     - **Ngẫu nhiên nhận thêm:** `May Mắn Nhận thêm` (`luckyReward`) theo xác suất `luckyChance` (`0.0 .. 1.0`) được tính hoàn toàn trên server bằng `crypto/rand`.
   - Các loại thưởng hỗ trợ cho cả `reward` và `luckyReward`:
     - **Vật phẩm Inventory** (`item`): hạt giống, chậu, phân bón, thuốc, decor... (cộng qua `AddInventoryItem`).
     - **Tiền tệ** (`coin`, `gem`): cộng vào Nakama Wallet qua `nk.MultiUpdate`.
     - **Kinh nghiệm** (`exp`): cộng qua `AddPlayerExp`, nếu lên cấp thì tự động trao thưởng lên cấp qua `GrantLevelUpRewards` và trả `levelUp` để client mở `LevelUpPopup`.

3. **Các nhóm hành động vườn cây theo dõi ở phiên bản đầu (v1):**
   - Trồng hạt (`plant_seed`)
   - Tưới nước (`water_plant`)
   - Bón phân (`fertilize_plant`)
   - Thu hoạch (`harvest_plant`)
   - Chữa bệnh cho cây (`treat_disease`)
   - Nhặt coin dưới chậu hoa (`collect_flower_coin`)

4. **Cấu hình Master Data:**
   - Lưu trong file `daily_quest_catalog.json` trên BE, hỗ trợ hot-reload qua RPC `reload_master_data` giống `flower_catalog.json`, `level_config.json`, `shop_catalog.json`, `pet_catalog.json`.

---

## 2. Kiến trúc tổng thể & Luồng hoạt động

```mermaid
flowchart LR
    subgraph Client ["Unity Client (vntm)"]
        HUD["HUD Button + Chấm đỏ"]
        Popup["DailyQuestPopup"]
        Svc["DailyQuestService"]
        GardenUI["Thao tác vườn (Trồng/Tưới/Bón/Thu/Chữa/Nhặt coin)"]
        Profile["PlayerProfileManager"]
    end

    subgraph BE ["Nakama Go Plugin (vntm-be)"]
        Catalog["daily_quest_catalog.json + Storage catalog/daily_quest_catalog"]
        GardenRPC["Garden / Fertilizer / FlowerCoin RPCs"]
        Hook["recordDailyQuestProgress()"]
        QuestRPC["daily_quest_get_state / daily_quest_claim"]
        Storage["Nakama Storage (daily_quest/{day}, player_state/*) + Wallet"]
    end

    GardenUI -->|"RPC vườn cây"| GardenRPC
    GardenRPC -->|"Sau khi commit vườn thành công"| Hook
    Hook -->|"Cập nhật tiến độ + trả dailyQuest summary"| Storage
    GardenRPC -->|"Response kèm dailyQuest.hasClaimable"| Svc
    Svc --> HUD

    HUD -->|"Mở popup"| Popup
    Popup -->|"daily_quest_get_state"| QuestRPC
    Popup -->|"Bấm Nhận thưởng -> daily_quest_claim"| QuestRPC
    QuestRPC -->|"Đọc catalog & MultiUpdate atomic"| Storage
    Catalog -.-> QuestRPC
    Catalog -.-> Hook
    QuestRPC -->|"state + claimResult + inventory + resources + levelUp"| Popup
    Popup -->|"Cập nhật kho, tiền, EXP, LevelUpPopup"| Profile
```

### Nguyên tắc kiến trúc quan trọng (phù hợp với `vntm-be` hiện có)
- **Server-authoritative:** Client không tự tăng tiến độ hay tự random phần thưởng may mắn. Mọi tiến độ phát sinh từ các RPC vườn cây trên server; việc roll `luckyReward` dùng `crypto/rand` trên server.
- **Snapshot vòng hiện tại theo ngày:** Khi người chơi bắt đầu vòng `N`, server lưu danh sách 3 nhiệm vụ và thông tin thưởng của vòng `N` vào record `daily_quest/{YYYY-MM-DD}`. Nếu admin chạy `reload_master_data` giữa ngày, vòng đang làm dở không bị vỡ tiến độ; cấu hình mới sẽ áp dụng từ vòng kế tiếp hoặc ngày mới.
- **Tách riêng ghi tiến độ khỏi transaction vườn cây:** Các RPC vườn cây gọi `recordDailyQuestProgress(...)` ngay sau khi commit garden/inventory/wallet thành công (có retry tối đa 3 lần khi xung đột version). Cách này tránh làm hỏng thao tác nhặt coin / tưới nước tốc độ cao khi xảy ra xung đột version ở storage nhiệm vụ, đồng thời giữ zero-write fast-path nếu hành động không khớp nhiệm vụ hiện tại.
- **Atomic claim bằng `nk.MultiUpdate`:** Khi nhận thưởng, toàn bộ thay đổi gồm `daily_quest/{day}`, `player_state/inventory`, `player_state/resources` và `Wallet` (`coin`/`gem`) được commit trong **1 lệnh `nk.MultiUpdate`** có kiểm tra `Version` (optimistic locking), đảm bảo không bao giờ cộng thưởng 2 lần.

---

## 3. Thiết kế Backend (`D:\UnityProject\vntm-be`)

### 3.1. File Master Data: `daily_quest_catalog.json`

Đặt tại `D:\UnityProject\vntm-be\daily_quest_catalog.json` (Dockerfile hiện đã có `COPY --from=builder /backend/*.json /nakama/data/modules`, nên file sẽ tự động được đóng gói khi build Docker).

#### Schema JSON mẫu (dùng `itemId` thật từ `flower_catalog.json`, `shop_catalog.json`, `daily_gifts.json`)

```json
{
  "rounds": [
    {
      "round": 1,
      "tasks": [
        {
          "taskId": "r1_plant_3",
          "action": "plant_seed",
          "target": 3,
          "description": "Trồng 3 hạt giống"
        },
        {
          "taskId": "r1_water_3",
          "action": "water_plant",
          "target": 3,
          "description": "Tưới nước 3 chậu hoa"
        },
        {
          "taskId": "r1_collect_coin_5",
          "action": "collect_flower_coin",
          "target": 5,
          "description": "Nhặt 5 coin dưới chậu hoa"
        }
      ],
      "reward": {
        "type": "item",
        "itemId": "seed_rose",
        "quantity": 3
      },
      "luckyReward": {
        "type": "item",
        "itemId": "fertilizer_15",
        "quantity": 2
      },
      "luckyChance": 0.3
    },
    {
      "round": 2,
      "tasks": [
        {
          "taskId": "r2_fertilize_2",
          "action": "fertilize_plant",
          "target": 2,
          "description": "Bón phân 2 lần"
        },
        {
          "taskId": "r2_harvest_3",
          "action": "harvest_plant",
          "target": 3,
          "description": "Thu hoạch 3 chậu hoa"
        },
        {
          "taskId": "r2_treat_1",
          "action": "treat_disease",
          "target": 1,
          "description": "Chữa bệnh cho cây 1 lần"
        }
      ],
      "reward": {
        "type": "coin",
        "quantity": 300
      },
      "luckyReward": {
        "type": "gem",
        "quantity": 5
      },
      "luckyChance": 0.25
    },
    {
      "round": 3,
      "tasks": [
        {
          "taskId": "r3_plant_rose_3",
          "action": "plant_seed",
          "filterItemId": "seed_rose",
          "target": 3,
          "description": "Trồng 3 hạt hoa hồng"
        },
        {
          "taskId": "r3_harvest_5",
          "action": "harvest_plant",
          "target": 5,
          "description": "Thu hoạch 5 chậu hoa"
        },
        {
          "taskId": "r3_collect_coin_15",
          "action": "collect_flower_coin",
          "target": 15,
          "description": "Nhặt 15 coin dưới chậu hoa"
        }
      ],
      "reward": {
        "type": "exp",
        "quantity": 100
      },
      "luckyReward": {
        "type": "item",
        "itemId": "pot_01",
        "quantity": 1
      },
      "luckyChance": 0.2
    }
  ]
}
```

#### Luật validate khi load & khi `reload_master_data`
- `len(rounds) >= 1`.
- Số `round` phải liên tiếp từ `1` đến `len(rounds)` (`rounds[i].Round == i + 1`).
- Mỗi vòng phải có ít nhất `1` nhiệm vụ (`len(tasks) >= 1`), số lượng linh hoạt tùy thiết kế của từng vòng trong `daily_quest_catalog.json`.
- Mỗi task:
  - `taskId` không rỗng, không trùng trong cùng vòng.
  - `action` thuộc danh sách hợp lệ: `plant_seed`, `water_plant`, `fertilize_plant`, `harvest_plant`, `treat_disease`, `collect_flower_coin`.
  - `target >= 1`.
  - `description` không rỗng.
  - `filterItemId` tùy chọn (rỗng = mọi vật phẩm/hạt giống; có giá trị = chỉ đếm khi khớp đúng `itemId`/`seedItemId`).
- `reward` bắt buộc hợp lệ; `luckyReward` tùy chọn:
  - `type` thuộc `{"item", "coin", "gem", "exp"}`.
  - `quantity >= 1`.
  - `type == "item"` bắt buộc `itemId != ""`; các type khác phải có `itemId == ""`.
  - `luckyChance`: nếu `luckyReward == nil` thì `luckyChance == 0`; nếu `luckyReward != nil` thì `0 < luckyChance <= 1`.

#### Tích hợp `master_data.go` & `main.go`
- Trong `daily_quest_catalog.go` (theo đúng mẫu `pet_catalog.go`):
  - `//go:embed daily_quest_catalog.json` cho bản seed mặc định.
  - `bootstrapDailyQuestCatalog(ctx, nk)`: ưu tiên đọc `Storage(collection="catalog", key="daily_quest_catalog", userID="")`; nếu chưa có thì ghi bản embed mặc định với `Version: "*"` và `PermissionRead: 2, PermissionWrite: 0`.
- Trong `master_data.go`:
  - Thêm `"daily_quest_catalog"` vào `masterDataKeys`.
  - Parse & validate bằng `parseDailyQuestCatalog(values["daily_quest_catalog"])` trước khi ghi Storage batch.
  - Thêm `"dailyQuestRounds": len(dailyQuests.Rounds)` vào `result.Counts`.
  - Gán `dailyQuestCatalog = dailyQuests` trong cùng critical section `masterDataMu.Lock()`.
- Cập nhật `README.md` mục *Hot reload master data from JSON files*: thêm `daily_quest_catalog.json` vào danh sách file cần upload trước khi gọi `reload_master_data`.

---

### 3.2. Storage & Data Models (`daily_quest.go`)

- **Collection:** `"daily_quest"`
- **Key:** `day` dạng `"YYYY-MM-DD"` theo múi giờ ICT (`UTC+7`), tái sử dụng helper chung `ictDayKey(now)` (dùng chung với `daily_gift_rpc.go`).
- **UserID:** `userID`
- **Permission:** `PermissionRead: 1`, `PermissionWrite: 0`

```go
const (
    dailyQuestCollection = "daily_quest"
    dailyQuestTaskCount  = 3
)

const (
    QuestActionPlantSeed         = "plant_seed"
    QuestActionWaterPlant        = "water_plant"
    QuestActionFertilizePlant    = "fertilize_plant"
    QuestActionHarvestPlant      = "harvest_plant"
    QuestActionTreatDisease      = "treat_disease"
    QuestActionCollectFlowerCoin = "collect_flower_coin"
)

const (
    QuestRewardTypeItem = "item"
    QuestRewardTypeCoin = "coin"
    QuestRewardTypeGem  = "gem"
    QuestRewardTypeExp  = "exp"
)

type QuestReward struct {
    Type     string `json:"type"`
    ItemID   string `json:"itemId,omitempty"`
    Quantity int    `json:"quantity"`
}

type DailyQuestTaskState struct {
    TaskID       string `json:"taskId"`
    Action       string `json:"action"`
    FilterItemID string `json:"filterItemId,omitempty"`
    Description  string `json:"description"`
    Progress     int    `json:"progress"`
    Target       int    `json:"target"`
}

type DailyQuestClaimRecord struct {
    Round          int          `json:"round"`
    Reward         QuestReward  `json:"reward"`
    LuckyTriggered bool         `json:"luckyTriggered"`
    LuckyReward    *QuestReward `json:"luckyReward,omitempty"`
}

// Lưu trong Nakama Storage: collection="daily_quest", key="YYYY-MM-DD"
type DailyQuestDayRecord struct {
    CurrentRound int                    `json:"currentRound"`
    TotalRounds  int                    `json:"totalRounds"`
    AllCompleted bool                   `json:"allCompleted"`
    Tasks        []DailyQuestTaskState  `json:"tasks"`
    Reward       QuestReward            `json:"reward"`
    LuckyReward  *QuestReward           `json:"luckyReward,omitempty"`
    LuckyChance  float64                `json:"luckyChance,omitempty"`
    LastClaim    *DailyQuestClaimRecord `json:"lastClaim,omitempty"`
}
```

#### Trạng thái trả về cho Client (`DailyQuestStateDTO`)

```go
type DailyQuestStateResponse struct {
    Day          string                `json:"day"`
    CurrentRound int                   `json:"currentRound"`
    TotalRounds  int                   `json:"totalRounds"`
    AllCompleted bool                  `json:"allCompleted"`
    CanClaim     bool                  `json:"canClaim"`
    Tasks        []DailyQuestTaskState `json:"tasks"`
    Reward       QuestReward           `json:"reward"`
    LuckyReward  *QuestReward          `json:"luckyReward,omitempty"`
    LuckyChance  float64               `json:"luckyChance,omitempty"`
    ResetAtUnix  int64                 `json:"resetAtUnix"` // 00:00 ICT ngày hôm sau (Unix seconds)
}

// Tóm tắt siêu nhẹ đính kèm trong response của các RPC vườn cây để bật chấm đỏ trên HUD
type DailyQuestSummary struct {
    Day          string `json:"day"`
    CurrentRound int    `json:"currentRound"`
    AllCompleted bool   `json:"allCompleted"`
    CanClaim     bool   `json:"canClaim"`
}
```

> **Quy tắc tính `CanClaim`:** `!record.AllCompleted && len(record.Tasks) > 0` và mọi task đều có `task.Progress >= task.Target`.

---

### 3.3. Danh sách RPC mới & Contract chi tiết

Đăng ký trong `main.go`:
- `daily_quest_get_state` → `DailyQuestGetStateRPC`
- `daily_quest_claim` → `DailyQuestClaimRPC`

#### 1) `daily_quest_get_state`
- **Request payload:** `""` hoặc `{}`
- **Xử lý:**
  1. Xác thực `userID` từ context (`code 16` nếu thiếu).
  2. Tính `day = ictDayKey(now)`.
  3. Đọc `Storage(daily_quest, day, userID)`:
     - Nếu chưa có: khởi tạo `DailyQuestDayRecord` từ vòng `1` của `dailyQuestCatalog` hiện tại và lưu vào Storage với `Version: "*"` (retry tối đa 3 lần nếu tạo song song).
     - Nếu đã có: trả trực tiếp `DailyQuestStateResponse` (đọc không ghi).
- **Response (`200`):**
```json
{
  "day": "2026-12-16",
  "currentRound": 1,
  "totalRounds": 3,
  "allCompleted": false,
  "canClaim": false,
  "tasks": [
    {
      "taskId": "r1_plant_3",
      "action": "plant_seed",
      "description": "Trồng 3 hạt giống",
      "progress": 1,
      "target": 3
    },
    {
      "taskId": "r1_water_3",
      "action": "water_plant",
      "description": "Tưới nước 3 chậu hoa",
      "progress": 3,
      "target": 3
    },
    {
      "taskId": "r1_collect_coin_5",
      "action": "collect_flower_coin",
      "description": "Nhặt 5 coin dưới chậu hoa",
      "progress": 0,
      "target": 5
    }
  ],
  "reward": {
    "type": "item",
    "itemId": "seed_rose",
    "quantity": 3
  },
  "luckyReward": {
    "type": "item",
    "itemId": "fertilizer_15",
    "quantity": 2
  },
  "luckyChance": 0.3,
  "resetAtUnix": 1797440400
}
```

#### 2) `daily_quest_claim`
- **Request payload:**
```json
{
  "day": "2026-12-16",
  "round": 1
}
```
- **Validate & Idempotency:**
  - Payload sai JSON hoặc `round < 1` → `code 3` (`"invalid daily quest claim request"`).
  - `request.Day != today` → `code 9` (`"daily quest day changed"`). Client nhận lỗi này sẽ tự gọi lại `daily_quest_get_state`.
  - **Idempotent retry:** Nếu `record.LastClaim != nil && record.LastClaim.Round == request.Round` (trường hợp request trước đã commit nhưng mất kết nối lúc trả response, client gửi retry đúng `day` và `round`): **không cộng thưởng lại**, trả về snapshot hiện tại cùng `claimResult = record.LastClaim`, `alreadyClaimed = true`, kèm `inventory` & `resources` mới nhất.
  - Nếu `record.AllCompleted` hoặc `record.CurrentRound != request.Round` → `code 9` (`"daily quest round changed"`).
  - Nếu `!canClaimDailyQuest(record)` → `code 9` (`"daily quest not completed"`).
- **Xử lý cộng thưởng & chuyển vòng (atomic trong 1 `nk.MultiUpdate`, retry tối đa 3 lần khi conflict version):**
  1. Đọc đồng thời `daily_quest/{day}`, `player_state/inventory`, `player_state/resources` (và wallet qua `readPlayerResources`).
  2. Roll `luckyTriggered`:
     - Nếu `record.LuckyReward != nil && record.LuckyChance > 0`: sinh số nguyên ngẫu nhiên trong `[0, 1_000_000)` bằng `crypto/rand`, trúng nếu `n < int64(math.Round(record.LuckyChance * 1_000_000))`.
  3. Áp dụng danh sách thưởng (`reward` + `luckyReward` nếu trúng):
     - Gom các reward `item` → `AddInventoryItem(&invCopy, r.ItemID, r.Quantity)`.
     - Gom các reward `coin` / `gem` → `walletChangeset["coin"]`, `walletChangeset["gem"]`.
     - Gom tổng `exp` → gọi `AddPlayerExp(&resourcesCopy, totalExp)` một lần duy nhất; nếu `levelUpResult.LeveledUp`, gọi `GrantLevelUpRewards(&invCopy, levelUpResult)`.
  4. Tạo `claimRecord := DailyQuestClaimRecord{Round, Reward, LuckyTriggered, LuckyReward(nếu trúng)}`.
  5. Cập nhật `record.LastClaim = &claimRecord`:
     - Tra `dailyQuestCatalog` cho vòng `record.CurrentRound + 1`:
       - Nếu tồn tại → nâng `CurrentRound = record.CurrentRound + 1`, cập nhật `TotalRounds`, khởi tạo `Tasks` mới (`Progress = 0`), `Reward`, `LuckyReward`, `LuckyChance` từ catalog.
       - Nếu không còn vòng kế tiếp → `AllCompleted = true` (giữ nguyên `Tasks` vòng cuối để UI có thể hiển thị trạng thái hoàn tất).
  6. Gọi `nk.MultiUpdate(ctx, nil, storageWrites, nil, walletUpdates, true)`:
     - `storageWrites` luôn chứa `daily_quest/{day}` (với `Version`), kèm `player_state/inventory` (với `invVer`) khi inventory đổi, kèm `player_state/resources` (với `resourcesVer`) khi `exp` đổi.
     - `walletUpdates` khi có `coin` hoặc `gem`, metadata: `{"source": "daily_quest_claim", "day": day, "round": request.Round}`.
- **Response (`200`):**
```json
{
  "state": {
    "day": "2026-12-16",
    "currentRound": 2,
    "totalRounds": 3,
    "allCompleted": false,
    "canClaim": false,
    "tasks": [ ... ],
    "reward": { "type": "coin", "quantity": 300 },
    "luckyReward": { "type": "gem", "quantity": 5 },
    "luckyChance": 0.25,
    "resetAtUnix": 1797440400
  },
  "claimResult": {
    "round": 1,
    "reward": { "type": "item", "itemId": "seed_rose", "quantity": 3 },
    "luckyTriggered": true,
    "luckyReward": { "type": "item", "itemId": "fertilizer_15", "quantity": 2 }
  },
  "alreadyClaimed": false,
  "inventory": { "items": [ ... ] },
  "resources": { "coin": 1000, "gem": 50, "level": 1, "exp": 20, "expToNextLevel": 100, "expProgress": 0.2, "unlockedCloudLayers": 1 },
  "levelUp": null
}
```

---

### 3.4. Điểm móc (Hooks) ghi tiến độ vào các RPC vườn cây hiện có

Hàm dùng chung trong `daily_quest_progress.go`:

```go
type DailyQuestEvent struct {
    Action string
    ItemID string // seedItemId hoặc itemId tùy action, dùng so khớp với task.FilterItemID
    Delta  int    // >= 1
}

func recordDailyQuestProgress(
    ctx context.Context,
    logger runtime.Logger,
    nk runtime.NakamaModule,
    userID string,
    event DailyQuestEvent,
    now time.Time,
) *DailyQuestSummary
```

#### Quy tắc xử lý bên trong `recordDailyQuestProgress`:
1. Nếu `event.Delta < 1` hoặc `userID == ""` → return `nil`.
2. Vòng lặp retry tối đa 3 lần:
   - Đọc `Storage(daily_quest, ictDayKey(now), userID)`.
   - Nếu chưa có record ngày hôm nay: tạo mới từ vòng 1 của `dailyQuestCatalog` (`version = "*"`).
   - Nếu `record.AllCompleted` → return tóm tắt hiện tại (không ghi).
   - Duyệt `record.Tasks`: với mỗi task mà `task.Action == event.Action`, `task.Progress < task.Target`, và (`task.FilterItemID == "" || task.FilterItemID == event.ItemID`):
     - `task.Progress = min(task.Target, task.Progress + event.Delta)`
     - Đánh dấu `changed = true`.
   - Nếu `!changed && version != "*"` → return tóm tắt hiện tại (zero-write fast path!).
   - Nếu `changed || version == "*"` → ghi `daily_quest/{day}` với `Version: version`. Thành công thì return `&DailyQuestSummary{...}`.
3. Nếu hết 3 lần vẫn lỗi → `logger.Error("record daily quest progress failed: user=%s action=%s err=%v", ...)`, return `nil` (**không trả lỗi làm fail RPC vườn cây đã commit**).

#### Bảng gắn hook vào 7 RPC hiện tại của `vntm-be`

| File BE | RPC | Thời điểm gọi hook | `Action` | `ItemID` | `Delta` | Ghi chú quan trọng |
| --- | --- | --- | --- | --- | --- | --- |
| `garden_rpc.go` | `PlantSeedInPotRPC` | Sau `StorageWrite` thành công | `plant_seed` | `body.SeedItemID` | `1` | Response thêm `DailyQuest *DailyQuestSummary` (`omitempty`) |
| `garden_rpc.go` | `PlantSeedsInPotsRPC` | Sau `StorageWrite` thành công | `plant_seed` | `body.SeedItemID` | `len(body.SlotIDs)` | Trồng hàng loạt cộng đúng số chậu vừa trồng |
| `garden_rpc.go` | `WaterPlantInPotRPC` | Sau `StorageWrite` thành công | `water_plant` | `seedItemID` của chậu vừa tưới | `1` | Lấy `plant.SeedItemID` trước/sau `gardenWaterPlant` |
| `fertilizer_rpc.go` | `FertilizePlantInPotRPC` | Sau `StorageWrite` thành công | `fertilize_plant` | `body.ItemID` (loại phân bón) | `1` | Hoặc hỗ trợ lọc theo `fertilizer_15/30/50` |
| `garden_rpc.go` | `HarvestPlantInPotRPC` | Sau `MultiUpdate` thành công | `harvest_plant` | `seedItemID` của cây vừa thu hoạch | `1` | Lưu lại `seedItemID` trước khi `gardenHarvestPlant` xóa `Plant` |
| `garden_rpc.go` | `TreatPlantDiseaseRPC` | Sau `StorageWrite` thành công | `treat_disease` | `body.ItemID` (thuốc chữa) | `1` | Chỉ gọi sau khi `treatAndCollectBug` + `StorageWrite` thành công |
| `flower_coin_rpc.go` | `CollectFlowerCoinRPC` | Sau `MultiUpdate` thành công | `collect_flower_coin` | `plant.SeedItemID` | `1` | Nhánh retry (`ExpectedCollected < CoinCollected`) return sớm trước `MultiUpdate` nên không bao giờ đếm trùng |

> **Lưu ý về coin gom kèm lúc thu hoạch:** Trong `HarvestPlantInPotRPC`, hành động chính là `harvest_plant`. Mặc định **không** cộng thêm event `collect_flower_coin` khi thu hoạch để người chơi thực sự nhặt coin cho nhiệm vụ nhặt coin (tránh 1 lần bấm thu hoạch ăn cùng lúc 2 nhiệm vụ khác loại). Nếu sau này muốn đổi, chỉ cần gọi thêm `recordDailyQuestProgress` với `Delta: reward.CoinCount` khi `reward.CoinCount > 0`.

---

## 4. Thiết kế Client Unity (`D:\UnityProject\vntm`)

### 4.1. Phân tích & hoàn thiện giao diện từ mockup

Đối chiếu trực tiếp mockup đã cung cấp:

| Thành phần trên mockup | Vai trò & Binding dữ liệu | Chỉnh sửa cần bổ sung |
| --- | --- | --- |
| Tiêu đề `Nhiệm vụ hàng ngày 1` | `TextMeshProUGUI titleText` → `$"Nhiệm vụ hàng ngày {state.currentRound}"` | Khi `allCompleted == true`: hiển thị `"Nhiệm vụ hàng ngày"` + dòng trạng thái `"Đã hoàn thành tất cả nhiệm vụ hôm nay"` |
| Phụ đề `Hoàn thành thật nhiều nhiệm vụ để nhận thưởng` | `TextMeshProUGUI subtitleText` | Có thể hiển thị thêm tiến độ vòng `$"Vòng {state.currentRound}/{state.totalRounds}"` nếu muốn |
| Danh sách nhiệm vụ (`1. Tưới nước 3 chậu hoa  0/1`) | Spawn động từ `taskRowTemplate` vào `taskRowContainer` (gắn `VerticalLayoutGroup` / `ScrollRect` Content), tự đánh số `1.`..`N.`, pool & tái sử dụng theo `state.tasks.Length` từ BE | Đổi màu chữ tiến độ (xanh lá khi chưa xong → vàng/trắng nổi bật + icon dấu tick tùy chọn khi `progress >= target`) |
| Ô trái: `Phần thưởng` + thẻ item `x1` | `QuestRewardSlotView mainRewardView`: `iconImage`, `quantityText` (`$"x{reward.quantity}"`) | Hỗ trợ icon cho cả `item` (tra từ `ItemDatabase`), `coin`, `gem`, `exp` |
| Ô phải: `May Mắn Nhận thêm` + thẻ item `x1` | `QuestRewardSlotView luckyRewardView`: ẩn cả khối nếu `luckyReward == null` | Có thể gắn nhãn nhỏ tỷ lệ % (ví dụ `$"{Mathf.RoundToInt(state.luckyChance * 100f)}%"`) nếu designer muốn minh bạch |
| Nút đóng `(X)` góc trên phải | `Button closeButton` → đóng popup, mở khóa camera | Khóa `interactable = false` trong lúc đang gọi RPC claim |
| **Nút `Nhận thưởng` (Cần bổ sung vào prefab)** | `Button claimButton` + `TextMeshProUGUI claimButtonLabel` | Đặt ở khoảng trống giữa/dưới 2 ô thưởng. Chỉ `interactable = true` khi `state.canClaim && !busy`. Khi đang chờ hoàn thành có thể hiện text `"Chưa hoàn thành"` (disabled) hoặc ẩn nút |
| **Overlay kết quả nhận thưởng (Cần bổ sung)** | Panel con nhỏ bên trong prefab (`claimResultOverlay`) | Hiện ngay sau khi `daily_quest_claim` thành công: hiển thị `Phần thưởng` đã nhận + trạng thái trúng/không trúng `May Mắn Nhận thêm` + nút `"Tiếp tục"` để chuyển sang vòng kế tiếp |

### 4.2. Kiến trúc script đề xuất trên Client

Đặt toàn bộ code mới tại `Assets/Scripts/Quest/` (gọn, tách biệt với `UI/` đang khá đông):

| File dự kiến | Trách nhiệm |
| --- | --- |
| `Assets/Scripts/Quest/DailyQuestDTOs.cs` | Toàn bộ `[Serializable]` DTO cho `JsonUtility`: `QuestRewardDTO`, `DailyQuestTaskDTO`, `DailyQuestStateDTO`, `DailyQuestSummaryDTO`, `DailyQuestClaimRequest`, `DailyQuestClaimRecordDTO`, `DailyQuestClaimResponse` |
| `Assets/Scripts/Quest/DailyQuestService.cs` | Quản lý giao tiếp Nakama RPC (`daily_quest_get_state`, `daily_quest_claim`), giữ cache `CurrentState` và `HasClaimable`, phát event `OnStateChanged` / `OnSummaryChanged`, tránh race condition khi đóng/mở nhanh hoặc đổi session |
| `Assets/Scripts/Quest/QuestRewardIconConfig.cs` | `ScriptableObject` chứa Sprite cho `coinIcon`, `gemIcon`, `expIcon` và fallback icon; cung cấp helper `ResolveIcon(QuestRewardDTO reward, ItemDatabase itemDatabase)` |
| `Assets/Scripts/Quest/DailyQuestRowView.cs` | Component gắn trên từng dòng nhiệm vụ (số thứ tự, mô tả, `progress/target`, trạng thái hoàn thành) |
| `Assets/Scripts/Quest/QuestRewardSlotView.cs` | Component gắn trên ô `Phần thưởng` và `May Mắn Nhận thêm` (icon, `xQuantity`, tên/tooltip nếu cần) |
| `Assets/Scripts/Quest/DailyQuestPopup.cs` | Controller của prefab popup: mở/đóng animation bằng DOTween (giống `MenuLeftBottom` / `LevelUpPopup`), load state, render 3 dòng + 2 ô thưởng + nút `Nhận thưởng`, xử lý claim, hiện overlay kết quả, đồng bộ `PlayerProfileManager` |
| `Assets/Scripts/Quest/DailyQuestHudButton.cs` | Gắn trên nút Nhiệm vụ ở HUD: lắng nghe `DailyQuestService.OnSummaryChanged` để bật/tắt chấm đỏ (badge), bấm vào thì mở `DailyQuestPopup` và khóa camera input |

### 4.3. Chi tiết tích hợp với các script hiện có của `vntm`

1. **`Assets/Scripts/GameMananger.cs`:**
   - Thêm `[SerializeField] private DailyQuestPopup _dailyQuestPopupPrefab;` (hoặc reference panel trong scene Canvas) và khởi tạo `DailyQuestService` trong `StartAsync()` ngay sau `_playerProfileManager.Init(...)`:
     - Gọi `_ = DailyQuestService.Instance.RefreshStateAsync()` (non-blocking, bọc `try/catch` tương tự `PetCatalog.LoadAsync`) để nút HUD hiển thị chấm đỏ ngay khi vào game nếu người chơi đang có vòng chờ nhận thưởng.
2. **`Assets/Scripts/Player/InventoryClient.cs` & `Assets/Scripts/Garden/GardenService.cs`:**
   - Thêm field tùy chọn `public DailyQuestSummaryDTO dailyQuest;` vào các response DTO hiện có:
     - `PlantSeedServerResponse` (dùng cho cả `plant_seed_in_pot` và `plant_seeds_in_pots`)
     - `WaterPlantServerResponse`
     - `FertilizePlantServerResponse`
     - `HarvestPlantServerResponse`
     - `TreatPlantDiseaseServerResponse`
     - `CollectFlowerCoinServerResponse`
   - Ngay sau khi mỗi RPC vườn cây thành công, nếu `response.dailyQuest != null` → gọi `DailyQuestService.Instance?.ApplySummary(response.dailyQuest)`. Chấm đỏ trên HUD sẽ bật sáng ngay lập tức khi nhiệm vụ thứ 3 vừa chạm mốc mà **không tốn thêm một lượt gọi RPC nào**.
3. **Đồng bộ sau khi Claim (`DailyQuestPopup.ClaimAsync`):**
   - Gọi `daily_quest_claim` với `{ day: state.day, round: state.currentRound }`.
   - Nếu có lỗi mạng / timeout không nhận được response: fallback gọi `daily_quest_get_state` (tương tự `DailyGiftPopup.cs` dòng 110–120), rồi refresh inventory/resources nếu thấy `currentRound` đã tăng hoặc `allCompleted` đổi sang `true`.
   - Nếu nhận lỗi `"daily quest day changed"` hoặc `"daily quest round changed"`: hiển thị thông báo ngắn `"Đã sang ngày/vòng nhiệm vụ mới"` và tự gọi lại `daily_quest_get_state`.
   - Khi claim thành công:
     - `PlayerProfileManager.Instance.ApplyInventoryDto(res.inventory)`
     - `PlayerProfileManager.Instance.ApplyResourcesDto(res.resources)`
     - Nếu `res.levelUp != null && res.levelUp.leveledUp`: lưu lại `pendingLevelUp = res.levelUp`, gọi `PlayerProfileManager.Instance.ApplyLevelUpDto(pendingLevelUp)` sau khi người chơi bấm `"Tiếp tục"` đóng overlay kết quả claim (tránh 2 popup đè lên nhau cùng lúc!).
     - Cập nhật `DailyQuestService` bằng `res.state` → sau khi đóng overlay kết quả, `DailyQuestPopup` tự render sang `Nhiệm vụ hàng ngày {round + 1}` (hoặc trạng thái đã hoàn thành hết hôm nay).
4. **Khóa kéo camera khi mở popup:**
   - Làm giống `MenuLeftBottom.cs`: disable `CameraDragInertia2D` và `CloudLayersCameraController` khi mở `DailyQuestPopup`, bật lại trong `Close()` và `OnDestroy()`.
5. **Xử lý qua mốc 00:00 ICT khi đang mở game:**
   - Mỗi lần mở `DailyQuestPopup`, luôn gọi `daily_quest_get_state` để lấy state mới nhất từ server.
   - Tùy chọn: dùng `state.resetAtUnix` để hiển thị đồng hồ đếm ngược `"Làm mới sau HH:MM:SS"` khi `allCompleted == true` (hoặc ở góc popup).

### 4.4. DTO C# mẫu (tương thích 100% `UnityEngine.JsonUtility`)

```csharp
[Serializable]
public class QuestRewardDTO
{
    public string type;     // "item" | "coin" | "gem" | "exp"
    public string itemId;
    public int quantity;
}

[Serializable]
public class DailyQuestTaskDTO
{
    public string taskId;
    public string action;
    public string filterItemId;
    public string description;
    public int progress;
    public int target;

    public bool IsCompleted => target > 0 && progress >= target;
}

[Serializable]
public class DailyQuestStateDTO
{
    public string day;
    public int currentRound;
    public int totalRounds;
    public bool allCompleted;
    public bool canClaim;
    public DailyQuestTaskDTO[] tasks;
    public QuestRewardDTO reward;
    public QuestRewardDTO luckyReward;
    public float luckyChance;
    public long resetAtUnix;
}

[Serializable]
public class DailyQuestSummaryDTO
{
    public string day;
    public int currentRound;
    public bool allCompleted;
    public bool canClaim;
}

[Serializable]
public class DailyQuestClaimRequest
{
    public string day;
    public int round;
}

[Serializable]
public class DailyQuestClaimRecordDTO
{
    public int round;
    public QuestRewardDTO reward;
    public bool luckyTriggered;
    public QuestRewardDTO luckyReward;
}

[Serializable]
public class DailyQuestClaimResponse
{
    public DailyQuestStateDTO state;
    public DailyQuestClaimRecordDTO claimResult;
    public bool alreadyClaimed;
    public PlayerInventoryDTO inventory;
    public PlayerResourcesDTO resources;
    public LevelUpResultDTO levelUp;
}
```

---

## 5. Các tình huống biên (Edge Cases) cần xử lý

| Tình huống | Hành vi chuẩn |
| --- | --- |
| Người chơi bấm nút "Nhận thưởng" 2 lần liên tiếp (double-click) | Client khóa `busy = true` ngay khi click; BE kiểm tra optimistic version + `LastClaim` nên tuyệt đối không cộng thưởng 2 lần |
| Người chơi nhận thưởng xong nhưng mất mạng trước khi nhận response, rồi retry | BE nhận diện `record.LastClaim.Round == request.Round`, trả về `alreadyClaimed: true` cùng `claimResult` cũ mà không cộng thêm thưởng |
| Qua 00:00 ICT (`UTC+7`) trong lúc popup đang mở, người chơi bấm "Nhận thưởng" | BE kiểm tra `request.Day != today`, trả lỗi code `9` (`daily quest day changed`); client tự reload `daily_quest_get_state` sang vòng 1 ngày mới |
| Admin gọi `reload_master_data` sửa nhiệm vụ giữa ngày | Vòng người chơi đang làm giữ nguyên snapshot `Tasks` & `Reward` đã lưu; vòng kế tiếp (`round + 1`) hoặc ngày hôm sau áp dụng catalog mới |
| Trồng hàng loạt bằng `plant_seeds_in_pots` (ví dụ 5 chậu cùng lúc) cho nhiệm vụ cần 3 chậu | Cộng `Delta = 5`, kẹp tối đa ở `target = 3` (`3/3`); phần dư `2` không chuyển sang vòng 2 |
| Nhặt coin bị retry do lag (`expectedCollected < coinCollected`) | `CollectFlowerCoinRPC` trả `granted: 0` sớm trước bước gọi `recordDailyQuestProgress`, không bao giờ đếm trùng nhiệm vụ |
| Thưởng `exp` của nhiệm vụ làm người chơi lên 1 hoặc nhiều cấp cùng lúc | BE cộng EXP qua `AddPlayerExp` + `GrantLevelUpRewards` trong cùng `MultiUpdate`; client mở `LevelUpPopup` sau khi người chơi đóng overlay kết quả nhận thưởng |
| Nhiệm vụ có `reward` là `exp` và `luckyReward` cũng là `exp` (và trúng may mắn) | BE gộp tổng EXP trước khi gọi `AddPlayerExp` 1 lần để tính `LevelUpResult` chính xác |
| `filterItemId` cấu hình trong catalog sai hoặc không khớp | Nhiệm vụ chỉ tăng khi `event.ItemID == task.FilterItemID`; cần viết test validate catalog kiểm tra các `itemId` tham chiếu nếu cần |
| Người chơi hoàn thành vòng cuối trong ngày (`allCompleted == true`) | Các RPC vườn cây nhận thấy `AllCompleted == true` sẽ bỏ qua không ghi Storage; popup hiển thị trạng thái đã hoàn thành hết nhiệm vụ hôm nay |

---

## 6. Kế hoạch triển khai theo từng Phase

### Phase 1 — Backend Master Data & Core Logic (`vntm-be`) — **Đã hoàn thành**
- [x] Tạo `daily_quest_catalog.json` với ít nhất 3 vòng mẫu dùng `itemId` thật trong project.
- [x] Tạo `daily_quest_catalog.go`: struct catalog, `//go:embed`, `parseDailyQuestCatalog` (validate đầy đủ), `bootstrapDailyQuestCatalog`, helper `getDailyQuestRound(round)`.
- [x] Cập nhật `master_data.go`: thêm `"daily_quest_catalog"` vào `masterDataKeys`, validate và publish đồng bộ cùng 4 catalog hiện có; cập nhật `master_data_test.go` và `README.md`.
- [x] Tạo `daily_quest.go`: struct `DailyQuestDayRecord`, `DailyQuestStateResponse`, `DailyQuestSummary`, `ictDayKey` + `nextICTMidnightUnix` (dùng chung helper ngày với `daily_gift_rpc.go`), hàm thuần áp dụng tiến độ và kiểm tra `canClaim`.

### Phase 2 — Backend RPCs & Garden Hooks (`vntm-be`) — **Đã hoàn thành**
- [x] Tạo `daily_quest_rpc.go`: triển khai `DailyQuestGetStateRPC`, `DailyQuestClaimRPC` (roll `crypto/rand`, cộng item/coin/gem/exp + level-up trong 1 `nk.MultiUpdate`, idempotent retry theo `LastClaim`, retry conflict version 3 lần).
- [x] Tạo `daily_quest_progress.go`: triển khai `recordDailyQuestProgress` với fast-path không ghi thừa và retry conflict version.
- [x] Gắn hook `recordDailyQuestProgress` và thêm trường `DailyQuest *DailyQuestSummary` vào response của 7 RPC:
  - `garden_rpc.go`: `PlantSeedInPotRPC`, `PlantSeedsInPotsRPC`, `WaterPlantInPotRPC`, `HarvestPlantInPotRPC`, `TreatPlantDiseaseRPC`
  - `fertilizer_rpc.go`: `FertilizePlantInPotRPC`
  - `flower_coin_rpc.go`: `CollectFlowerCoinRPC`
- [x] Đăng ký `bootstrapDailyQuestCatalog`, `daily_quest_get_state`, `daily_quest_claim` trong `main.go`.

### Phase 3 — Unit & Integration Tests cho Backend (`vntm-be`) — **Đã hoàn thành**
- [x] `daily_quest_catalog_test.go`: validate round liên tiếp, đúng 3 task, action hợp lệ, reward/luckyReward/luckyChance hợp lệ, hot-reload qua `reloadMasterDataFromDirectory`.
- [x] `daily_quest_test.go`:
  - Khởi tạo vòng 1 khi gọi `daily_quest_get_state` lần đầu trong ngày.
  - Ghi tiến độ cho cả 6 action (bao gồm `plant_seeds_in_pots` batch, `filterItemId`, cap tại `target`, retry `CollectFlowerCoinRPC` không tăng trùng).
  - Claim khi chưa đủ 3/3 → lỗi code `9`.
  - Claim thành công từng loại thưởng (`item`, `coin`, `gem`, `exp` kèm `levelUp`), kiểm tra cả nhánh trúng và không trúng `luckyReward` (inject RNG stub trong test).
  - Claim chuyển từ vòng `1 → 2 → 3 → allCompleted = true`.
  - Idempotent retry claim cùng `day` + `round` không cộng thưởng 2 lần.
  - Đổi ngày qua `00:00 ICT` → lỗi `daily quest day changed`, sang ngày mới bắt đầu lại vòng 1.
- [x] Chạy `go test` xác minh toàn bộ test mới và các test liên quan (`garden`, `fertilizer`, `flower_coin`, `harvest`, `bug`, `master_data`) đều pass.

### Phase 4 — Client Unity Service & Tích hợp RPC (`vntm`) — **Đã hoàn thành**
- [x] Tạo `Assets/Scripts/Quest/DailyQuestDTOs.cs`, `DailyQuestService.cs`, `QuestRewardIconConfig.cs` (cần tạo asset `QuestRewardIconConfig.asset` trong Unity Editor và gán sprite coin, gem, exp vào `GameMananger.QuestRewardIconConfig`).
- [x] Cập nhật response DTO trong `InventoryClient.cs` và 7 RPC vườn cây trong `GardenService.cs` để nhận `dailyQuest` summary và chuyển vào `DailyQuestService.Instance.ApplySummary(...)`.
- [x] Khởi tạo `DailyQuestService` trong `GameMananger.StartAsync()` và dọn state khi `PlayerProfileManager.ClearProfile()`.

### Phase 5 — Client Unity UI Prefab & End-to-End Verification (`vntm`) — **Đã xong code UI, chờ gắn Prefab & test Play Mode**
- [x] Tạo bộ script UI: `DailyQuestRowView.cs`, `QuestRewardSlotView.cs`, `DailyQuestPopup.cs`, `DailyQuestHudButton.cs` dưới `Assets/Scripts/Quest/`.
- [ ] Hoàn thiện prefab `Assets/Prefabs/DailyQuestPopup.prefab` (hoặc panel trong `GameScene`) từ layout mockup hiện có:
  - Gắn `DailyQuestPopup`, 1 `taskRowTemplate` (`DailyQuestRowView`) trong `taskRowContainer` (gắn `VerticalLayoutGroup` hoặc `ScrollRect` Content để tự co giãn theo số dòng BE trả về), và 2 `QuestRewardSlotView`.
  - Bổ sung nút `Nhận thưởng` và (tùy chọn) panel overlay kết quả nhận thưởng (`claimResultOverlay`).
- [ ] Gắn nút mở popup + chấm đỏ (`DailyQuestHudButton`) lên HUD trong `GameScene`.
- [ ] Kiểm thử End-to-End (Unity Play Mode kết nối Nakama local):
  1. Vào game → mở popup thấy `Nhiệm vụ hàng ngày 1`, 3 nhiệm vụ `0/target`, nút Nhận thưởng đang khóa.
  2. Thực hiện đủ 3 hành động trên vườn → chấm đỏ trên HUD tự sáng → mở popup thấy cả 3 dòng đủ `target/target`, nút Nhận thưởng sáng.
  3. Bấm Nhận thưởng → thấy overlay kết quả (có/không trúng May Mắn Nhận thêm), kho/coin/gem/EXP cập nhật đúng, nếu lên cấp thì hiện `LevelUpPopup`.
  4. Đóng overlay → popup chuyển sang `Nhiệm vụ hàng ngày 2` với tiến độ `0/target`.
  5. Hoàn thành vòng cuối → hiển thị trạng thái hoàn thành hôm nay, chấm đỏ tắt.
  6. Test `reload_master_data` đổi nội dung vòng 2 trong lúc đang ở vòng 1 → hoàn thành vòng 1 xong sang vòng 2 nhận đúng cấu hình mới.

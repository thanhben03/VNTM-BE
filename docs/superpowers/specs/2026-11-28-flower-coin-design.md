# Thiết kế BE: coin dưới chậu cây

Ngày: 28/11/2026. Liên quan: `vntm/Documentation/flower-coin-plan.md` (Phase 5).

## Mục đích

Client đã có bản mock coin dưới chậu (sinh coin khi cây đủ thời gian thu hoạch, nhấp nhặt từng coin, thu hoạch thì nhận hết). Bản BE này chuyển quyền quyết định sang server: server tính số coin đang chờ, cộng coin thật vào wallet khi nhặt/thu hoạch, client chỉ hiển thị theo snapshot.

## Mục tiêu / không làm / phải tránh

- **Mục tiêu:** mỗi loại hoa có giá trị coin riêng trong catalog; nhặt một coin cộng `coinValue` vào wallet `coin`; thu hoạch gom toàn bộ coin còn lại trong cùng giao dịch thu hoạch.
- **Không làm:** sửa client Unity (làm ở bước sau); hiệu ứng; thống kê/log coin.
- **Phải tránh:** cộng coin hai lần (retry, double click, nhặt rồi thu hoạch đồng thời); coin của cây cũ áp lên cây mới cùng slot; `get_player_garden` phải ghi storage.

## Ràng buộc

- Nakama Go plugin hiện có; trạng thái cây trong storage `player_state/garden` (`PotPlant`), ghi bằng optimistic version.
- Wallet `coin` cập nhật cùng storage qua `nk.MultiUpdate` (như `shop_rpc.go`).
- Catalog hot-reload qua `reload_master_data`; startup ưu tiên catalog trong Storage.

## Các cách đã cân nhắc

| Cách | Đánh đổi | Kết quả |
| --- | --- | --- |
| **A. Tính lười từ mốc thời gian** | Không lưu từng coin; đọc vườn không ghi; ID coin là số thứ tự | **Được chọn** |
| B. Lưu danh sách coin trong `PotPlant` | Mỗi lần đọc phải sinh coin và ghi lại, dễ xung đột version | Loại |
| C. Storage object riêng cho coin | Thu hoạch phải ghi thêm object, phải dọn khi cây mất | Loại |

## Thiết kế

### Catalog (`FlowerDefinition`)

Thêm trường tùy chọn:

| Trường | Ý nghĩa | Mặc định |
| --- | --- | --- |
| `coinValue` | Coin cộng vào wallet cho mỗi coin nhặt được; `0` = hoa không sinh coin | `0` |
| `coinIntervalSeconds` | Chu kỳ sinh 1 coin | `5` |
| `coinMaxPending` | Số coin chờ tối đa | `10` |

Validate: không âm; `coinIntervalSeconds >= 1` và `coinMaxPending >= 1` khi `coinValue > 0`. Cập nhật `flower_catalog.json` với giá trị cho từng hoa (giá trị cụ thể do designer chỉnh sau; bản đầu đặt mặc định — xem "Quyết định của mình").

Startup đang đọc catalog từ Storage nên trường mới không tự có hiệu lực: mở rộng logic refresh tương tự `flowerDefinitionsNeedExpRewardRefresh` (file có cấu hình coin mà Storage không có thì ghi lại), và ghi chú trong README rằng có thể dùng `reload_master_data`.

### Trạng thái trên `PotPlant`

```go
CoinBanked    int   `json:"coinBanked,omitempty"`    // coin đã tích tới mốc coinAccrualAt
CoinAccrualAt int64 `json:"coinAccrualAt,omitempty"` // mốc bắt đầu chu kỳ hiện tại (Unix s); 0 = chưa bắt đầu
CoinCollected int   `json:"coinCollected,omitempty"` // tổng coin đã nhặt của cây này (dùng làm ID/chống trùng)
```

`readyAt = GrowthStartedAt + GrowSeconds - GrowthReductionSeconds` (cùng công thức `gardenHarvestPlant`, tách thành hàm dùng chung).

Hàm thuần `computeCoinState(plant, def, now) -> {available, nextAt}`:

- Không sinh coin nếu `coinValue == 0`, chưa tưới, chưa tới `readyAt`, hoặc `Health < 1` (sau `updateGardenDiseaseState`).
- Mốc bắt đầu `start = CoinAccrualAt` nếu > 0, ngược lại `ceil(readyAt)`.
- `available = min(max, CoinBanked + (now - start) / interval)`; `nextAt = start + (n+1)*interval` khi chưa đầy, `0` khi đầy.
- Coin vẫn tích khi offline (tới mức tối đa). Đây là thay đổi so với mock (mock không bù offline).

Nhặt 1 coin (`collectOneCoin`), với `n = available`, `r = (now - start) % interval`:

- `n == 0` → lỗi `no coin available`.
- `n == max` → `CoinBanked = max - 1`, `CoinAccrualAt = now` (bắt đầu chu kỳ mới).
- `n < max` → `CoinBanked = n - 1`, `CoinAccrualAt = now - r` (giữ lịch spawn).
- `CoinCollected++`.

ID coin đang chờ là `CoinCollected + 1 … CoinCollected + available`.

### API

**Response có garden** (`get_player_garden`, plant, water, harvest…): mỗi `PotPlant` kèm trường chỉ-đọc tính lúc trả về, không lưu:

```json
"coins": { "available": 3, "nextAt": 1764300000, "value": 5, "max": 10, "intervalSeconds": 5, "collected": 7 }
```

Thực hiện bằng một bước "decorate" trước khi marshal response; không ghi vào storage.

**RPC mới `collect_flower_coin`**

Payload: `{ "slotId": "...", "plantedAt": 1764200000, "expectedCollected": 7 }`

- `plantedAt` phải khớp cây hiện tại, ngược lại lỗi `plant changed` (code 9) → coin cây cũ không áp lên cây mới.
- `expectedCollected` là `coins.collected` client đang thấy. Nếu server có `CoinCollected > expectedCollected` (request trước đã thành công, client retry) → không cộng thêm, trả snapshot hiện tại với `granted: 0`. Nhỏ hơn → lỗi tham số.
- Thành công: một `MultiUpdate` ghi garden (kèm version) + wallet `coin += coinValue`. Xung đột version → lỗi `failed to save (retry)` như các RPC khác.

Response: `{ "granted": 5, "garden": {...}, "resources": {...} }`.

**`harvest_plant_in_pot`** (sửa)

- Trước khi xóa cây, tính `available`; `coinReward = {count: available, amount: available * coinValue}`.
- Chuyển việc ghi từ `StorageWrite` sang `MultiUpdate` để cộng wallet cùng inventory/garden/resources khi `amount > 0`.
- Response thêm `coinReward` (bỏ qua khi 0). Payload thêm `plantedAt` tùy chọn: có thì phải khớp.
- Nhặt coin và thu hoạch đồng thời: optimistic version của garden đảm bảo chỉ một bên ghi được; bên còn lại báo lỗi retry và đọc lại.

### Kiểm thử (Go, theo các file `*_test.go` hiện có)

- `computeCoinState`: chưa ready, vừa ready, sau 1/9/10/100 chu kỳ, cây chết, `coinValue = 0`, có `GrowthReductionSeconds`.
- `collectOneCoin`: nhặt khi đầy → chu kỳ mới; nhặt khi chưa đầy → giữ lịch; nhặt khi 0.
- RPC collect: `plantedAt` sai, `expectedCollected` cũ (retry không cộng), wallet changeset đúng.
- Harvest: 0 coin và 10 coin; `coinReward` và wallet changeset; inventory/exp vẫn như cũ.
- Catalog: validate trường mới, mặc định, refresh Storage.

## Quyết định của mình (bạn kiểm tra giúp)

1. Coin tích cả khi offline, tối đa `coinMaxPending`.
2. Cây chết thì coin đang chờ mất (hiển thị 0); thu hoạch cây chết vốn đã bị chặn.
3. Cây bệnh nhưng còn sống vẫn sinh coin (như plan client).
4. Giá trị bản đầu trong `flower_catalog.json`: `coinValue = 1`, chu kỳ 5 giây, tối đa 10 cho mọi hoa; designer chỉnh sau.
5. Chống trùng bằng `expectedCollected` thay vì `requestId` lưu server — đủ cho mô hình đếm, không cần bảng request.

## Để lại cho người triển khai

Tên hàm/file cụ thể, cách tách decorate response, chi tiết thông báo lỗi ngoài các mã nêu trên.

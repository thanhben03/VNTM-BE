# Tài liệu Thiết kế Hệ thống Bạn bè (Client Unity + Backend Nakama Go)

- **Ngày tạo:** 17/12/2026
- **Phạm vi:** Backend Go/Nakama (`D:\UnityProject\vntm-be`) và Client Unity (`D:\UnityProject\vntm`)
- **Tài liệu lộ trình triển khai theo Phase:** [friend-system-plan.md](file:///d:/UnityProject/vntm/Documentation/friend-system-plan.md)

---

## 1. Tổng quan & Yêu cầu nghiệp vụ đã chốt

Hệ thống Bạn bè của **Vườn Trên Mây (VNTM)** được thiết kế theo mô hình mở rộng 2 đợt:
- **Đợt 1 (Ưu tiên triển khai trước):** Quản lý danh sách bạn bè, Friend Code, tìm kiếm, gợi ý, gửi/duyệt/từ chối/hủy lời mời, xóa bạn, chặn (block), hiển thị trạng thái Online realtime và badge thông báo trên `FriendPanel` + `FriendManagePopup`. **Chưa làm Visit Garden ở đợt này.**
- **Đợt 2 (Mở rộng sau Đợt 1):** Ghé thăm vườn bạn (`Visit Mode`), bạn NPC mẫu ở đầu danh sách, tương tác giúp đỡ (tưới nước, chữa bệnh/bắt sâu), tương tác vui/cạnh tranh (nhặt xu hoa / hái trộm / thả sâu), tặng quà hàng ngày & điểm thân thiết (Friendship), và tích hợp với hệ thống Daily Quest.

### Danh sách yêu cầu đã chốt

1. **Quản lý quan hệ bạn bè (Đợt 1):**
   - Kết bạn 2 chiều (gửi lời mời, đồng ý, từ chối, hủy lời mời đã gửi, xóa bạn).
   - **Tìm kiếm người chơi** theo `Username`, `DisplayName`, hoặc **Mã bạn bè (`Friend Code`)** ngắn gọn dễ chia sẻ.
   - **Gợi ý bạn bè ngẫu nhiên:** ưu tiên người chơi gần cấp độ (`level`) và hoạt động gần đây, tự động loại bỏ bản thân, bạn hiện tại, lời mời đang chờ và người bị chặn.
   - **Chặn (`Block`) / Bỏ chặn (`Unblock`):** chặn 2 chiều về mặt tương tác (người bị chặn không thể gửi lời mời, không thấy nhau trong tìm kiếm/gợi ý, và xóa luôn quan hệ bạn bè cũ nếu có).
2. **Trạng thái Online & Thông báo realtime (Đợt 1):**
   - Tận dụng hệ thống **Nakama Friends + Socket Presence** có sẵn.
   - Hiển thị chấm xanh `OnlineIcon` realtime trên `FriendItem` khi bạn online/offline.
   - Hiển thị chấm đỏ/số lượng badge khi có lời mời kết bạn mới.
3. **Giao diện Client (Đợt 1):**
   - Giữ thanh cuộn ngang `FriendPanel` trong `BottomBar` của `GameScene`.
   - Thêm nút **`"+"` (Quản lý / Thêm bạn)** ở đầu `FriendPanel` để mở `FriendManagePopup` gồm các tab: **Tìm bạn**, **Lời mời**, **Gợi ý**, **Đã chặn** (kèm hiển thị & nút sao chép Friend Code của bản thân).
   - Trong Đợt 1, bấm vào `FriendItem` mở popup thông tin nhanh của bạn bè (`FriendDetailPopup`: tên, cấp, mã bạn bè, trạng thái online, nút Xóa bạn / Chặn; nút "Thăm vườn" để ẩn hoặc hiển thị trạng thái "Sắp ra mắt" cho tới Phase 4).
4. **Tính năng xã hội mở rộng (Đợt 2):**
   - **Bạn NPC mẫu** (kiểu Chú Cuội / Chị Hằng giống KVTM gốc) luôn xuất hiện ở đầu danh sách bạn bè sau nút `+`, luôn online và có sẵn vườn mẫu để người chơi mới tương tác ngay.
   - **Ghé thăm vườn bạn (`Visit Mode`)**: tải snapshot vườn của bạn (tầng mây, chậu, hoa, decor, pet) ngay trên `GameScene`, khóa thao tác chỉnh sửa vườn, hiển thị thanh chủ vườn + nút **Về nhà**.
   - **Tương tác giúp đỡ**: tưới nước, chữa bệnh/bắt sâu hộ bạn để nhận Coin/EXP + điểm thân thiết.
   - **Tương tác vui / cạnh tranh**: nhặt xu hoa / hái trộm (phần trích nhỏ có giới hạn bảo vệ chủ vườn) và thả sâu.
   - **Tặng quà hàng ngày & Điểm thân thiết (Friendship)**: gửi/nhận quà 1 lần/bạn/ngày (reset `00:00` ICT `UTC+7`), tích lũy điểm thân thiết để lên mốc Friendship.
   - **Tích hợp Daily Quest**: ghi nhận tiến độ nhiệm vụ mới (`add_friend`, `visit_friend_garden`, `help_water_friend`, `help_treat_friend`, `send_friend_gift`) vào `recordDailyQuestProgress`.

---

## 2. Khảo sát hiện trạng Client & Backend (Điểm cần lưu ý trước khi code)

| Vị trí | Hiện trạng phát hiện được | Hành động cần thực hiện |
| --- | --- | --- |
| [NKMAuthentication.cs](file:///d:/UnityProject/vntm/Assets/Scripts/Auth/NKMAuthentication.cs#L154) | Gọi `await _socket.ConnectAsync(_session);` không truyền `appearOnline`. Mặc định của Nakama Unity SDK là `appearOnline = false`, khiến trạng thái online không bao giờ phát đi. | Đổi thành `await _socket.ConnectAsync(_session, appearOnline: true);` để Nakama Presence hoạt động. |
| [GameScene.unity](file:///d:/UnityProject/vntm/Assets/Scenes/GameScene.unity) (`BottomBar/FriendPanel`) | `FriendPanel` được duplicate từ `DecorPanel` nên hiện đang gắn nhầm component `DecorInventoryPanel` và có `m_IsActive: 1`. | Gỡ `DecorInventoryPanel`, gắn `FriendPanelController`, đặt mặc định `Inactive` giống các panel khác trong `BottomBar`, và kiểm tra kết nối với nút tương ứng qua `UIItemSelect` -> `MenuManager`. |
| [FriendItem.prefab](file:///d:/UnityProject/vntm/Assets/Prefabs/FriendItem.prefab) | Kích thước `187.478 x 187.478`, đã có `Image` gốc (avatar/frame), `OnlineIcon` (chấm xanh góc trên phải `55x55`), `Level` (`TMP_Text` ở dưới). Chưa có `Button`, chưa có tên hiển thị, chưa có script `FriendItemView`. | Gắn thêm `Button` + script `FriendItemView` (và tùy chọn thêm nhãn tên nhỏ hoặc badge quà/trợ giúp cho Đợt 2). |
| [GameMananger.cs](file:///d:/UnityProject/vntm/Assets/Scripts/GameMananger.cs#L41-L68) | Khởi tạo `_inventoryClient`, `DailyQuestService.Instance.Init(_connection)`, `_playerProfileManager`, `_cloudManager`. | Thêm `FriendService.Instance.Init(_connection)` ngay sau khi có `_connection` để lắng nghe Socket Presence & Notification ngay khi vào game. |
| [auth_hooks.go](file:///D:/UnityProject/vntm-be/auth_hooks.go#L79-L126) | `handleAfterAuthenticate` chỉ chạy khi `out.GetCreated() == true` (tài khoản mới tạo). | Khởi tạo `player_social/profile` + `friend_code` cho tài khoản mới trong auth hook, **đồng thời** có cơ chế **lazy backfill** (`ensurePlayerSocialProfile`) cho các tài khoản cũ đã tạo trước bản cập nhật này. |
| [master_data.go](file:///D:/UnityProject/vntm-be/master_data.go) | Quản lý hot-reload cho 5 catalog JSON qua `reload_master_data`. | Đăng ký thêm `friend_config.json` vào cơ chế bootstrap + hot-reload (cấu hình giới hạn bạn, thưởng giúp đỡ, quà tặng, dữ liệu NPC mẫu). |
| `Assets/Sounds/Sound Effect/CelerisLab/CompleteUISFX/social_and_communication/` | Đã có sẵn 4 file âm thanh `friend_request_01.wav` .. `04.wav`. | Có thể tái sử dụng trực tiếp cho âm thanh gửi/nhận lời mời kết bạn. |

---

## 3. Kiến trúc tổng thể

```mermaid
flowchart LR
    subgraph Client ["Unity Client (d:\UnityProject\vntm)"]
        HUD["MainMenu Friend Tab + Badge"]
        Panel["FriendPanelController (BottomBar)"]
        Popup["FriendManagePopup (+ Button)"]
        Detail["FriendDetailPopup"]
        Visit["VisitGardenController (Đợt 2)"]
        Svc["FriendService (Singleton)"]
        Sock["Nakama ISocket (Presence + Notification)"]
    end

    subgraph BE ["Nakama Go Plugin (D:\UnityProject\vntm-be)"]
        Cfg["friend_config.json + Storage catalog/friend_config"]
        FriendRPC["Friend Core RPCs (list/search/recommend/request/respond/remove/block)"]
        SocialRPC["Social Gameplay RPCs (Đợt 2: visit/help/steal/bug/gift)"]
        QuestHook["recordDailyQuestProgress()"]
        NkFriends["Nakama Friends API (user_edge)"]
        SQL["PostgreSQL (users + storage query)"]
        Storage["Nakama Storage (player_social, friend_code, friend_relation, friend_daily)"]
    end

    HUD --> Panel
    Panel --> Svc
    Popup --> Svc
    Detail --> Svc
    Visit --> Svc

    Svc <-->|"FollowUsers / ReceivedStatusPresence / ReceivedNotification"| Sock
    Svc -->|"RPC friend_*"| FriendRPC
    Svc -->|"RPC friend_visit/help/gift (Đợt 2)"| SocialRPC

    FriendRPC --> NkFriends
    FriendRPC --> SQL
    FriendRPC --> Storage
    SocialRPC --> Storage
    SocialRPC --> QuestHook
    Cfg -.-> FriendRPC
    Cfg -.-> SocialRPC
```

### Nguyên tắc kiến trúc cốt lõi

1. **RPC-wrapped Server-Authoritative:**
   - Thay vì để Unity gọi thẳng `_client.AddFriendsAsync(...)` hoặc `_client.ListFriendsAsync(...)`, **mọi thao tác đọc/ghi bạn bè đều đi qua Custom Go RPC (`friend_*`)**.
   - Lý do:
     - Đảm bảo mọi kiểm tra nghiệp vụ chạy trên server (Friend Code, chặn 2 chiều, giới hạn số bạn, không tự kết bạn, kiểm tra NPC, ghi tiến độ Daily Quest).
     - Trả về DTO đã được **enrich sẵn** (`level`, `displayName`, `friendCode`, `online`, `lastActiveAt`, `friendship`, `giftStatus`) trong 1 lần gọi thay vì client phải gọi nhiều API rời rạc.
   - Riêng **Socket Presence** (`FollowUsersAsync`, `ReceivedStatusPresence`) và **Realtime Notifications** (`ReceivedNotification`) vẫn dùng trực tiếp cơ chế chuẩn của Nakama `ISocket` để đạt độ trễ thấp nhất.
2. **Tái sử dụng bảng `user_edge` của Nakama:**
   - Dùng `nk.FriendsList`, `nk.FriendsAdd`, `nk.FriendsDelete`, `nk.FriendsBlock` làm **nguồn sự thật duy nhất (Single Source of Truth)** cho trạng thái quan hệ:
     - `0`: Bạn bè (`friend`)
     - `1`: Đã gửi lời mời (`invite_sent`)
     - `2`: Nhận được lời mời (`invite_received`)
     - `3`: Đã chặn (`blocked`)
   - Lưu ý quan trọng với Nakama: `nk.FriendsBlock` chỉ chặn 1 chiều trên cạnh `(A -> B)`. Khi `B` cố gửi lời mời cho `A`, server phải kiểm tra thêm cạnh ngược `(A -> B có state = 3 hay không)` để đảm bảo **chặn 2 chiều tuyệt đối**.
3. **Chuẩn hóa ngày theo ICT (`UTC+7`):**
   - Mọi giới hạn theo ngày ở Đợt 2 (tặng quà, lượt giúp đỡ, lượt hái trộm/thả sâu) đều dùng chung hàm `ictDayKey(now)` và `nextICTMidnightUnix(now)` từ `daily_quest.go`.
4. **Dễ test và mở rộng:**
   - Tách pure domain logic (chuẩn hóa Friend Code, sắp xếp danh sách, tính thưởng/giới hạn ngày, tính mốc Friendship) ra khỏi lớp gọi `nk`/`db` để viết Go unit tests nhanh giống `daily_quest_test.go` và `garden_test.go`.

---

## 4. Thiết kế Dữ liệu & Lưu trữ (Backend)

### 4.1. Master Data: `friend_config.json`

Đặt tại `D:\UnityProject\vntm-be\friend_config.json` (tự động copy vào Docker image nhờ `COPY --from=builder /backend/*.json /nakama/data/modules`), lưu cache ở `catalog/friend_config` và hỗ trợ `reload_master_data`.

```json
{
  "maxFriends": 100,
  "maxPendingSent": 50,
  "searchLimit": 20,
  "recommendLimit": 15,
  "friendCodeLength": 8,
  "helpRewards": {
    "water": { "coin": 20, "exp": 5, "friendshipPoints": 5, "dailyLimitTotal": 30, "dailyLimitPerFriend": 3 },
    "treatDisease": { "coin": 40, "exp": 10, "friendshipPoints": 10, "dailyLimitTotal": 20, "dailyLimitPerFriend": 3 }
  },
  "competitive": {
    "stealCoinPercent": 0.2,
    "stealCoinMaxPerPot": 3,
    "stealDailyLimitTotal": 20,
    "stealDailyLimitPerFriend": 2,
    "dropBugDailyLimitTotal": 10,
    "dropBugDailyLimitPerFriend": 1,
    "dropBugCooldownSeconds": 3600
  },
  "dailyGift": {
    "friendshipPoints": 10,
    "reward": { "type": "coin", "quantity": 100 },
    "maxReceivePerDay": 20
  },
  "friendshipLevels": [
    { "level": 1, "minPoints": 0, "title": "Mới quen" },
    { "level": 2, "minPoints": 100, "title": "Bạn thân" },
    { "level": 3, "minPoints": 300, "title": "Tri kỷ" },
    { "level": 4, "minPoints": 700, "title": "Hàng xóm vàng" }
  ],
  "npcFriends": [
    {
      "npcId": "npc_chu_cuoi",
      "displayName": "Chú Cuội",
      "avatarId": "npc_chu_cuoi",
      "level": 99,
      "unlockedCloudLayers": 3,
      "enabled": true
    }
  ]
}
```

### 4.2. Các Storage Collection trên Nakama

| Collection | Key | Owner (`user_id`) | Quyền Read/Write | Mục đích & Giai đoạn |
| --- | --- | --- | --- | --- |
| `player_social` | `profile` | `<userID>` | `Read: 1, Write: 0` | Lưu `friendCode`, `avatarId`, `lastActiveAt` của từng người chơi (**Đợt 1**). |
| `friend_code` | `<CODE>` (VD: `K7M9P2XQ`) | `""` (System) | `Read: 0, Write: 0` | Chỉ mục ngược `CODE -> userId`. Ghi với `Version: "*"` (create-only) để đảm bảo **duy nhất tuyệt đối** khi sinh mã (**Đợt 1**). |
| `friend_relation` | `<minUserId>_<maxUserId>` | `""` (System) | `Read: 0, Write: 0` | Lưu điểm thân thiết (`points`, `level`), thời điểm kết bạn (`createdAt`) cho cặp bạn bè (**Đợt 2**). |
| `friend_daily` | `<YYYY-MM-DD>` (ICT) | `<userID>` | `Read: 1, Write: 0` | Theo dõi quota tương tác trong ngày của người chơi (tưới giúp, chữa bệnh giúp, nhặt/trộm, thả sâu, danh sách bạn đã tặng quà hôm nay) (**Đợt 2**). |
| `friend_inbox_gifts` | `<giftId>` hoặc `<YYYY-MM-DD>` | `<targetUserID>` | `Read: 1, Write: 0` | Quà bạn bè gửi đến chưa nhận (**Đợt 2**). |
| `friend_garden_log` | `recent` | `<ownerUserID>` | `Read: 1, Write: 0` | Lưu tối đa 30 log tương tác gần nhất trên vườn (ai vừa tưới giúp / chữa bệnh / nhặt xu / thả sâu) (**Đợt 2**). |

### 4.3. Quy ước sinh Mã Bạn Bè (`Friend Code`)

- Bộ ký tự an toàn (loại bỏ `0, O, 1, I, L` để tránh nhầm lẫn khi đọc): `ABCDEFGHJKMNPQRSTUVWXYZ23456789` (31 ký tự).
- Độ dài 8 ký tự (~852 tỷ tổ hợp), sinh bằng `crypto/rand`.
- Khi lưu & tra cứu: luôn chuẩn hóa `TrimSpace` -> xóa dấu `-` và khoảng trắng -> `ToUpper`.
- Hiển thị UI: tách 2 cụm cho dễ đọc `XXXX-XXXX` (VD: `K7M9-P2XQ`).
- Retry tối đa 5 lần nếu trùng key `friend_code/{CODE}` (`Version: "*"`).

---

## 5. Đặc tả RPC & Realtime Events

### 5.1. Đợt 1 — Core Bạn bè, Tìm kiếm, Gợi ý & Chặn

Tất cả RPC yêu cầu người chơi đã đăng nhập (`RUNTIME_CTX_USER_ID`). Lỗi trả theo gRPC code chuẩn của Nakama (`3`: InvalidArgument, `5`: NotFound, `7`: PermissionDenied, `9`: FailedPrecondition, `16`: Unauthenticated).

#### 1) `friend_get_profile`
- **Mục đích:** Lấy thông tin social của bản thân (Friend Code, thống kê số lượng bạn / lời mời chờ duyệt) và tự động tạo profile + Friend Code cho tài khoản cũ (lazy backfill).
- **Request:** `{}`
- **Response:**
```json
{
  "userId": "uuid",
  "username": "player_01",
  "displayName": "Bé Mây",
  "avatarId": "default",
  "level": 12,
  "friendCode": "K7M9P2XQ",
  "friendCount": 14,
  "maxFriends": 100,
  "incomingRequestCount": 3
}
```

#### 2) `friend_list`
- **Mục đích:** Lấy toàn bộ dữ liệu bạn bè theo trạng thái để hiển thị ở `FriendPanel` và `FriendManagePopup`.
- **Request:**
```json
{
  "filter": "all",
  "limit": 100,
  "cursor": ""
}
```
  - `filter`: `"all"` | `"friends"` | `"incoming"` | `"outgoing"` | `"blocked"` (mặc định `"all"` trả về 4 mảng tách biệt cho tiện cache trên Client).
- **Response:**
```json
{
  "myFriendCode": "K7M9P2XQ",
  "maxFriends": 100,
  "friends": [
    {
      "userId": "uuid-2",
      "username": "lan_garden",
      "displayName": "Lan",
      "avatarId": "default",
      "friendCode": "A2B3C4D5",
      "level": 25,
      "online": true,
      "lastActiveAt": 1797500000,
      "relation": "friend",
      "isNpc": false,
      "friendshipLevel": 1,
      "friendshipPoints": 0,
      "canSendGiftToday": false
    }
  ],
  "incoming": [],
  "outgoing": [],
  "blocked": []
}
```
  - *Ghi chú Đợt 1:* Các trường `isNpc`, `friendshipLevel`, `friendshipPoints`, `canSendGiftToday` có mặt sẵn trong schema với giá trị mặc định để Client không bị breaking change khi lên Đợt 2.
  - **Enrichment hiệu năng cao:** Thay vì đọc `player_state/resources` từng user một (N+1), gom tất cả `userIds` vào **1 lệnh `nk.StorageRead` duy nhất** để lấy `level` và `player_social/profile`.

#### 3) `friend_search`
- **Mục đích:** Tìm người chơi theo Friend Code, Username hoặc DisplayName.
- **Request:**
```json
{
  "query": "K7M9-P2XQ"
}
```
- **Luồng xử lý BE:**
  1. Chuẩn hóa `query` (bắt buộc độ dài `>= 2`, tối đa `64`).
  2. Nếu `normalizedCode` khớp định dạng Friend Code 8 ký tự: tra `friend_code/{CODE}` trước. Nếu tìm thấy, ưu tiên đưa lên đầu kết quả.
  3. Chạy truy vấn SQL parameterized trên bảng `users`:
     ```sql
     SELECT id, username, display_name, avatar_url, update_time
     FROM users
     WHERE id <> $1
       AND id <> '00000000-0000-0000-0000-000000000000'
       AND (username ILIKE $2 ESCAPE '\' OR display_name ILIKE $2 ESCAPE '\')
     ORDER BY update_time DESC
     LIMIT $3
     ```
  4. Lọc bỏ các user có cạnh `STATE_BLOCKED` ở **bất kỳ chiều nào** (`caller -> target` hoặc `target -> caller`).
  5. Batch enrich `level`, `friendCode` và `relation` (`"none" | "friend" | "invite_sent" | "invite_received"`).
- **Response:** `{ "items": [ FriendSummaryDTO... ] }`

#### 4) `friend_get_recommendations`
- **Mục đích:** Gợi ý danh sách người chơi chưa kết bạn để người chơi kết nối nhanh.
- **Request:** `{ "limit": 15 }`
- **Luồng xử lý BE:**
  1. Đọc `myLevel` từ `player_state/resources`.
  2. Lấy tập user cần loại trừ (bản thân + mọi user đã có edge bất kỳ trạng thái nào với caller + user đã chặn caller).
  3. Truy vấn PostgreSQL lấy ứng viên hoạt động gần đây, ưu tiên khoảng cách level nhỏ (`ABS(candidate_level - myLevel)`), lấy pool 50 người rồi xáo trộn (shuffle) trả về `limit` người (mặc định 15).
- **Response:** `{ "items": [ FriendSummaryDTO... ] }`

#### 5) `friend_send_request`
- **Mục đích:** Gửi lời mời kết bạn theo `targetUserId` hoặc `friendCode`.
- **Request:** `{ "targetUserId": "uuid", "friendCode": "" }` (chỉ cần 1 trong 2).
- **Validation BE:**
  - Nếu dùng `friendCode`, tra `friend_code/{CODE}` -> `targetUserId`. Không thấy trả `NotFound (5)`.
  - Không cho gửi cho chính mình (`InvalidArgument (3)`).
  - Kiểm tra target có tồn tại trong `users` (`NotFound (5)`).
  - Kiểm tra **block 2 chiều** trong bảng `user_edge` -> nếu bị chặn ở bất kỳ chiều nào trả `PermissionDenied (7)` (thông báo chung `"Không thể gửi lời mời kết bạn cho người chơi này"` để tránh lộ thông tin).
  - Kiểm tra số bạn hiện tại của caller và target `< maxFriends` (`FailedPrecondition (9)`).
  - Kiểm tra số lời mời đang chờ gửi `< maxPendingSent`.
  - Nếu `target` **đã gửi lời mời cho `caller` trước đó** (`state = 2`): gọi `nk.FriendsAdd` sẽ tự động chuyển thành **bạn bè ngay lập tức** (`status: "accepted"`), đồng thời ghi nhận sự kiện `add_friend` cho Daily Quest (khi Đợt 2 bật).
  - Ngược lại: gọi `nk.FriendsAdd` tạo lời mời (`status: "sent"`). Nakama tự phát Notification `code = -2` tới target nếu đang online.
- **Response:**
```json
{
  "status": "sent",
  "friend": { ...FriendSummaryDTO... }
}
```

#### 6) `friend_respond_request`
- **Mục đích:** Đồng ý (`accept`), từ chối (`decline`), hoặc hủy lời mời mình đã gửi (`cancel`).
- **Request:** `{ "targetUserId": "uuid", "action": "accept" }`
- **Luồng xử lý BE:**
  - `accept`: kiểm tra thực sự có cạnh `invite_received (state = 2)` và cả 2 bên chưa vượt `maxFriends` -> gọi `nk.FriendsAdd` (Nakama tự phát Notification `code = -3` cho người gửi).
  - `decline`: kiểm tra có cạnh `invite_received (state = 2)` -> gọi `nk.FriendsDelete`.
  - `cancel`: kiểm tra có cạnh `invite_sent (state = 1)` -> gọi `nk.FriendsDelete`.
- **Response:** `{ "status": "accepted", "targetUserId": "uuid", "friend": { ... } }`

#### 7) `friend_remove`
- **Mục đích:** Hủy kết bạn 2 chiều.
- **Request:** `{ "targetUserId": "uuid" }`
- **Luồng xử lý BE:** Gọi `nk.FriendsDelete(ctx, callerID, "", []string{targetUserID}, nil)`. (Lưu ý: không xóa ngay record `friend_relation` nếu muốn giữ lại lịch sử hoặc có thể reset tùy thiết kế; mặc định giữ lại hoặc reset điểm thân thiết về 0 — ghi rõ trong config).
- **Response:** `{ "removed": true, "targetUserId": "uuid" }`

#### 8) `friend_block` & `friend_unblock`
- **`friend_block`** Request: `{ "targetUserId": "uuid" }`
  - Kiểm tra không tự chặn bản thân.
  - Gọi `nk.FriendsBlock(ctx, callerID, "", []string{targetUserID}, nil)` (Nakama tự động gỡ quan hệ bạn bè/lời mời nếu đang tồn tại).
  - Response: `{ "blocked": true, "targetUserId": "uuid" }`
- **`friend_unblock`** Request: `{ "targetUserId": "uuid" }`
  - Kiểm tra đang có cạnh `STATE_BLOCKED (3)` do chính `callerID` tạo ra -> gọi `nk.FriendsDelete` để gỡ cạnh block.
  - Response: `{ "unblocked": true, "targetUserId": "uuid" }`

---

### 5.2. Realtime Socket Presence & Notifications (Đợt 1 + Đợt 2)

1. **Online Status (`OnlineIcon`) qua Nakama Socket Presence:**
   - Khi đăng nhập / reconnect socket: `_socket.ConnectAsync(_session, appearOnline: true)`.
   - Sau khi `FriendService` tải danh sách `friends`:
     - Gọi `_socket.FollowUsersAsync(friendUserIds)` -> nhận `IStatus.Presences` ban đầu để cập nhật ngay ai đang online.
     - Lắng nghe `_socket.ReceivedStatusPresence += OnStatusPresence`:
       - `e.Joins`: đánh dấu `online = true`, bắn sự kiện `FriendPresenceChanged(userId, true)`.
       - `e.Leaves`: đánh dấu `online = false`, bắn sự kiện `FriendPresenceChanged(userId, false)`.
     - Khi thêm bạn mới -> gọi `FollowUsersAsync` thêm user đó; khi xóa/chặn bạn -> gọi `UnfollowUsersAsync`.
     - Khi socket reconnect (`_socket.Connected`): tự động gọi lại `FollowUsersAsync` cho danh sách bạn hiện tại để không bị lệch trạng thái.

2. **Realtime Notifications qua Nakama Notification:**
   - Lắng nghe `_socket.ReceivedNotification += OnNotification`:
     - `code == -2` (Nakama built-in: có lời mời kết bạn mới): tăng `IncomingRequestCount`, bật chấm đỏ badge, phát SFX `friend_request_01.wav`, đồng thời refresh tab Lời mời nếu popup đang mở.
     - `code == -3` (Nakama built-in: đối phương đã đồng ý kết bạn): refresh `friend_list`, follow presence người mới, hiển thị toast thông báo.
     - `code == 101` (Đợt 2 - bạn vừa tặng quà): cập nhật badge quà.
     - `code == 102` (Đợt 2 - bạn vừa tưới/chữa bệnh hộ vườn): hiển thị toast + refresh garden nếu đang ở vườn mình.
     - `code == 103` (Đợt 2 - bạn vừa nhặt xu / thả sâu): hiển thị toast + thêm log.

---

### 5.3. Đợt 2 — Thiết kế Mở rộng (Visit Garden, Tương tác, Quà tặng, NPC, Daily Quest)

Các RPC dưới đây được thiết kế sẵn hợp đồng để Đợt 2 triển khai nối tiếp mà không phải sửa kiến trúc Đợt 1:

#### 1) Ghé thăm vườn bạn & Bạn NPC mẫu (Phase 4)
- **RPC `friend_get_garden`:**
  - Request: `{ "targetUserId": "uuid_or_npc_chu_cuoi" }`
  - Kiểm tra: `targetUserId` phải là NPC hợp lệ **hoặc** đang có quan hệ `STATE_FRIEND (0)` với caller.
  - Nếu là NPC (`npc_chu_cuoi`): trả về vườn mẫu sinh động từ `friend_config.json` (3 tầng mây, nhiều hoa/decor/pet đẹp, luôn có vài chậu cần tưới/bệnh để người chơi mới trải nghiệm tương tác).
  - Nếu là bạn thật: đọc read-only `player_cloud_layers`, `player_garden` (kèm tính toán trạng thái tăng trưởng + coin + bệnh tại thời điểm hiện tại bằng `recalcGardenAtNow`), `player_decor`, `player_pets`, `player_state/resources` (chỉ lấy `level`, không lộ `coin`/`gem` nhạy cảm).
  - Kèm thêm `interactionQuota` của caller hôm nay với người bạn này (còn bao nhiêu lượt tưới giúp, chữa bệnh, nhặt xu, thả sâu, đã tặng quà chưa).

#### 2) Tương tác giúp đỡ trên vườn bạn (Phase 5)
- **RPC `friend_help_water`:** `{ "targetUserId": "...", "slotId": "..." }`
  - Xác thực là bạn bè (hoặc NPC), kiểm tra quota ngày của caller (`dailyLimitTotal`, `dailyLimitPerFriend`), kiểm tra cây ở `slotId` thực sự đang cần tưới nước.
  - Cập nhật vườn chủ nhà với optimistic locking (`Version`) + retry tối đa 3 lần (tránh xung đột nếu chủ vườn đang online cùng thao tác).
  - Cộng thưởng cho người đi giúp (`coin`, `exp` -> có thể kích hoạt `levelUp`) + cộng `friendshipPoints` vào `friend_relation/{pairKey}`.
  - Ghi log vào `friend_garden_log/recent` của chủ vườn và gửi Notification `code = 102`.
  - Gọi `recordDailyQuestProgress(..., QuestActionHelpWaterFriend, 1)`.
- **RPC `friend_help_treat_disease`:** `{ "targetUserId": "...", "slotId": "..." }`
  - Tương tự `friend_help_water`, chữa bệnh giúp (không tốn thuốc của bạn hoặc dùng cơ chế miễn phí có giới hạn ngày cấu hình trong `friend_config.json`), nhận thưởng + điểm thân thiết + ghi Daily Quest `QuestActionHelpTreatFriend`.

#### 3) Tương tác vui / cạnh tranh trên vườn bạn (Phase 5)
- **RPC `friend_steal_coin`:** `{ "targetUserId": "...", "slotId": "..." }`
  - Chỉ cho phép khi chậu hoa của bạn đang có `flowerCoin` chờ nhặt vượt ngưỡng bảo vệ (VD: luôn để lại ít nhất 1 coin cho chủ vườn, chỉ lấy tối đa `stealCoinMaxPerPot` hoặc `stealCoinPercent`), kiểm tra quota ngày (`stealDailyLimitTotal`, `stealDailyLimitPerFriend`).
  - Trừ coin chờ ở chậu bạn -> cộng coin vào ví người đi thăm -> ghi log `friend_garden_log/recent` + gửi Notification `code = 103`.
- **RPC `friend_drop_bug`:** `{ "targetUserId": "...", "slotId": "..." }`
  - Cho phép thả bọ/sâu (có thể tốn 1 con bọ trong inventory hoặc dùng cooldown) lên cây đang phát triển của bạn chưa bị bệnh và không đang trong `DiseaseProtectionUntil`.
  - Kiểm tra `dropBugDailyLimitPerFriend` và `dropBugCooldownSeconds` để chống quấy rối.
  - Ghi log + gửi Notification `code = 103`.

#### 4) Tặng quà hàng ngày & Điểm thân thiết (Phase 6)
- **RPC `friend_send_gift`:** `{ "targetUserId": "..." }`
  - Mỗi cặp `(sender -> receiver)` chỉ gửi được 1 lần/ngày theo ICT (`UTC+7`).
  - Ghi quà vào `friend_inbox_gifts` của người nhận, cộng `friendshipPoints` cho cặp bạn bè, gửi Notification `code = 101`, ghi Daily Quest `QuestActionSendFriendGift`.
- **RPC `friend_list_gifts` & `friend_claim_gift`:**
  - Xem danh sách quà bạn bè đã gửi và bấm nhận từng món hoặc "Nhận tất cả" (tối đa `maxReceivePerDay` hộp/ngày), commit atomic bằng `nk.MultiUpdate`.
- **Điểm thân thiết (`Friendship`):**
  - Tự động tích lũy từ: giúp tưới (+5), giúp chữa bệnh (+10), tặng quà (+10).
  - Mốc cấp độ đọc từ `friend_config.json` (`friendshipLevels`), hiển thị trái tim/cấp thân thiết trên `FriendDetailPopup` và `VisitGardenBanner`.

#### 5) Tích hợp Daily Quest (Phase 6)
- Mở rộng hằng số action trong [daily_quest.go](file:///D:/UnityProject/vntm-be/daily_quest.go) và `isValidDailyQuestAction`:
  - `QuestActionAddFriend = "add_friend"`
  - `QuestActionVisitFriend = "visit_friend_garden"`
  - `QuestActionHelpWaterFriend = "help_water_friend"`
  - `QuestActionHelpTreatFriend = "help_treat_friend"`
  - `QuestActionSendFriendGift = "send_friend_gift"`
- Cập nhật `daily_quest_catalog.json` (tùy chọn bổ sung vòng nhiệm vụ xã hội khi Đợt 2 hoàn thiện; không bắt buộc làm hỏng các vòng hiện có).

---

## 6. Thiết kế Client Unity (`D:\UnityProject\vntm`)

### 6.1. Cấu trúc thư mục script đề xuất

Tạo mới thư mục `Assets/Scripts/Friend/` theo đúng chuẩn `Assets/Scripts/Quest/`:

```text
Assets/Scripts/Friend/
├── FriendDTOs.cs                 // Toàn bộ Request/Response DTO (JsonUtility)
├── FriendService.cs              // Singleton gọi RPC, cache state, quản lý Socket Presence & Notification
├── FriendPanelController.cs      // Gắn lên BottomBar/FriendPanel (thay thế DecorInventoryPanel)
├── FriendItemView.cs             // Gắn lên Assets/Prefabs/FriendItem.prefab
├── FriendBadgeView.cs            // Gắn lên nút Friend ở MainMenu & nút "+" trong FriendPanel
├── FriendDetailPopup.cs          // Popup xem thông tin bạn, nút Xóa / Chặn (+ Thăm vườn ở Phase 4)
├── FriendManagePopup.cs          // Popup mở từ nút "+": 4 tab Tìm bạn / Lời mời / Gợi ý / Đã chặn
├── FriendManageRowView.cs        // Prefab hàng người chơi dùng chung trong 4 tab của FriendManagePopup
└── Visit/                        // (Đợt 2 - Phase 4+)
    ├── VisitGardenController.cs  // Chuyển đổi Own <-> VisitingFriend mode trên GameScene
    ├── VisitGardenBannerUI.cs    // Thanh thông tin chủ vườn + nút Về nhà + nút Tặng quà / Log
    └── FriendGardenLogPopup.cs   // Nhật ký ai đã ghé thăm / giúp / thả sâu
```

### 6.2. Hành vi chi tiết của `FriendPanel` (BottomBar)

1. **Vị trí phần tử trong `FriendPanel/Viewport/Content` (`HorizontalLayoutGroup`):**
   - **Ô đầu tiên (index 0):** Nút **`"+"` (`AddFriendButton`)** cố định, có chấm đỏ + số badge khi `IncomingRequestCount > 0`. Bấm vào sẽ mở `FriendManagePopup` (nếu đang có lời mời mới thì tự mở thẳng tab **Lời mời**, ngược lại mở tab **Tìm bạn / Gợi ý**).
   - **Ô thứ hai (Đợt 2 - Phase 4):** Bạn NPC mẫu (`Chú Cuội`), có khung viền đặc trưng, luôn hiển thị `OnlineIcon`.
   - **Các ô tiếp theo:** Danh sách bạn bè thật (`FriendItem.prefab`), sắp xếp theo thứ tự:
     1. Bạn đang **Online** lên trước
     2. Sau đó theo **Level giảm dần**
     3. Sau đó theo **Tên A → Z**
2. **Cơ chế cập nhật mượt không giật lag:**
   - Khi `FriendPresenceChanged(userId, isOnline)` bắn ra: chỉ cập nhật `OnlineIcon` trực tiếp trên `FriendItemView` đang hiển thị (không `Destroy/Instantiate` lại toàn bộ danh sách đang cuộn). Chỉ sắp xếp lại khi người chơi đóng và mở lại `FriendPanel` hoặc sau khi thêm/xóa bạn.
3. **Tương tác với `MenuManager`:**
   - Khi bấm nút `+` mở `FriendManagePopup` hoặc bấm `FriendItem` mở `FriendDetailPopup`:
     - Khóa thao tác kéo camera (`CameraDragInertia2D.SetInputLocked(true)` và `CloudLayersCameraController.SetInputLocked(true)`) giống cơ chế `MenuLeftBottom.cs` đang dùng cho `ShopPanel`.
     - Khi đóng popup thì mở khóa lại camera.

### 6.3. Thiết kế `FriendManagePopup` (4 Tab)

- **Header:** Tiêu đề "Bạn bè" + thanh **Mã của bạn: `XXXX-XXXX`** + nút **Sao chép** (`GUIUtility.systemCopyBuffer`, hiện toast "Đã sao chép mã bạn bè") + nút đóng `X`.
- **Tab 1 — Tìm bạn (`Search`):**
  - Ô nhập `TMP_InputField` ("Nhập tên hoặc mã bạn bè...") + nút Tìm.
  - Danh sách kết quả (`FriendManageRowView`): Avatar, Tên, Level, Mã bạn bè, và nút hành động theo `relation`:
    - `none` -> nút **Kết bạn**
    - `invite_sent` -> nhãn **Đã gửi** (hoặc nút Hủy)
    - `invite_received` -> nút **Đồng ý**
    - `friend` -> nhãn **Bạn bè**
- **Tab 2 — Lời mời (`Requests`) [Badge số lời mời đến]:**
  - Phân 2 nhóm hoặc sub-toggle: **Lời mời đến** (nút `Đồng ý` / `Từ chối`) và **Đã gửi** (nút `Hủy lời mời`).
- **Tab 3 — Gợi ý (`Suggestions`):**
  - Tự tải `friend_get_recommendations` + nút **Làm mới** (có cooldown 3 giây tránh spam).
  - Mỗi dòng có nút **Kết bạn** (bấm xong chuyển ngay sang trạng thái `Đã gửi`).
- **Tab 4 — Đã chặn (`Blocked`):**
  - Liệt kê người chơi đang bị chặn kèm nút **Bỏ chặn**.

### 6.4. Thiết kế `Visit Mode` trên `GameScene` (Chuẩn bị cho Đợt 2 — Phase 4)

Thay vì tạo scene mới (tốn bộ nhớ và trùng lặp prefab mây/chậu/hoa/decor/pet), tái sử dụng ngay `GameScene` và `CloudManager` với enum:
```csharp
public enum GardenSessionMode
{
    OwnGarden,
    VisitingFriend
}
```
- Khi vào `VisitingFriend`:
  - Lưu nhẹ trạng thái camera/layer hiện tại của vườn mình.
  - Ẩn toàn bộ UI quản lý cá nhân (`MenuBottom` ngoại trừ `FriendPanel`, `ShopButton`, `QuestBtn`, `BauCuaBtn`), khóa toàn bộ drag-drop đặt chậu/trồng hạt/cất chậu/cất decor/cất pet.
  - Hiện `VisitGardenBannerUI` ở trên cùng: Avatar + Tên chủ vườn + Level + Điểm thân thiết + Nút **Tặng quà** + Nút **Về vườn mình**.
  - `CloudManager` nạp snapshot vườn bạn từ `friend_get_garden`.
  - Khi bấm **Về vườn mình**: khôi phục chế độ `OwnGarden` và nạp lại vườn bản thân từ cache/server.

---

## 7. Bảo mật, Chống gian lận & Hiệu năng

1. **Chống lạm dụng tìm kiếm / spam lời mời:**
   - Giới hạn độ dài từ khóa tìm kiếm (`2..64` ký tự), escape ký tự wildcard SQL (`%`, `_`, `\`) và luôn dùng parameterized query (`$1`, `$2`).
   - Giới hạn số lời mời đang chờ (`maxPendingSent = 50`) và giới hạn số bạn tối đa (`maxFriends = 100`).
2. **Bảo vệ riêng tư khi Chặn (`Block`):**
   - Kiểm tra cạnh block ở **cả 2 chiều** trong `friend_search`, `friend_get_recommendations`, `friend_send_request`, và `friend_get_garden`.
3. **Đồng bộ & chống race condition (Đợt 2):**
   - Khi bạn A tưới nước / nhặt xu trên vườn bạn B lúc B đang chơi: mọi ghi vào `player_garden` của B dùng `Version` (optimistic locking) + retry tối đa 3 lần, đảm bảo không bao giờ ghi đè mất dữ liệu cây trồng của B.
   - Mọi thao tác cộng thưởng/quà sử dụng `nk.MultiUpdate` atomic giống `daily_quest_rpc.go`.
4. **Hiệu năng truy vấn & tải danh sách:**
   - Gom tất cả `StorageRead` cho `player_state/resources` và `player_social/profile` thành 1 batch call duy nhất khi enrich `friend_list` / `friend_search` / `friend_get_recommendations`.
   - `FriendItemView` trên Client ưu tiên tái sử dụng object (object pooling hoặc cập nhật tại chỗ) và chỉ gọi `FollowUsersAsync` khi danh sách bạn thực sự thay đổi.

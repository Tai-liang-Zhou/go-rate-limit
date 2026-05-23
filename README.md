# go-rate-limit

Golang Gin RESTful API，以 GCRA 演算法實作 per-user rate limiting，Redis 作為共享狀態儲存。

## 專案結構

```
.
├── main.go               # Gin server 與路由設定
├── middleware/
│   ├── auth.go           # JWT 驗證 middleware
│   └── rate_limit.go     # GCRA rate limit middleware
├── handler/
│   └── handler.go        # API handlers
├── docker-compose.yml    # Redis（無持久化）
└── Dockerfile            # Multi-stage build
```

## 架構

```
Request → JWT Middleware → Rate Limit Middleware (Redis/GCRA) → Handler
```

所有 Pod 共用同一個 Redis instance，以 `user_id` 為 key 做 GCRA atomic counter。

## 啟動

```bash
# 啟動 Redis
docker compose up -d redis

# 啟動 Go server（localhost:8080）
go run .
```

或整套用 Docker Compose 啟動：

```bash
docker compose up
```

---

## API

### `GET /token?user_id=<id>`

產生測試用 JWT Token（有效期 1 小時）。

```bash
curl "http://localhost:8080/token?user_id=alice"
```

```json
{"token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...."}
```

### `GET /api/v1/hello`

受保護端點，需帶 JWT。

```bash
curl -D - \
  -H "Authorization: Bearer <TOKEN>" \
  http://localhost:8080/api/v1/hello
```

```
HTTP/1.1 200 OK
X-Ratelimit-Limit: 10
X-Ratelimit-Remaining: 8
X-Ratelimit-Reset: 1779540159

{"message": "hello", "user_id": "alice"}
```

### `GET /api/v1/profile`

```bash
curl -H "Authorization: Bearer <TOKEN>" \
  http://localhost:8080/api/v1/profile
```

```json
{"user_id": "alice", "created_at": "2026-05-23T20:42:39+08:00"}
```

---

## GCRA 行為驗證

以下實驗以 **bob (5 req/s, burst=5, emission_interval=200ms)** 為受測對象，對應 GCRA 演算法的關鍵行為。

> **參數換算**
> - `emission_interval` = 1s / 5 = 200ms（每 200ms 補一個 token）
> - `burst_tolerance` = 5 × 200ms = 1000ms（TAT 最多可被提前借用 1 秒）

---

### 情境 1：burst 瞬間耗盡

連續打 6 個請求，驗證 burst=5 的上限。

```bash
for i in $(seq 1 6); do
  STATUS=$(curl -s -o /dev/null -w "%{http_code}" \
    -H "Authorization: Bearer $TOKEN_BOB" \
    http://localhost:8080/api/v1/hello)
  echo "req #$i → $STATUS"
done
```

**實驗結果：**

```
req #1 → 200
req #2 → 200
req #3 → 200
req #4 → 200
req #5 → 200
req #6 → 429   ← burst=5 耗盡，第 6 個被擋
```

GCRA 內部 TAT 推進過程（emission_interval=200ms）：

| 請求 | now | TAT（前） | allow_at = new_TAT − burst_tolerance | 允許？ | TAT（後） |
|-----|-----|---------|--------------------------------------|------|---------|
| #1  | 0ms | 0       | 200 − 1000 = −800ms                  | ✅   | 200ms   |
| #2  | 0ms | 200ms   | 400 − 1000 = −600ms                  | ✅   | 400ms   |
| #3  | 0ms | 400ms   | 600 − 1000 = −400ms                  | ✅   | 600ms   |
| #4  | 0ms | 600ms   | 800 − 1000 = −200ms                  | ✅   | 800ms   |
| #5  | 0ms | 800ms   | 1000 − 1000 = 0ms                    | ✅   | 1000ms  |
| #6  | 0ms | 1000ms  | 1200 − 1000 = **+200ms**             | ❌   | 1000ms  |

---

### 情境 2：burst 耗盡後，等 1 個 emission_interval 恢復 1 個 slot

```bash
sleep 0.2   # 等 200ms = 1 個 emission_interval
STATUS=$(curl -s -o /dev/null -w "%{http_code}" \
  -H "Authorization: Bearer $TOKEN_BOB" \
  http://localhost:8080/api/v1/hello)
echo "wait 200ms → $STATUS"
```

**實驗結果：**

```
wait 200ms → 200   ← 補回 1 個 token，恢復通過
```

GCRA 不是「等到 window 重置」，而是**每 1 個 emission_interval 補一個 token**，Retry-After 精確反映這個時間。

---

### 情境 3：長時間閒置後，burst 不會無限累積

閒置 10 秒後重打 6 個，驗證「TAT 不會因為長時間沒打而給超過 burst 的配額」。

```bash
sleep 10
for i in $(seq 1 6); do
  STATUS=$(curl -s -o /dev/null -w "%{http_code}" \
    -H "Authorization: Bearer $TOKEN_BOB" \
    http://localhost:8080/api/v1/hello)
  echo "req #$i → $STATUS"
done
```

**實驗結果：**

```
req #1 → 200
req #2 → 200
req #3 → 200
req #4 → 200
req #5 → 200
req #6 → 429   ← 跟情境 1 完全一樣
```

GCRA 更新 TAT 時使用 `max(now, TAT)`：長時間沒打時 TAT 已遠小於 now，新的 TAT 從 `now` 起算，**不會讓你「補打」之前沒用的額度**。

---

### 情境 4：不同 user 完全隔離

bob 被 rate limited 後，alice / carol 不受影響。

```bash
# 先把 bob 打爆
for i in $(seq 1 10); do curl -s ... $TOKEN_BOB ...; done

echo "bob  (limit=5,  已超量) → $(http_status $TOKEN_BOB)"
echo "alice (limit=100, 新的) → $(http_status $TOKEN_ALICE)"
echo "carol (limit=10,  新的) → $(http_status $TOKEN_CAROL)"
```

**實驗結果：**

```
bob   (limit=5,  已超量) → 429
alice (limit=100, 新的)  → 200
carol (limit=10,  新的)  → 200
```

各 user 的 Redis key 獨立（`rate_limit:alice`、`rate_limit:bob`），TAT 互不干擾。

---

### 情境 5：429 的 Retry-After 精度

```bash
# 打爆 bob 後檢查 429 response headers
Retry-After: 0.138
X-RateLimit-Limit: 5
X-RateLimit-Remaining: 0
X-RateLimit-Reset: 1779541612
```

`Retry-After: 0.138` 表示距離下一個 token 補充還有 **138ms**（接近 emission_interval 200ms，差值來自請求的處理時間）。相比 Fixed Window 的「等下一個整分鐘」，GCRA 的 Retry-After 對 client 更友善。

---

## 測試

### 未帶 Token → 401

```bash
curl -o /dev/null -w "%{http_code}" http://localhost:8080/api/v1/hello
# 401
```

---

## Rate Limit 設計

| 項目 | 說明 |
|---|---|
| 算法 | GCRA，via `go-redis/redis_rate/v10` |
| Redis Key | `rate_limit:<user_id>` |
| 預設限制 | 10 req/s（burst = 10） |
| Token 補充速率 | 每 100ms 補一個 |
| Retry-After | 精確到毫秒，只等下一個 token |
| Headers | `X-RateLimit-Limit`、`X-RateLimit-Remaining`、`X-RateLimit-Reset` |
| Redis | 無持久化、LRU eviction、maxmemory 256mb |

### Per-user 設定

每個 user_id 可以設定不同的 RPS，未設定的使用 `defaultRPS`。設定在 `main.go` 的 `userLimits` map 中：

```go
userLimits := map[string]int{
    "alice": 100, // premium user
    "bob":   5,   // restricted user
}
limiter := middleware.NewRateLimiter(rdb, 10, userLimits) // default = 10 req/s
```

| user  | 限制來源      | RPS |
|-------|-------------|-----|
| alice | userLimits  | 100 |
| bob   | userLimits  | 5   |
| carol | defaultRPS  | 10  |

### K8s 多 Pod 說明

Redis 作為集中式 state store，所有 Pod 共用同一個計數器，rate limit 在跨 Pod 下仍然精確：

```
Pod 1 ──┐
Pod 2 ──┼──► Redis (rate_limit:<user_id>) ──► GCRA atomic counter
Pod 3 ──┘
```

### Redis 故障處理：Fail Open

Rate limiting 是保護性措施，不是安全邊界。Redis 不可用時選擇 **Fail Open**：跳過 rate limit 放行請求，確保 API 持續可用。

| Redis 狀態 | 行為 |
|---|---|
| 正常 | GCRA 正常執行 |
| 不可用 | 跳過 rate limit，log 告警，API 繼續回 200 |
| 恢復後 | rate limit 自動重新生效，不需重啟 |

```
Redis 掛掉
    ↓
limiter.Allow() 回傳 error
    ↓
log.Printf("[rate_limit] Redis error, failing open")
    ↓
c.Next()  // 放行，不擋
```

Redis 恢復後 `limiter.Allow()` 自動成功，無需任何介入。`log.Printf` 提供告警訊號，可接 Datadog / Grafana Loki 等監控系統。

### GCRA vs Fixed Window

| 情境 | Fixed Window | GCRA |
|---|---|---|
| 連發 N+1 req | 429，等到下一個 window | 429，等 ~100ms |
| window 邊界 2x 流量突刺 | 可能 | 不可能（流量永遠平滑） |
| Retry-After 精度 | 秒級（整個 window） | 毫秒級（下一個 token） |

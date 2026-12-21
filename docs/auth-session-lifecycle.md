# Authentication Session Lifecycle and Revocation

This document describes how Moistello sessions are created, rotated, listed, revoked, and cleaned up across devices, and defines the exact revocation guarantees operators can rely on (#929).

---

## 1. Session Anatomy and Storage

A single login session consists of three tokens plus device metadata stored in Redis:

| Artifact | Format | Storage Key in Redis | Default Lifetime | Purpose |
| --- | --- | --- | --- | --- |
| **Access token** | RS256-signed JWT (`userID`, `role`, `exp`, `kid`) | Stateless (not stored; blocklisted on revoke at `token:blocklist:<sha256(token)>`) | `auth.access_token_ttl` (`15m` in `config.go`; `240m` in `config/config.yaml`, overridable per user) | Authenticates API and WebSocket requests (`Authorization: Bearer <token>`) |
| **Refresh token** | 64 cryptographically random bytes (128 hex chars) | `session:<sha256(refreshToken)>` | `auth.refresh_token_ttl` (`168h` / 7 days) | Exchanges for a new token pair via `POST /v1/auth/refresh` |
| **CSRF token** | 32 cryptographically random bytes (64 hex chars) | `csrf:<sha256(accessToken)>` | Matches access token TTL | Bound to the bearer session; required on state-changing authenticated requests (`X-CSRF-Token`, see `docs/csrf.md`) |
| **User session index** | Redis Set of active session hashes | `user:sessions:<userID>` | Refreshed on session creation | Indexes all active device sessions for listing and bulk revocation |

### Session Creation (`session.Service.Create`)
When a user signs in (via registration/verification, password/email login, or wallet signature verification):
1. A new JWT access token, 64-byte refresh token, and 32-byte CSRF token are generated.
2. In a single Redis transaction (`TxPipeline`), the server writes:
   - `session:<sha256(refreshToken)>` with value `<userID>|<deviceInfo>|<unixTimestamp>|<role>` and TTL `auth.refresh_token_ttl`.
   - `csrf:<sha256(accessToken)>` with TTL equal to the access token TTL.
   - `SADD user:sessions:<userID> <sha256(refreshToken)>`.
3. If the pipeline fails, partial keys are rolled back immediately so no orphan session state is left behind.

### Request-Path Verification Order
For every authenticated route (`internal/api/router.go`):
1. **`AuthMiddleware`**: Verifies the JWT signature (supporting `jwt_current_kid` and `jwt_previous_kid` for zero-downtime key rotation) and checks `exp`.
2. **`TokenBlocklistMiddleware`**: Hashes the Bearer token with SHA-256 and checks `EXISTS token:blocklist:<sha256(token)>`.
   - If present -> `401 Unauthorized` (`"Token has been revoked"`).
   - If Redis is unreachable -> **fails closed** with `503 Service Unavailable` (`"Authentication service unavailable"`).
3. **`CSRFTokenValidator`**: Validates `X-CSRF-Token` against `csrf:<sha256(accessToken)>` on state-changing methods and WebSocket upgrades (also fails closed with `503` on Redis errors).

---

## 2. Token Lifetimes and Rotation

### Normal Refresh Rotation (`POST /v1/auth/refresh`)
1. `RefreshTokenBlocklistMiddleware` checks `token:blocklist:<sha256(refreshToken)>` in Redis (fails closed with `503` if Redis is unavailable; `401` if blocklisted).
2. `session.Service.Refresh` loads `session:<sha256(refreshToken)>`:
   - If missing/expired -> `401 Unauthorized`.
   - Checks `refresh:blocklist:<userID>`. If present -> immediately deletes `session:<sha256(refreshToken)>` and rejects with `401 Unauthorized`.
3. **Create-before-expire ordering**: A brand-new `(token, refreshToken, csrfToken)` pair is created first so a transient Redis failure cannot destroy the caller's existing session.
4. **60-second grace period**: The previous refresh session key (`session:<oldHash>`) has its TTL shortened to **60 seconds** (`Expire(oldKey, 60s)`). This allows concurrent/in-flight requests from the same client that raced with rotation to complete without spurious `401` errors, after which the old refresh token expires automatically.
5. **Role-change enforcement (`sessionMatchesCurrentRole`)**: Before returning the new token pair, `SessionHandler.Refresh` compares the role embedded in the refreshed JWT against the user's current role in PostgreSQL:
   - If the user's role changed (promotion or demotion) since the session was minted, the server revokes **all** sessions for that user (`RevokeAllSessions`), blocklists the newly minted access token, logs security event `session.role_mismatch`, and returns `401 Unauthorized` forcing fresh authentication at the new privilege level.

### Privilege-Change Rotation (`sessionRotator`)
Security-sensitive account changes (such as `POST /v1/auth/password/change`) rotate sessions atomically:
1. Calls `RevokeAllSessions(ctx, userID, "")` to invalidate every existing session across all devices.
2. Extracts the calling Bearer access token's `exp` claim and blocklists it via `BlocklistToken`.
3. Issues a fresh `(token, refreshToken, csrfToken)` pair at the user's current role and returns it in the response (or sets `"reauthRequired": true` if issuing the replacement fails — old sessions remain revoked either way).

---

## 3. Per-Device Session Listing and Revocation

### Listing Active Sessions
- Handler: `SessionHandler.ListSessions` (Swagger `GET /auth/sessions`) / `session.Service.List`.
- Reads every session hash from `user:sessions:<userID>` and fetches the corresponding `session:<hash>` entry.
- Returns per-device metadata for each active session:
  - `id`: SHA-256 hash identifying the session (never the raw refresh token).
  - `device` / `deviceInfo`, `user_agent`, `ip_address`: client device metadata recorded at login.
  - `created_at`, `last_active`: timestamps.
  - `is_current`: boolean indicating whether the entry matches the caller's current token hash.

### Revoking a Single Device Session
- Route: `DELETE /v1/sessions/:id` (`SessionHandler.RevokeSessionByID`), with ownership-verified variant `SessionHandler.RevokeDeviceSession` (`DELETE /auth/sessions/{id}`).
- Behavior:
  1. `RevokeDeviceSession` verifies ownership via `SISMEMBER user:sessions:<userID> <id>`, returning `404 Not Found` if the session does not exist or belongs to another user.
  2. Deletes `session:<id>` and removes `<id>` from `user:sessions:<userID>` (`SREM`).
- **Revocation semantics for single-device revocation**:
  - **Refresh capability**: Revoked **immediately**. The target device cannot mint new tokens via `POST /v1/auth/refresh`.
  - **Existing access token on that device**: Because access tokens are stateless JWTs and the server does not store raw access tokens for other devices, an already-issued access token on that revoked device remains valid until its short `auth.access_token_ttl` expires.
  - **Other devices**: Completely unaffected; their sessions and refresh tokens remain active.

---

## 4. Logout Behavior Across Devices

### Endpoint
`POST /v1/auth/logout` (Swagger alias: `DELETE /v1/auth/sessions`), authenticated with `Authorization: Bearer <accessToken>` and `X-CSRF-Token`.

### What Logout Does (Global / All-Device Termination)
Calling `POST /v1/auth/logout` performs **four** actions in order (`internal/api/handler/session_handler.go`):
1. **Immediately blocklists the calling access token**: Parses the Bearer JWT's `exp` claim (`ExtractTokenExpiry`) and sets `token:blocklist:<sha256(accessToken)>` in Redis with TTL equal to the remaining lifetime (`time.Until(exp)`). Any subsequent API call using that access token is immediately rejected with `401 Unauthorized`.
2. **Deletes all tracked sessions across every device**: Reads all hashes from `user:sessions:<userID>` and pipelines `DEL session:<hash>` for every device plus `DEL user:sessions:<userID>`.
3. **Sets a user-wide refresh blocklist**: Writes `refresh:blocklist:<userID>` in Redis with a **7-day (`168h`) TTL** (`BlocklistUserRefreshTokens`). Even if a device held a refresh token whose hash was not in the index set (e.g., an in-flight rotation grace key), `session.Service.Validate` and `session.Service.Refresh` check `refresh:blocklist:<userID>`, delete the session key on sight, and reject the request.
4. **Explicitly deletes an optional body refresh token**: If the client passes `{"refreshToken": "..."}` in the JSON body, the handler also deletes `session:<sha256(refreshToken)>` directly.

### Cross-Device Impact Summary

| Action | Calling Device Access Token | Calling Device Refresh Token | Other Devices' Refresh Tokens | Other Devices' Access Tokens |
| --- | --- | --- | --- | --- |
| **`POST /v1/auth/logout`** | Immediately rejected (`401`, blocklisted) | Immediately deleted & blocklisted | Immediately deleted & blocklisted (`refresh:blocklist:<userID>`, 7d) | Valid until `auth.access_token_ttl` expires; cannot refresh |
| **`DELETE /v1/sessions/:id`** (another device) | Unchanged | Unchanged | Target device immediately deleted; other devices unchanged | Target device valid until `auth.access_token_ttl` expires; cannot refresh |
| **`POST /v1/auth/password/change`** | Immediately blocklisted; replaced with fresh pair | Immediately revoked; replaced with fresh pair | Immediately revoked across all devices | Valid until `auth.access_token_ttl` expires; cannot refresh |
| **Role change detected on refresh** | Newly minted token blocklisted; `401` returned | Immediately revoked | Immediately revoked across all devices | Valid until `auth.access_token_ttl` expires; cannot refresh |

---

## 5. Background Cleanup of Expired Sessions

Individual `session:<hash>` keys expire automatically via Redis TTL, but Redis Sets (`user:sessions:<userID>`) do not support per-member TTLs. Left unpruned, expired hashes would accumulate in `user:sessions:<userID>`.

`session.Cleaner` (`internal/domain/auth/session/cleanup.go`) is the single scheduled owner of expired-session reclamation:
- Runs on every API server replica at `auth.cleanup_interval` (default `5m`) with random per-replica delay up to `auth.cleanup_jitter` (default `30s`).
- Acquires a distributed Redis lock `lock:session-cleanup` (TTL `5m`) so only one replica sweeps per tick.
- Scans `user:sessions:*` in batches (`COUNT 200`), removes dangling member hashes whose `session:<hash>` key no longer exists, deletes now-empty index sets, and deletes expired rows from the legacy PostgreSQL `sessions` table.

---

## 6. Operator Reference: Redis Keys and Failure Modes

| Redis Key Pattern | TTL | Written By | Checked By | On Redis Outage |
| --- | --- | --- | --- | --- |
| `session:<sha256(refreshToken)>` | `auth.refresh_token_ttl` (60s during refresh grace) | `session.Service.Create`, `Refresh` | `session.Service.Validate`, `Refresh`, `List` | Refresh/login fails (`401`/`500`) |
| `user:sessions:<userID>` | Refreshed on session create | `session.Service.Create` | `List`, `Revoke`, `RevokeAll`, `Logout`, `Cleaner` | Listing/revocation degraded |
| `token:blocklist:<sha256(token)>` | Remaining JWT `exp` | `BlocklistToken` (`Logout`, `ChangePassword`, role mismatch) | `TokenBlocklistMiddleware`, `RefreshTokenBlocklistMiddleware` | **Fail closed (`503`)** |
| `refresh:blocklist:<userID>` | `168h` (7 days) | `BlocklistUserRefreshTokens` (`Logout`) | `session.Service.Validate`, `Refresh` | **Fail closed** (validation returns error) |
| `csrf:<sha256(accessToken)>` | Access token TTL | `session.Service.Create` | `CSRFTokenValidator` | **Fail closed (`503`)** |
| `lock:session-cleanup` | `5m` | `session.Cleaner` | `session.Cleaner` | Sweep skipped until next tick |

> **Operational note on `refresh:blocklist:<userID>`**: Because `Logout` sets `refresh:blocklist:<userID>` for 7 days, keep in mind that if a user logs out and immediately signs back in, any newly created session's `Refresh` call checks `refresh:blocklist:<userID>` until that key is cleared or expires. Operators investigating unexpected `401` responses on `POST /v1/auth/refresh` after a recent logout should inspect `TTL refresh:blocklist:<userID>` in Redis.

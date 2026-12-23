# Admin Endpoint Role Matrix

Privileged-access audit sheet for operators: every admin endpoint, the
credential it requires, and the handler that serves it. This table is not
hand-maintained prose — `TestAdminEndpointRoleMatrix`
(`internal/api/adminmatrix/admin_matrix_test.go`) parses it and checks it
against the route registration in `internal/api/router.go` and the role
check in `internal/api/middleware/auth.go`, so adding, removing, or
re-gating an admin route without updating this file fails CI.

## How admin access is enforced

- All `/v1/admin/*` routes are registered in `internal/api/router.go` on the
  `admin` group, nested inside `authenticated`. A request must therefore pass,
  in order: `AuthMiddleware` (valid JWT), `TokenBlocklistMiddleware`,
  `CSRFTokenValidator` (state-changing methods), `IdempotencyMiddleware`,
  then `AdminMiddleware`, then the per-resource `admin` rate limiter.
- `AdminMiddleware` (`internal/api/middleware/auth.go`) admits exactly one
  role: the JWT `role` claim must equal `admin`. There are no sub-roles,
  scopes, or per-endpoint role tiers today — every endpoint below requires
  the same `admin` role, and any other authenticated role (e.g. `user`) is
  rejected with `403 {"success":false,"error":"admin access required"}`.
  Unauthenticated requests are rejected earlier with `401`.
- `GET /metrics` is the one privileged endpoint outside the JWT role system:
  it requires the `X-Admin-API-Key` header (`AdminAPIKeyMiddleware`, primary
  or secondary key; see `admin-key-rotation.md`). It is listed here so the
  audit covers it, with auth type `admin-api-key` instead of a role.

## Matrix

| Method | Path | Required auth | Handler | Notes |
| --- | --- | --- | --- | --- |
| GET | /v1/admin/users | admin | AdminHandler.ListUsers | List users |
| GET | /v1/admin/users/deleted | admin | AdminHandler.ListDeletedUsers | Soft-deleted users awaiting review |
| POST | /v1/admin/users/:id/restore | admin | AdminHandler.RestoreUser | Restore a soft-deleted user |
| GET | /v1/admin/circles | admin | AdminHandler.ListCircles | List circles |
| GET | /v1/admin/circles/:id/inspect | admin | AdminHandler.InspectCircleState | Inspect one circle's state |
| GET | /v1/admin/audit-log | admin | AdminHandler.GetAuditLog | Read the audit log |
| GET | /v1/admin/metrics | admin | AdminHandler.GetMetrics | Platform aggregate metrics (JSON) |
| GET | /v1/admin/feature-flags | admin | AdminHandler.ListFeatureFlags | List feature flags |
| GET | /v1/admin/feature-flags/:flag | admin | AdminHandler.GetFeatureFlag | Read one feature flag |
| POST | /v1/admin/feature-flags | admin | AdminHandler.UpdateFeatureFlag | Create/update a feature flag |
| DELETE | /v1/admin/feature-flags/:flag | admin | AdminHandler.DeleteFeatureFlag | Delete a feature flag |
| GET | /v1/admin/jobs/dead-letter | admin | AdminJobQueueHandler.GetDeadLetterJobs | Inspect dead-letter jobs |
| POST | /v1/admin/jobs/dead-letter/:id/retry | admin | AdminJobQueueHandler.RetryDeadLetterJob | Retry a dead-letter job |
| GET | /v1/admin/indexer/dead-letter | admin | AdminIndexerHandler.GetDeadLetterEvents | Inspect dead-letter indexer events |
| POST | /v1/admin/indexer/dead-letter/:id/resolve | admin | AdminIndexerHandler.ResolveDeadLetterEvent | Resolve a dead-letter indexer event |
| GET | /metrics | admin-api-key | promhttp.Handler | Prometheus scrape; `X-Admin-API-Key` header, not a JWT role |

## Operator notes

- **Auditing who has access:** anyone whose account carries the `admin` role
  can call every `/v1/admin/*` endpoint above — there is no read-only admin
  tier. Treat role grants as full operator access, including feature-flag
  writes, user restore, and dead-letter retry/resolve.
- **State-changing calls** (`POST`/`DELETE` rows) additionally need a valid
  `X-CSRF-Token` bound to the caller's bearer token, like every authenticated
  mutation. A `403` saying `missing CSRF token` is the CSRF gate, not the
  role gate; `admin access required` is the role gate.
- **Rate limiting:** the whole `/v1/admin` group sits behind the per-resource
  `admin` limiter (`cfg.RateLimit.AdminLimit` / `AdminWindowSeconds`,
  fail-closed), so bulk operator scripts can be throttled even with a valid
  admin token.
- **`/metrics` keys are separate from user roles.** Rotating or revoking a
  user's `admin` role does not affect the Prometheus API keys, and vice
  versa. Key rotation procedure: `admin-key-rotation.md`.
- **Keeping this matrix true:** when you add or remove an admin route, update
  the table in the same change. The regression test fails (naming the
  endpoint) if a registered `/v1/admin/*` route is missing here, if a row
  here is no longer registered, if a row's required auth does not match the
  middleware behaviour, or if the named handler is not the registered one.

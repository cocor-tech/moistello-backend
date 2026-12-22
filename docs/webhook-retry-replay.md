# Webhook Retry, Idempotency, and Replay Policy

This document outlines the delivery guarantees, retry schedule, idempotency key semantics, and manual replay procedures for Moistello webhooks.

## 1. Retry Schedule and Backoff

Webhooks are dispatched durably with automatic retries on failure (e.g., non-2xx HTTP response or connection timeout). The dispatcher employs an exponential backoff schedule with jitter:

- **Attempt 1**: Immediate
- **Attempt 2**: 5 seconds
- **Attempt 3**: 30 seconds
- **Attempt 4**: 2 minutes
- **Attempt 5**: 10 minutes
- **Attempt 6**: 30 minutes
- **Max Retries**: 6 attempts over ~43 minutes before moving the event to the dead-letter queue (DLQ).

## 2. Idempotency Key Semantics

Every webhook delivery includes an `X-Webhook-Idempotency-Key` HTTP header (or an event unique ID in the JSON payload body under `id`).

- **Deduplication**: Consumers must use this idempotency key to safely deduplicate webhook events. If your endpoint receives the same event multiple times due to network partitions or retry races, processing it once and returning a `2xx` status on subsequent identical deliveries prevents double-processing.
- **Storage**: Keys should be tracked in a persistent data store with an appropriate time-to-live (e.g., 7 days).

## 3. Replay Procedure

If a consumer experiences extended downtime or data loss and needs historical webhook events redelivered:

1. Contact Moistello platform support or use the administrative API/dashboard (if granted `admin` privileges).
2. Specify the target time window or specific event IDs requiring replay.
3. Replayed events preserve their original `X-Webhook-Idempotency-Key` and include an additional `X-Webhook-Replayed: true` header to distinguish them from primary live dispatches.
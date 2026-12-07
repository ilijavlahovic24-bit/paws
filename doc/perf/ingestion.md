# Ingestion performance

Tool: `tools/loadgen` (Go), 10% duplicate event IDs, batch size 100, 4 workers.
Ingestion, control-plane, Postgres and Kafka (single broker) all run on the same machine.

## Results

| Run | Events | Throughput | p50 | p95 | p99 | 429 responses | Failed requests |
|---|---|---|---|---|---|---|---|
| Short burst (within limiter burst) | 5,000 | 13,119 events/s | 4.9 ms | 320 ms* | 320 ms* | 0 | 0 |
| Long run (limiter-bound) | 100,000 | 1,052 events/s | 3.6 ms | 7.1 ms | 10.3 ms | 376 | 0 |

\* Only 50 requests were sent, so p95 and p99 are the same value: the slowest request. This is most likely the first request per worker, which pays for connection setup, the cold key cache and the first Kafka write.

## Notes

- Throughput in the long run is capped by the per-tenant rate limiter (1,000 events/s, burst 5,000), not by the service. The short burst run shows the service itself handles about 13k events/s locally.
- Latency is measured per request (one batch of 100 events) and only counts accepted requests (HTTP 200). Throttled requests (429) are retried by the load generator after 1 second and are not included in the latency numbers.
- The 10% duplicates are intentionally accepted by ingestion. Ingestion is stateless; authoritative deduplication is the aggregator's job (Phase 3).

## Delivery verification

- Sum of end offsets of topic `usage.events.v1` after both runs: 105,003 (5,000 + 100,000 from the runs plus 3 earlier smoke-test messages).
- Every accepted event is in the topic: no loss, no unexpected extra messages.
- All messages are in partition 0 because the message key is `tenant_id` and the test used a single tenant. Per-tenant ordering is preserved at the cost of one consumer per tenant. The key can be changed later if one tenant becomes too large for a single partition.

## Findings

- With Kafka down, every request hung until the client's 10 s timeout (50 failed requests, 2m10s total). `/readyz` currently does not check Kafka, so this failure is not visible from the health endpoints. Planned improvement: make `/readyz` check Kafka connectivity.
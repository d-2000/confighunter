# Initial scoring model (version 1)

This document describes the first explainable scoring implementation. It is a provisional baseline, not a calibrated production ranking model.

## Configuration score

Only `tcp_connect` observations from the last 30 days are considered. Each persisted test result with at least one configured sample is one benchmark-run observation.

The score is composed from available measurements:

- TCP connection reliability: 50% weight.
- Median TCP connection latency: 30% weight, transformed as `100 * exp(-latency_ms / 500)`.
- Mean jitter across results with more than one successful sample: 20% weight, transformed as `100 * exp(-jitter_ms / 250)`.

Weights are renormalized when latency or jitter is unavailable. A quick one-sample test therefore does not receive a fictitious perfect jitter score, and a failed run with no latency measurement does not receive a fictitious zero-latency score.

A score is emitted only after at least three observations and when the newest observation is no older than 30 days. The result is explicitly labelled `tcp_connect`; it does not represent a VLESS/VMess/Trojan/SS handshake, TLS/transport behavior, proxy throughput, upload speed, or download speed.

## Source score

Only source fetch snapshots from the last 30 days are considered.

- Fetch success rate: 80% weight. `success` and `not_modified` count as successful fetches.
- Source breadth: 20% weight, scaled linearly to 100 at 20 linked configs.

A score is emitted only after at least three fetch observations and when the newest fetch is no older than 30 days.

## Confidence and freshness

Confidence is independent of the score:

`confidence = min(observations / 10, 1) * exp(-age_days / 30) * 100`

The minimum of three observations is a publication gate, not a claim of statistical certainty. The initial implementation does not yet have region-specific probe diversity; all config scores are stored under the `global` region and must not be interpreted as Iran-specific results.

## Persistence and API

Each recalculation retires the previous current rows and inserts a versioned snapshot. Historical rows are retained. The administrator-only endpoints are:

- `POST /admin/scoring/recalculate`
- `GET /admin/scoring/configs`
- `GET /admin/scoring/sources`

The weights and thresholds require calibration against a representative historical dataset before public ranking or automated recommendations are enabled.

# Regional scoring model (config version 2, source version 3)

This document describes the initial explainable scoring implementation with region-scoped config observations. It remains a provisional baseline, not a calibrated production ranking model.

## Configuration score

Only `tcp_connect` observations from the last 30 days are considered. Each persisted test result with at least one configured sample is one benchmark-run observation. Results are grouped by the `test_runs.region` value attached to the run; observations from different regions are never combined into one config score.

A score is emitted separately for each config and region. Existing configs without a benchmark result produce an `insufficient_data` row under `global`; benchmark results use the explicit region stored on their test run (currently the external control-plane benchmark uses `external`). The region is a label on the run, not proof that a remote probe is authenticated or that its network location has been verified.

The score is composed from available measurements:

- TCP connection reliability: 50% weight. Reliability is the average of each result's `reliability_pct` weighted by its `sample_count`, so a 20-sample run counts more than a 1-sample run.
- Median TCP connection latency: 30% weight, transformed as `100 * exp(-latency_ms / 500)`.
- Mean jitter across results with more than one successful sample: 20% weight, transformed as `100 * exp(-jitter_ms / 250)`.

Weights are renormalized when latency or jitter is unavailable. A quick one-sample test therefore does not receive a fictitious perfect jitter score, and a failed run with no latency measurement does not receive a fictitious zero-latency score.

A score is emitted only after at least three observations and when the newest observation is no older than 30 days. The result is explicitly labelled `tcp_connect`; it does not represent a VLESS/VMess/Trojan/SS handshake, TLS/transport behavior, proxy throughput, upload speed, or download speed.

## Source score (version 3)

Source scores remain global. Version 2 scored a source only on whether its URL could be fetched, which let a reachable feed of dead links outrank a feed of working configs. Version 3 scores what the source publishes:

| Component | Weight | Meaning |
| --- | --- | --- |
| Config quality | 45% | Median current score of the source's tested configs |
| Fetch success | 20% | `success`/`not_modified` share of snapshots in the last 30 days |
| Originality | 15% | Share of its configs that no other source had published earlier (ties count as original) |
| Supply | 10% | Configs first seen from this source in the last 7 days, 100 at 10 or more |
| Breadth | 10% | Linked configs, 100 at 20 or more |

For config quality each config contributes one score: the current `scored` row from the `iran-vps` region if it exists, otherwise any non-`external` region, otherwise `external`. A source is `insufficient_data` until at least three of its configs have a scored result, in addition to the three fetch observations and a fetch within 30 days. Coverage (`tested configs / min(linked configs, 20)`) lowers **confidence**, not the score.

## Confidence and freshness

Confidence is independent of the score:

`confidence = min(observations / 10, 1) * exp(-age_days / 30) * 100`

Source confidence is additionally multiplied by the coverage factor above.

The minimum of three observations is a publication gate, not a claim of statistical certainty. Region-scoped aggregation prevents cross-region mixing, but it does not establish probe authenticity, ISP identity, or representativeness. No Iran-specific score exists until a real authenticated Iran probe submits runs with the `iran-vps` region label.

## Persistence and API

A recalculation writes a **new history row only when the score, its status or its observation count changes** (or when the source model version changes). Otherwise the current row is refreshed in place (confidence, components, `calculated_at`), so history grows with real changes instead of with configs x regions x recalculations. Current rows whose config/region no longer appears are retired. Retired rows older than `SCORE_HISTORY_RETENTION` (default 90 days) are deleted by the scheduler once a day; current rows are never deleted. `POST /admin/scoring/recalculate` returns both `score_version` and `source_score_version`.

The administrator-only endpoints are:

- `POST /admin/scoring/recalculate`
- `GET /admin/scoring/configs` — all regions, or filter with `?region=external` / `?region=iran-vps`
- `GET /admin/scoring/sources` — global source scores

Region labels are lowercase identifiers of up to 32 characters. The weights and thresholds require calibration against a representative historical dataset before public ranking or automated recommendations are enabled.

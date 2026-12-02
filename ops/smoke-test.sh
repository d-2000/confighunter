#!/usr/bin/env bash
set -Eeuo pipefail

psql_db() {
  docker compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -U confighunter -d confighunter "$@"
}

if [[ -z "$(docker compose ps --status running -q worker)" ]]; then
  echo "Worker service is not running; refusing to enqueue the smoke job" >&2
  exit 1
fi

pending="$(psql_db -Atqc "SELECT count(*) FROM jobs WHERE queue_name = 'collector' AND status IN ('queued', 'running')")"
if [[ "$pending" != "0" ]]; then
  echo "Collector queue is not idle ($pending queued/running jobs); drain it before the smoke test" >&2
  exit 1
fi

run_id="$(date -u +%Y%m%dT%H%M%S)-$(date +%s%N)"
job_id="$(psql_db -Atqc "INSERT INTO jobs
  (job_type, status, payload, queue_name, priority, max_attempts, dedupe_key)
  VALUES ('ops_smoke_probe', 'queued', '{}'::jsonb, 'collector', 100, 1, 'ops-smoke:$run_id')
  RETURNING id")"

echo "Enqueued no-network worker sentinel job: $job_id"
deadline=$((SECONDS + 120))
job_status=""
while (( SECONDS < deadline )); do
  job_status="$(psql_db -Atqc "SELECT status FROM jobs WHERE id = '$job_id'::uuid")"
  case "$job_status" in
    failed|succeeded|cancelled) break ;;
  esac
  sleep 2
done

if [[ "$job_status" != "failed" ]]; then
  echo "Worker sentinel did not reach expected failed state (status: $job_status)" >&2
  exit 1
fi

read -r attempts job_events attempt_rows <<EOF
$(psql_db -At -F ' ' -c "
  SELECT
    (SELECT attempts FROM jobs WHERE id = '$job_id'::uuid),
    (SELECT count(*) FROM job_events WHERE job_id = '$job_id'::uuid),
    (SELECT count(*) FROM job_attempts WHERE job_id = '$job_id'::uuid);
")
EOF

if [[ "${attempts:-0}" -ne 1 || "${job_events:-0}" -lt 2 || "${attempt_rows:-0}" -ne 1 ]]; then
  echo "Unexpected worker job history: attempts=$attempts events=$job_events attempt_rows=$attempt_rows" >&2
  exit 1
fi

audit_source_id="ops-smoke-$job_id"
psql_db -c "INSERT INTO collector_audit_events
  (occurred_at, source_id, event_type, host, error_code)
  VALUES (now(), '$audit_source_id', 'ops_smoke', 'ops-smoke.invalid', 'sentinel_job_processed')"

audit_count="$(psql_db -Atqc "SELECT count(*) FROM collector_audit_events
  WHERE source_id = '$audit_source_id' AND event_type = 'ops_smoke'")"
if [[ "$audit_count" != "1" ]]; then
  echo "Expected exactly one durable ops_smoke audit event; found $audit_count" >&2
  exit 1
fi

echo "Worker job status: $job_status; attempts: $attempts; job events: $job_events; audit events: $audit_count"
echo "Controlled worker/job/audit smoke test passed; no source URL was fetched."

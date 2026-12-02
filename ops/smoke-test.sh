#!/usr/bin/env bash
set -Eeuo pipefail

: "${SOURCE_ID:?Set SOURCE_ID to an existing registered source UUID}"
[[ "$SOURCE_ID" =~ ^[0-9a-fA-F-]{36}$ ]] || {
  echo "SOURCE_ID must be a UUID" >&2
  exit 2
}

psql_db() {
  docker compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -U confighunter -d confighunter "$@"
}

status="$(psql_db -Atqc "SELECT status FROM sources WHERE id = '$SOURCE_ID'::uuid")"
if [[ "$status" != "active" ]]; then
  echo "Selected source is not active; refusing to enqueue a live fetch" >&2
  exit 1
fi

run_id="$(date -u +%Y%m%dT%H%M%S)-$(date +%s%N)"
audit_before="$(psql_db -Atqc "SELECT count(*) FROM collector_audit_events WHERE source_id = '$SOURCE_ID'")"
job_id="$(psql_db -At -v source_id="$SOURCE_ID" -v run_id="$run_id" -c "
  INSERT INTO jobs (job_type, status, payload, queue_name, priority, max_attempts, dedupe_key)
  VALUES ('collect_source', 'queued', jsonb_build_object('source_id', :'source_id'),
          'collector', 10, 1, 'ops-smoke:' || :'source_id' || ':' || :'run_id')
  RETURNING id;
")"

echo "Enqueued controlled collect_source job: $job_id"
deadline=$((SECONDS + 120))
job_status=""
while (( SECONDS < deadline )); do
  job_status="$(psql_db -Atqc "SELECT status FROM jobs WHERE id = '$job_id'::uuid")"
  case "$job_status" in
    succeeded|failed|cancelled) break ;;
  esac
  sleep 2
done

if [[ "$job_status" != "succeeded" && "$job_status" != "failed" ]]; then
  echo "Job did not reach a terminal state within 120 seconds (status: $job_status)" >&2
  exit 1
fi

read -r attempts attempt_events audit_events <<EOF
$(psql_db -At -F ' ' -c "
  SELECT
    (SELECT attempts FROM jobs WHERE id = '$job_id'::uuid),
    (SELECT count(*) FROM job_events WHERE job_id = '$job_id'::uuid),
    (SELECT count(*) FROM collector_audit_events WHERE source_id = '$SOURCE_ID');
")
EOF

audit_delta=$((${audit_events:-0} - ${audit_before:-0}))
echo "Job status: $job_status; attempts: $attempts; job events: $attempt_events; new source audit events: $audit_delta"
if [[ "$job_status" != "succeeded" || "${attempts:-0}" -lt 1 || "${attempt_events:-0}" -lt 2 || "$audit_delta" -lt 1 ]]; then
  echo "Controlled job/audit smoke test failed" >&2
  exit 1
fi

echo "Controlled job and durable audit smoke test passed."

-- name: CreateJob :one
INSERT INTO jobs(id,type,subject_id,dedupe_key,payload_json,next_attempt_at,created_at)
VALUES(?,?,?,?,?,?,?) RETURNING *;

-- name: ClaimJob :one
UPDATE jobs SET state='running',attempt=attempt+1,lease_generation=lease_generation+1,
    lease_until=sqlc.arg(lease_until),error_code=NULL,progress_json=NULL
WHERE id=(
    SELECT available.id FROM jobs AS available WHERE
      (available.state IN ('queued','retry_wait') AND available.next_attempt_at<=sqlc.arg(now)) OR
      (available.state='running' AND available.lease_until<=sqlc.arg(now))
    ORDER BY available.created_at,available.id LIMIT 1
)
RETURNING *;

-- name: GetLeasedJob :one
SELECT * FROM jobs WHERE id=sqlc.arg(id) AND lease_generation=sqlc.arg(generation) AND state='running'
  AND lease_until>sqlc.arg(now);

-- name: HeartbeatJob :execrows
UPDATE jobs SET lease_until=sqlc.arg(until)
WHERE id=sqlc.arg(id) AND lease_generation=sqlc.arg(generation) AND state='running' AND lease_until>sqlc.arg(now);

-- name: ClaimJobKinds :one
UPDATE jobs SET state='running',attempt=attempt+1,lease_generation=lease_generation+1,
 lease_until=sqlc.arg(lease_until),error_code=NULL,progress_json=NULL
WHERE id=(SELECT available.id FROM jobs AS available WHERE
 ((available.type='complete' AND CAST(sqlc.arg(completion) AS INTEGER)=1) OR
  (available.type='ingest' AND CAST(sqlc.arg(ingest) AS INTEGER)=1) OR
  (available.type='poster' AND CAST(sqlc.arg(poster) AS INTEGER)=1) OR
  (available.type='cleanup' AND CAST(sqlc.arg(cleanup) AS INTEGER)=1) OR
  (available.type='delete' AND CAST(sqlc.arg(deletion) AS INTEGER)=1)) AND
 ((available.state IN ('queued','retry_wait') AND available.next_attempt_at<=sqlc.arg(now)) OR
  (available.state='running' AND available.lease_until<=sqlc.arg(now)))
 ORDER BY available.created_at,available.id LIMIT 1)
RETURNING *;

-- name: ReleaseLeasedJob :execrows
UPDATE jobs SET state='queued',attempt=max(0,attempt-1),lease_until=NULL,
 lease_generation=lease_generation+1,next_attempt_at=sqlc.arg(next_attempt_at),error_code=NULL,progress_json=NULL
WHERE id=sqlc.arg(id) AND lease_generation=sqlc.arg(generation) AND state='running' AND lease_until>sqlc.arg(now);

-- name: GetJob :one
SELECT * FROM jobs WHERE id=?;

-- name: ListJobsForStartup :many
SELECT * FROM jobs WHERE id>sqlc.arg(after_id) ORDER BY id LIMIT sqlc.arg(limit_count);

-- name: ResetInterruptedJob :execrows
UPDATE jobs SET state='queued',attempt=max(0,attempt-1),lease_until=NULL,
 lease_generation=lease_generation+1,next_attempt_at=?,error_code=NULL,progress_json=NULL
WHERE id=? AND lease_generation=? AND state='running';

-- name: BoundRetryWait :execrows
UPDATE jobs SET next_attempt_at=sqlc.arg(bound)
WHERE id=sqlc.arg(id) AND state='retry_wait' AND next_attempt_at>sqlc.arg(bound);

-- name: MakeQueuedJobAvailable :execrows
UPDATE jobs SET next_attempt_at=sqlc.arg(now)
WHERE id=sqlc.arg(id) AND state='queued' AND next_attempt_at>sqlc.arg(now);

-- name: DeleteLeasedJob :execrows
DELETE FROM jobs WHERE id=sqlc.arg(id) AND lease_generation=sqlc.arg(generation) AND state='running' AND lease_until>sqlc.arg(now);

-- name: FailLeasedJob :execrows
UPDATE jobs SET state=sqlc.arg(state),next_attempt_at=sqlc.arg(next_attempt_at),
    lease_until=NULL,error_code=sqlc.arg(error_code),progress_json=sqlc.narg(progress_json)
WHERE id=sqlc.arg(id) AND lease_generation=sqlc.arg(generation) AND state='running' AND lease_until>sqlc.arg(now);

-- name: RecordUploadProgress :execrows
UPDATE jobs SET progress_json=sqlc.narg(progress_json)
WHERE id=sqlc.arg(id) AND lease_generation=sqlc.arg(generation) AND state='running'
  AND lease_until>sqlc.arg(now) AND type IN ('complete','ingest');

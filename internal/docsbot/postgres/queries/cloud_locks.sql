-- name: TryCloudLock :one
select pg_try_advisory_lock(@lock_key::bigint)::boolean;

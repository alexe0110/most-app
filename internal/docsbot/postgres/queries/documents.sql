-- name: InsertDocument :one
-- A received file starts as pending with no category; the category and 'saved'
-- status are set once the user picks one (SaveDocumentCategory). A file the user
-- already has inserts nothing and returns no row, so a parallel send of the same
-- file is not an error.
insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, file_size, mime_type, media_group_id, page_count, image_width, image_height)
values (@user_id, @status, @kind, @category, @title, @tg_file_id, @tg_file_unique_id, @file_size, @mime_type, @media_group_id, nullif(@page_count::integer, 0), nullif(@image_width::integer, 0), nullif(@image_height::integer, 0))
on conflict (user_id, tg_file_unique_id) do nothing
returning *;

-- name: TakenAutoTitles :many
-- Which of the candidate automatic titles the user's saved documents in the
-- category already use: one lookup bounded by the candidate list. SaveChosen
-- runs it under the owner lock, so a parallel save cannot take the same title.
select distinct title
from documents
where user_id = @user_id
  and category = @category
  and status = 'saved'
  and title = any(@candidates::text[]);

-- name: GetDocumentByUniqueID :one
select *
from documents
where user_id = @user_id
  and tg_file_unique_id = @tg_file_unique_id;

-- name: GetDocumentByID :one
select *
from documents
where id = @id
  and user_id = @user_id;

-- name: SaveDocumentCategory :one
-- Only a pending document is saved: of two concurrent taps exactly one gets the
-- row. The returned title is the latest committed one, and the row stays locked
-- until the caller commits, so a title set meanwhile (album numbering, a rename)
-- is seen and cannot change before an automatic title is decided.
update documents
set category   = @category,
    status     = 'saved',
    updated_at = now()
where id = @id
  and user_id = @user_id
  and status = 'pending'
returning title;

-- name: UpdateDocumentBackupStatus :exec
-- A terminal upload is never reset by a delayed job.
update documents
set backup_status = @backup_status,
    backup_reason = null,
    updated_at    = now()
where id = @id
  and user_id = @user_id
  and coalesce(backup_reason, '') not in ('manual', 'independent', 'uncertain')
  and backup_status in ('none', 'pending', 'uploading', 'failed');

-- name: FailDocumentBackup :exec
-- A terminal upload is never failed by a delayed job.
update documents
set backup_status = 'failed',
    backup_reason = @backup_reason,
    updated_at    = now()
where id = @id
  and user_id = @user_id
  and coalesce(backup_reason, '') not in ('manual', 'independent', 'uncertain')
  and backup_status in ('none', 'pending', 'uploading', 'failed');

-- name: MarkDocumentUploading :execrows
-- Only an upload that is still queued or recovering can own this operation.
update documents
set backup_status = 'uploading',
    backup_reason = null
where id = @id
  and user_id = @user_id
  and coalesce(backup_reason, '') not in ('manual', 'independent', 'uncertain')
  and backup_status = @from_status
  and backup_status in ('none', 'pending', 'uploading', 'failed')
  and status = 'saved';

-- name: ReserveIndependentUpload :execrows
-- A crash at any point after this commits must leave an ambiguous attempt.
update documents
set backup_status = 'failed',
    backup_reason = 'manual',
    remote_id = @locator::text,
    backup_provider = 'yandex',
    backup_account = @account::text,
    updated_at = now()
where id = @id
  and user_id = @user_id
  and status = 'saved'
  and meta_version = @version::integer
  and backup_status in ('none', 'pending', 'uploading', 'failed')
  and coalesce(backup_reason, '') not in ('manual', 'independent', 'uncertain')
  and remote_id is null;

-- name: FinishIndependentUpload :execrows
-- Only this attempt's definite outcome may remove its reservation.
update documents
set backup_reason = @reason::text,
    remote_id = case when @reason::text = 'quota' then null else remote_id end,
    backup_provider = case when @reason::text = 'quota' then null else backup_provider end,
    backup_account = case when @reason::text = 'quota' then null else backup_account end,
    page_count = case when meta_version = @version::integer then coalesce(nullif(@pages::integer, 0), page_count) else page_count end,
    updated_at = now()
where id = @id
  and user_id = @user_id
  and backup_status = 'failed'
  and backup_reason = 'manual'
  and backup_provider = 'yandex'
  and remote_id = @locator::text;

-- name: ReleaseIndependentUpload :execrows
-- Nothing was stored at the reserved path: the upload is queued as before the
-- reservation. Only this attempt's reservation is dropped, as above.
update documents
set backup_status = 'pending',
    backup_reason = null,
    remote_id = null,
    backup_provider = null,
    backup_account = null
where id = @id
  and user_id = @user_id
  and backup_status = 'failed'
  and backup_reason = 'manual'
  and backup_provider = 'yandex'
  and remote_id = @locator::text;

-- name: ClaimFailedForRetry :execrows
-- Atomically takes a failed upload for retry; 0 rows means it is not failed
-- (already retried, in flight, done) or not the user's.
-- One of unknown outcome is taken only while @cloud, the user's active cloud, is
-- Google Drive (Document.UploadRetryable) and goes back to uploading: a file may
-- be there. Its updated_at keeps an early retry from sending another file before
-- docsbot.UploadSettleTime (the interval here) is over, and a late one from
-- looking stuck to the sweeper.
-- A backed-up document whose Drive file is gone (sync_status missing) is claimed
-- too: it is uploaded afresh, so the stale file id is dropped. The upload takes
-- the current Telegram file, so there is no pending content change any more.
-- backup_provider and backup_account go with remote_id: the fresh upload may go
-- to another cloud or account.
update documents
set backup_status   = case when backup_reason = 'uncertain' then 'uploading' else 'pending' end,
    backup_reason   = null,
    sync_status     = 'ok',
    sync_reason     = null,
    remote_id       = case when backup_status = 'backed_up' then null else remote_id end,
    backup_provider = case when backup_status = 'backed_up' then null else backup_provider end,
    backup_account  = case when backup_status = 'backed_up' then null else backup_account end,
    content_dirty   = false,
    updated_at      = case when backup_reason = 'uncertain' then greatest(updated_at, now() - interval '2 minutes') else now() end
where id = @id
  and documents.user_id = @user_id::uuid
  and (backup_status = 'failed' or (backup_status = 'backed_up' and sync_status = 'missing'))
  and coalesce(backup_reason, '') not in ('manual', 'independent')
  and (coalesce(backup_reason, '') <> 'uncertain' or @cloud::text = 'google');

-- name: UpdateDocumentTitle :one
-- Renames and, in the same statement, decides whether the remote file must
-- follow: a document backed up to @cloud (the user's active cloud, '' for none),
-- held by @account or an unknown one ('' unknown), with a live file goes to
-- sync_status pending; queued reports that. A file in another cloud or account
-- stays as it is, and so does one whose last change is unconfirmed, unless the
-- change may be repeated (Document.PlaceRepeatable). The caller enqueues the
-- sync job in the same transaction.
update documents
set title        = @title,
    meta_version = meta_version + 1,
    sync_status  = case when backup_provider = @cloud::text and backup_status = 'backed_up' and sync_status <> 'missing' and (coalesce(sync_reason, '') <> 'uncertain' or (backup_provider = 'google' and not content_dirty))
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))) then 'pending' else sync_status end,
    sync_reason  = case when backup_provider = @cloud::text and backup_status = 'backed_up' and sync_status <> 'missing' and (coalesce(sync_reason, '') <> 'uncertain' or (backup_provider = 'google' and not content_dirty))
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))) then case when sync_reason = 'in_flight' then sync_reason else null end else sync_reason end,
    updated_at   = now()
where id = @id
  and user_id = @user_id
returning coalesce(backup_provider = @cloud::text and backup_status = 'backed_up' and sync_status = 'pending'
    and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))), false)::boolean as queued;

-- name: UpdateDocumentCategory :one
-- Same as UpdateDocumentTitle, for the category.
update documents
set category     = @category,
    meta_version = meta_version + 1,
    sync_status  = case when backup_provider = @cloud::text and backup_status = 'backed_up' and sync_status <> 'missing' and (coalesce(sync_reason, '') <> 'uncertain' or (backup_provider = 'google' and not content_dirty))
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))) then 'pending' else sync_status end,
    sync_reason  = case when backup_provider = @cloud::text and backup_status = 'backed_up' and sync_status <> 'missing' and (coalesce(sync_reason, '') <> 'uncertain' or (backup_provider = 'google' and not content_dirty))
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))) then case when sync_reason = 'in_flight' then sync_reason else null end else sync_reason end,
    updated_at   = now()
where id = @id
  and user_id = @user_id
returning coalesce(backup_provider = @cloud::text and backup_status = 'backed_up' and sync_status = 'pending'
    and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))), false)::boolean as queued;

-- name: DeleteDocumentReturning :one
-- Deletes and reports what the cloud copy was, where and whose, decided under
-- the row lock.
delete
from documents
where id = @id
  and user_id = @user_id
returning backup_status, sync_status, sync_reason, remote_id, backup_provider, backup_account, backup_reason;

-- name: CountSavedDocuments :one
select count(*)
from documents
where user_id = @user_id
  and status = 'saved';

-- name: DocumentCategoryCounts :many
select category, count(*) as n
from documents
where user_id = @user_id
  and status = 'saved'
group by category
order by category;

-- name: ListDocumentsByCategory :many
select *
from documents
where user_id = @user_id
  and (category = @category or (@category = 'other' and category <> all(@known::text[])))
  and status = 'saved'
order by created_at desc
limit @lim offset @off;

-- name: SearchDocuments :many
-- One search for the chat and inline mode; docsbot.SearchQuery is the rule.
-- Titles and @query are compared folded, as docsbot.FoldSearch does: composed,
-- lower-cased, «ё» as «е». "offset 0" keeps the planner from repeating that for
-- every comparison. @cats are the categories whose label matches the query
-- (docsbot.categoriesMatching); with 'other' among them a slug outside @known
-- (retired, shown as «Другое») matches too, as in ListDocumentsByCategory.
-- 0.3 is docsbot.FuzzyThreshold, 0.32 is docsbot.FuzzyWordThreshold.
-- Rank: 0 exact title, 1 title prefix, 2 title substring, 3 category, 4 fuzzy only.
select d.*
from documents d
cross join lateral (
    select translate(lower(normalize(d.title, nfc)), 'ё', 'е') as title,
           translate(lower(normalize(@query::text, nfc)), 'ё', 'е') as query
    offset 0
) f
where d.user_id = @user_id
  and d.status = 'saved'
  and (
      strpos(f.title, f.query) > 0
      or d.category = any(@cats::text[])
      or ('other' = any(@cats::text[]) and d.category <> all(@known::text[]))
      or (@fuzzy::boolean and similarity(f.title, f.query) > 0.3)
      or (@fuzzy_word::boolean and strict_word_similarity(f.query, f.title) > 0.32)
  )
order by case
             when f.title = f.query then 0
             when starts_with(f.title, f.query) then 1
             when strpos(f.title, f.query) > 0 then 2
             when d.category = any(@cats::text[])
                  or ('other' = any(@cats::text[]) and d.category <> all(@known::text[])) then 3
             else 4
             end,
         case when @fuzzy::boolean then similarity(f.title, f.query) else 0 end desc,
         d.created_at desc,
         d.id desc
limit @lim offset @off;

-- name: RecentSavedDocuments :many
select *
from documents
where user_id = @user_id
  and status = 'saved'
order by created_at desc, id desc
limit @lim;

-- name: MarkDocumentBackedUpSync :one
-- Marks the document backed up and, in the same statement, queues a sync when the
-- title or category changed since the upload started (meta_version differs).
-- The document must still be uploading under the owning session.
-- The copy's account is the connection's at @generation, null when unknown.
-- generation returns the connection's current one, read in the same snapshot:
-- the caller rolls back when it moved on, as the account then may be another's.
update documents
set backup_status   = 'backed_up',
    backup_reason   = null,
    remote_id       = @remote_id,
    backup_provider = @backup_provider,
    backup_account  = (select i.account_key
                       from integrations i
                       where i.user_id = @user_id
                         and i.bot = 'docs'
                         and i.provider = @backup_provider
                         and i.generation = @generation::bigint),
    sync_status     = case when meta_version <> @start_version or @needs_placement::boolean then 'pending' else sync_status end,
    sync_reason     = case when meta_version <> @start_version or @needs_placement::boolean then null else sync_reason end,
    page_count      = coalesce(sqlc.narg(page_count)::integer, page_count),
    updated_at      = now()
where documents.id = @id
  and documents.user_id = @user_id
  and backup_status = @expected_status
returning meta_version,
    coalesce((select i.generation
              from integrations i
              where i.user_id = @user_id
                and i.bot = 'docs'
                and i.provider = @backup_provider), 0)::bigint as generation;

-- name: ReplaceDocumentContent :one
-- Swaps the file of a document (id, title, category stay). A document backed up
-- to @cloud (the user's active cloud, '' for none), held by @account or an
-- unknown one ('' unknown), is marked content_dirty and sync-pending for its
-- remote copy; queued reports that. Otherwise only the row changes. 0 rows: the
-- document is gone, uploading, or already has a sync in flight or a missing file.
update documents
set kind              = @kind,
    tg_file_id        = @tg_file_id,
    tg_file_unique_id = @tg_file_unique_id,
    file_size         = @file_size,
    mime_type         = @mime_type,
    page_count        = nullif(@page_count::integer, 0),
    image_width       = nullif(@image_width::integer, 0),
    image_height      = nullif(@image_height::integer, 0),
    meta_version      = meta_version + 1,
    content_dirty     = coalesce(backup_provider = @cloud::text and backup_status = 'backed_up'
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))), false),
    sync_status       = case when backup_provider = @cloud::text and backup_status = 'backed_up'
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))) then 'pending' else sync_status end,
    sync_reason       = case when backup_provider = @cloud::text and backup_status = 'backed_up'
        and (backup_account = nullif(@account::text, '') or (@cloud::text = 'google' and (backup_account is null or @account::text = ''))) then null else sync_reason end,
    updated_at        = now()
where id = @id
  and user_id = @user_id
  and backup_status not in ('pending', 'uploading')
  and sync_status not in ('pending', 'missing')
  and coalesce(sync_reason, '') <> 'uncertain'
returning content_dirty as queued;

-- name: ClaimSyncFailed :execrows
-- Atomically takes a failed sync for retry; 0 rows means it is not failed or
-- must not be repeated. Document.SyncRetryable is the same rule.
update documents
set sync_status = 'pending',
    sync_reason = null,
    updated_at  = now()
where id = @id
  and user_id = @user_id
  and backup_status = 'backed_up'
  and sync_status = 'failed'
  and (coalesce(sync_reason, '') not in ('manual', 'uncertain', 'in_flight')
    or (sync_reason = 'uncertain' and backup_provider = 'google' and not content_dirty));

-- name: TransitionSyncStatus :execrows
-- Conditional: a concurrent edit that queued a sync (pending), a re-upload that
-- gave the row another Drive file, or a new consent to the copy's cloud since
-- the check started (@generation) is never overwritten. A cloud without an
-- integration row is at generation 0, as GetCloudBinding reads it. It leaves updated_at alone (that clock belongs to uploads and
-- the sweeper).
update documents
set sync_status = @to_status,
    sync_reason = sqlc.narg(reason)
where documents.id = @id
  and documents.user_id = @user_id
  and documents.sync_status = @from_status
  and sync_reason is not distinct from sqlc.narg(from_reason)::text
  and documents.backup_status = 'backed_up'
  and documents.remote_id = @remote_id
  and documents.meta_version = @meta_version
  and (@to_status::text <> 'ok' or not documents.content_dirty)
  and coalesce((select i.generation
                from integrations i
                where i.user_id = @user_id
                  and i.bot = 'docs'
                  and i.provider = documents.backup_provider), 0) = @generation::bigint;

-- name: BindDocumentAccount :execrows
-- Records the account that holds an unverified copy, found by its owner. Only the
-- same copy, still unverified, while the connection to its cloud is at
-- @generation: a lookup made under an older consent binds nothing.
update documents
set backup_account = @account::text
where documents.id = @id
  and documents.user_id = @user_id
  and documents.remote_id = @remote_id
  and documents.backup_provider = @backup_provider
  and documents.backup_account is null
  and coalesce((select i.generation
                from integrations i
                where i.user_id = @user_id
                  and i.bot = 'docs'
                  and i.provider = @backup_provider), 0) = @generation::bigint;

-- name: ClaimTransferableDocuments :many
-- Atomically takes every saved document not yet on Drive (none, failed) for
-- upload; a concurrent caller gets no rows for the same documents. A failed one
-- is taken as ClaimFailedForRetry does.
update documents
set backup_status = case when backup_reason = 'uncertain' then 'uploading' else 'pending' end,
    backup_reason = null,
    updated_at    = case when backup_reason = 'uncertain' then greatest(updated_at, now() - interval '2 minutes') else now() end
where documents.user_id = @user_id::uuid
  and status = 'saved'
  and backup_status in ('none', 'failed')
  and coalesce(backup_reason, '') not in ('manual', 'independent')
  and (coalesce(backup_reason, '') <> 'uncertain' or @cloud::text = 'google')
returning id, created_at;

-- name: DocumentBackupStatusCounts :many
-- backup_account ('' unverified) counts only with a remote copy (remote_id,
-- which comes with backup_provider): an old binary may leave it behind without one.
select backup_status,
       coalesce(backup_reason, '')::text as backup_reason,
       backup_provider,
       coalesce(case when remote_id is not null then backup_account end, '')::text as backup_account,
       sync_status,
       coalesce(sync_reason, '')::text                                              as sync_reason,
       count(*)                                                                     as n
from documents
where user_id = @user_id
  and status = 'saved'
group by 1, 2, 3, 4, 5, 6;

-- name: ClaimFailedDocuments :many
-- Atomically takes every failed upload of the user for retry, as
-- ClaimFailedForRetry does.
update documents
set backup_status = case when backup_reason = 'uncertain' then 'uploading' else 'pending' end,
    backup_reason = null,
    updated_at    = case when backup_reason = 'uncertain' then greatest(updated_at, now() - interval '2 minutes') else now() end
where documents.user_id = @user_id::uuid
  and status = 'saved'
  and backup_status = 'failed'
  and coalesce(backup_reason, '') not in ('manual', 'independent')
  and (coalesce(backup_reason, '') <> 'uncertain' or @cloud::text = 'google')
returning id, created_at;

-- name: ListSavedDocumentsForExport :many
-- One page of the export: the user's saved documents after the keyset cursor
-- (created_at, id), oldest first; a null cursor starts from the beginning.
select *
from documents
where user_id = @user_id
  and status = 'saved'
  and (sqlc.narg(after_id)::uuid is null
    or (created_at, id) > (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid))
order by created_at, id
limit @lim;

-- name: CountSavedDocumentsForExport :one
-- How many of the user's saved documents follow the keyset cursor (created_at, id).
select count(*)
from documents
where user_id = @user_id
  and status = 'saved'
  and (sqlc.narg(after_id)::uuid is null
    or (created_at, id) > (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid));

-- name: ListCopiesToCheck :many
-- One page of the explicit copy check: the user's saved documents with a copy
-- recorded in the provider, not known to be in another account than @account
-- ('' unknown matches every copy), after the keyset cursor (created_at, id),
-- oldest first; a null cursor starts from the beginning. A separate copy on
-- Yandex Disk (backup_reason independent) is never checked, so it is not listed.
select *
from documents
where user_id = @user_id
  and status = 'saved'
  and backup_status = 'backed_up'
  and remote_id is not null
  and backup_provider = @provider
  and (coalesce(backup_account, '') = '' or @account::text = '' or backup_account = @account::text)
  and (sqlc.narg(after_id)::uuid is null
    or (created_at, id) > (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid))
order by created_at, id
limit @lim;

-- name: CountCopiesToCheck :one
-- The documents ListCopiesToCheck goes through: all of them, and those after
-- the keyset cursor (created_at, id).
select count(*) as total,
       count(*) filter (where sqlc.narg(after_id)::uuid is null
           or (created_at, id) > (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid)) as after
from documents
where user_id = @user_id
  and status = 'saved'
  and backup_status = 'backed_up'
  and remote_id is not null
  and backup_provider = @provider
  and (coalesce(backup_account, '') = '' or @account::text = '' or backup_account = @account::text);

-- name: DeleteUserDocuments :exec
delete
from documents
where user_id = @user_id;

-- name: ResetPendingUploads :exec
update documents
set backup_status = case when backup_status = 'uploading' then 'failed' else 'none' end,
    backup_reason = case when backup_status = 'uploading' and @provider::text = 'yandex' then 'manual' when backup_status = 'uploading' then 'uncertain' else null end,
    updated_at    = now()
where user_id = @user_id
  and status = 'saved'
  and backup_status in ('pending', 'uploading');

-- name: StuckUploads :many
-- Uploads pending since before @older_than, for users whose chosen cloud has an
-- active integration.
select d.id, d.user_id, d.updated_at, i.provider, i.generation, i.account_key
from documents d
         join docs_settings s on s.user_id = d.user_id
         join integrations i
              on i.user_id = d.user_id
                  and i.bot = 'docs'
                  and i.provider = s.storage_provider
                  and i.status = 'active'
where d.status = 'saved'
  and d.backup_status in ('pending', 'uploading')
  and d.updated_at < @older_than
order by d.updated_at
limit @lim;

-- name: StuckSyncs :many
-- Backed-up documents whose sync has been pending since before @older_than, for
-- users whose chosen cloud has an active integration.
select d.id, d.user_id, d.updated_at, i.provider, i.generation, i.account_key
from documents d
         join docs_settings s on s.user_id = d.user_id
         join integrations i
              on i.user_id = d.user_id
                  and i.bot = 'docs'
                  and i.provider = s.storage_provider
                  and i.status = 'active'
where d.status = 'saved'
  and d.backup_status = 'backed_up'
  and d.sync_status = 'pending'
  and d.updated_at < @older_than
order by d.updated_at
limit @lim;

-- name: ListPendingByMediaGroup :many
-- The user's still-pending documents of one album, in arrival order.
select *
from documents
where user_id = @user_id
  and media_group_id = @media_group_id
  and status = 'pending'
order by created_at, id;

-- name: DeletePendingAlbumDocuments :execrows
-- Recheck pending under the row lock to preserve originals already categorized.
delete
from documents
where user_id = @user_id
  and media_group_id = @media_group_id
  and media_group_id <> ''
  and status = 'pending'
  and id = any(@document_ids::uuid[]);

-- name: NumberPendingAlbum :exec
-- Titles the listed documents of one album that are still pending "base (1)",
-- "base (2)", ... in the order of the list, each with its element of @extensions.
update documents d
set title = @base::text || ' (' || n.num || ')' || n.ext
from (select a.id, row_number() over (order by o.ord) as num, (@extensions::text[])[o.ord] as ext
      from unnest(@document_ids::uuid[]) with ordinality as o (id, ord)
               join documents a on a.id = o.id
      where a.user_id = @user_id
        and a.media_group_id = @media_group_id
        and a.status = 'pending') n
where d.id = n.id
  and d.user_id = @user_id
  and d.status = 'pending';

-- name: MovePendingAlbum :exec
-- The still-pending documents of one album join another, and their wait for a
-- category starts over. created_at is their order, and now() is one value for the
-- whole transaction: the microseconds keep them apart.
update documents d
set media_group_id = @to_group,
    created_at     = now() + n.num * interval '1 microsecond',
    updated_at     = now()
from (select a.id, row_number() over (order by a.created_at, a.id) as num
      from documents a
      where a.user_id = @user_id
        and a.media_group_id = @from_group
        and a.status = 'pending') n
where d.id = n.id
  and d.user_id = @user_id
  and d.status = 'pending';

-- name: RenewPending :one
-- Restarts the wait of a pending document that was sent again; without a new album
-- it stays in its own. MovePendingAlbum may have given it a later place already.
update documents
set media_group_id = coalesce(sqlc.narg(media_group_id), media_group_id),
    created_at     = greatest(created_at, now()),
    updated_at     = now()
where id = @id
  and user_id = @user_id
  and status = 'pending'
returning *;

-- name: UserIntakeStats :one
-- One round trip for the intake limits, run by Admit under the owner lock:
-- pending backlog, documents created after @since (flood window) and the total.
select count(*) filter (where status = 'pending')::bigint as pending,
       count(*) filter (where created_at > @since)::bigint as recent,
       count(*)::bigint                                    as total
from documents
where user_id = @user_id;

-- name: DeleteStalePending :execrows
-- Global TTL purge: pending documents nobody categorized, by age only.
delete
from documents
where status = 'pending'
  and created_at < @older_than;

-- name: ClaimRemoteSync :execrows
-- A change already in flight belongs to a worker that is gone, since the caller
-- holds the document's lock. It is taken over only where repeating it is safe
-- (Document.PlaceRepeatable).
update documents
set sync_status = 'pending', sync_reason = 'in_flight'
where id = @id and user_id = @user_id
  and backup_status = 'backed_up'
  and remote_id = @old_remote_id
  and backup_provider = @provider
  and backup_account is not distinct from sqlc.narg(account)::text
  and meta_version = @version
  and sync_status = @from_status
  and sync_status = 'pending'
  and sync_reason is not distinct from sqlc.narg(from_reason)::text
  and (coalesce(sync_reason, '') not in ('in_flight', 'uncertain')
    or (sync_reason = 'in_flight' and backup_provider = 'google' and not content_dirty));

-- name: CompleteRemoteSync :one
-- The owning session is also the session of this transaction. New metadata
-- may arrive during the remote call. Only the same copy may adopt its locator.
update documents
set remote_id = @new_remote_id,
    sync_status = case when meta_version <> @version and coalesce(sqlc.narg(reason)::text, '') <> 'uncertain' then 'pending' else @to_status::text end,
    sync_reason = case when meta_version <> @version and coalesce(sqlc.narg(reason)::text, '') <> 'uncertain' then null else sqlc.narg(reason)::text end,
    content_dirty = case when @to_status::text = 'ok' and meta_version = @version then false else content_dirty end
where id = @id and user_id = @user_id
  and backup_status = 'backed_up' and sync_status = 'pending' and sync_reason = 'in_flight'
  and remote_id = @old_remote_id
  and backup_provider = @provider
  and backup_account is not distinct from sqlc.narg(account)::text
returning *;

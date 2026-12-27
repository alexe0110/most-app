-- Продуктовые и операционные метрики Most Files. Определения, события,
-- недоступные метрики и еженедельный разбор — docs/metrics.md. Запросы только
-- читают, без параметров, время считается от now() по UTC, неделя начинается в
-- понедельник. Весь файл или один блок `-- name:` запускается в сессии только на
-- чтение — команды в docs/metrics.md, раздел «Запуск».
--
-- Откуда данные: таблица events (docs/model.md) и users.source; текущее
-- состояние — documents, integrations, feedback_messages и river_job. «Новый
-- пользователь» — это start с props.new = true (первый /start, отмечен в
-- users.first_start_at; кто был в базе до появления событий, новым не считается);
-- источник — проверенный payload этого /start (https://t.me/<бот>?start=<источник>,
-- docs/metrics.md, «Атрибуция»), без него источник пуст и показывается как (none).
-- Доля считается только по тем, чьё окно уже закрылось; пока таких нет, она пустая
-- (null), а не 0. Пользователь, удаливший данные, из метрик исчезает: его события
-- и источник удалены. Окна ниже не длиннее срока хранения событий (docs/model.md,
-- «Хранение и очистка»).

-- name: sources_daily
-- Что показывает: сколько новых пользователей пришло за последние 30 дней по
-- дням и источникам.
with first_start as (
    select user_id, min(created_at) as at
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
    group by user_id
)
select (f.at at time zone 'UTC')::date as day,
       coalesce(u.source, '(none)')    as source,
       count(*)                        as new_users
from first_start f
         join users u on u.id = f.user_id
where f.at >= now() - interval '30 days'
group by 1, 2
order by 1 desc, 3 desc, 2;

-- name: sources_weekly
-- Что показывает: сколько новых пользователей пришло за последние 12 недель по
-- неделям и источникам (какой канал растёт).
with first_start as (
    select user_id, min(created_at) as at
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
    group by user_id
)
select date_trunc('week', f.at at time zone 'UTC')::date as week,
       coalesce(u.source, '(none)')                      as source,
       count(*)                                          as new_users
from first_start f
         join users u on u.id = f.user_id
where f.at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 3 desc, 2;

-- name: activation
-- Что показывает: какая доля новых пользователей сохранила хотя бы один документ
-- в первые 7 дней после первого /start, по неделям первого /start. В знаменателе
-- (eligible_users) только те, чьё 7-дневное окно уже закрылось.
with first_start as (
    select user_id, min(created_at) as at
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
    group by user_id
),
     cohort as (
         select f.user_id,
                date_trunc('week', f.at at time zone 'UTC')::date as week,
                f.at <= now() - interval '7 days'                  as eligible,
                exists (select 1
                        from events d
                        where d.user_id = f.user_id
                          and d.name = 'doc_saved'
                          and d.bot = 'docs'
                          and d.created_at >= f.at
                          and d.created_at < f.at + interval '7 days') as activated
         from first_start f
         where f.at >= now() - interval '12 weeks'
     )
select week                                           as cohort_week,
       count(*)                                       as new_users,
       count(*) filter (where eligible)               as eligible_users,
       count(*) filter (where eligible and activated) as activated_users,
       round(100.0 * count(*) filter (where eligible and activated)
                 / nullif(count(*) filter (where eligible), 0), 1) as activated_pct
from cohort
group by week
order by week desc;

-- name: first_retrieval
-- Что показывает: какая доля новых пользователей, сохранивших документ, за 7 дней
-- после первого сохранения достала документ: открыла карточку (doc_opened) или
-- отправила документ в другой чат (inline_sent). По неделям первого сохранения;
-- в знаменателе только те, чьё 7-дневное окно уже закрылось.
with first_start as (
    select distinct user_id
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
),
     first_saved as (
         select d.user_id, min(d.created_at) as at
         from events d
                  join first_start f on f.user_id = d.user_id
         where d.name = 'doc_saved'
           and d.bot = 'docs'
         group by d.user_id
     ),
     cohort as (
         select s.user_id,
                date_trunc('week', s.at at time zone 'UTC')::date as week,
                s.at <= now() - interval '7 days'                  as eligible,
                exists (select 1
                        from events r
                        where r.user_id = s.user_id
                          and r.name in ('doc_opened', 'inline_sent')
                          and r.bot = 'docs'
                          and r.created_at >= s.at
                          and r.created_at < s.at + interval '7 days') as retrieved
         from first_saved s
         where s.at >= now() - interval '12 weeks'
     )
select week                                           as cohort_week,
       count(*)                                       as savers,
       count(*) filter (where eligible)               as eligible_users,
       count(*) filter (where eligible and retrieved) as retrieved_users,
       round(100.0 * count(*) filter (where eligible and retrieved)
                 / nullif(count(*) filter (where eligible), 0), 1) as retrieved_pct
from cohort
group by week
order by week desc;

-- name: repeat_use
-- Что показывает: какая доля новых пользователей, сохранивших документ, вернулась
-- к документам на 2–4-й неделе после первого сохранения (с 7-го по 27-й день):
-- сохранила, открыла, отправила, искала, преобразовала, посмотрела или очистила
-- файл, выгрузила документы. По неделям первого сохранения; в знаменателе только
-- те, у кого с первого сохранения прошло 28 дней.
with first_start as (
    select distinct user_id
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
),
     first_saved as (
         select d.user_id, min(d.created_at) as at
         from events d
                  join first_start f on f.user_id = d.user_id
         where d.name = 'doc_saved'
           and d.bot = 'docs'
         group by d.user_id
     ),
     cohort as (
         select s.user_id,
                date_trunc('week', s.at at time zone 'UTC')::date as week,
                s.at <= now() - interval '28 days'                 as eligible,
                exists (select 1
                        from events r
                        where r.user_id = s.user_id
                          and r.name in ('doc_saved', 'doc_opened', 'inline_sent', 'search', 'convert_done',
                                         'file_info', 'file_cleaned', 'export')
                          and r.bot = 'docs'
                          and r.created_at >= s.at + interval '7 days'
                          and r.created_at < s.at + interval '28 days') as returned
         from first_saved s
         where s.at >= now() - interval '12 weeks'
     )
select week                                          as cohort_week,
       count(*)                                      as savers,
       count(*) filter (where eligible)              as eligible_users,
       count(*) filter (where eligible and returned) as repeat_users,
       round(100.0 * count(*) filter (where eligible and returned)
                 / nullif(count(*) filter (where eligible), 0), 1) as repeat_pct
from cohort
group by week
order by week desc;

-- name: retention
-- Что показывает: доля пользователей недельной когорты первого /start, у которых
-- есть любое событие ровно на 1-й, 7-й и 30-й день после дня первого /start.
-- В долю (и в числитель, и в знаменатель) входят только те, у кого этот день по
-- UTC уже закончился: незаконченный день занизил бы долю, а вернувшиеся сегодня
-- без знаменателя подняли бы её выше 100 %. Пока таких нет, значение пустое.
with first_start as (
    select user_id, min(created_at) as at
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
    group by user_id
),
     activity as (
         select distinct user_id, (created_at at time zone 'UTC')::date as day
         from events
         where user_id is not null
           and bot = 'docs'
     ),
     cohort as (
         select f.user_id,
                (f.at at time zone 'UTC')::date                   as day0,
                date_trunc('week', f.at at time zone 'UTC')::date as week
         from first_start f
         where f.at >= now() - interval '12 weeks'
     ),
     returns as (
         select c.week,
                coalesce(bool_or(a.day = c.day0 + 1), false)  as d1,
                coalesce(bool_or(a.day = c.day0 + 7), false)  as d7,
                coalesce(bool_or(a.day = c.day0 + 30), false) as d30,
                c.day0 < (now() at time zone 'UTC')::date - 1  as d1_over,
                c.day0 < (now() at time zone 'UTC')::date - 7  as d7_over,
                c.day0 < (now() at time zone 'UTC')::date - 30 as d30_over
         from cohort c
                  left join activity a on a.user_id = c.user_id and a.day > c.day0
         group by c.user_id, c.week, c.day0
     )
select week     as cohort_week,
       count(*) as new_users,
       round(100.0 * count(*) filter (where d1 and d1_over)
                 / nullif(count(*) filter (where d1_over), 0), 1) as d1_pct,
       round(100.0 * count(*) filter (where d7 and d7_over)
                 / nullif(count(*) filter (where d7_over), 0), 1) as d7_pct,
       round(100.0 * count(*) filter (where d30 and d30_over)
                 / nullif(count(*) filter (where d30_over), 0), 1) as d30_pct
from returns
group by week
order by week desc;

-- name: feature_usage
-- Что показывает: по неделям — сколько пользователей активны (любое событие) и
-- сколько из них пользовались отправкой из любого чата (inline_sent), PDF из
-- альбома (convert_done; у старых событий там и другие операции с файлами),
-- поиском (search) и экспортом (export), плюс сколько раз в среднем на
-- активного пользователя.
with weekly as (
    select date_trunc('week', created_at at time zone 'UTC')::date as week, user_id, name
    from events
    where user_id is not null
      and bot = 'docs'
      and created_at >= now() - interval '12 weeks'
)
select week,
       count(distinct user_id)                                                    as active_users,
       count(distinct user_id) filter (where name = 'inline_sent')               as inline_sent_users,
       round(count(*) filter (where name = 'inline_sent')::numeric / count(distinct user_id), 2)  as inline_sent_per_active,
       count(distinct user_id) filter (where name = 'convert_done')              as convert_done_users,
       round(count(*) filter (where name = 'convert_done')::numeric / count(distinct user_id), 2) as convert_done_per_active,
       count(distinct user_id) filter (where name = 'search')                    as search_users,
       round(count(*) filter (where name = 'search')::numeric / count(distinct user_id), 2)       as search_per_active,
       count(distinct user_id) filter (where name = 'export')                    as export_users,
       round(count(*) filter (where name = 'export')::numeric / count(distinct user_id), 2)       as export_per_active
from weekly
group by week
order by week desc;

-- name: search_results
-- Что показывает: по неделям — сколько раз искали и сколько поисков ничего не
-- нашли. Доля пустых считается только по поискам с записанным исходом
-- (props.empty); более старые поиски без него — в unrecorded_searches, в долю не
-- входят.
select date_trunc('week', created_at at time zone 'UTC')::date           as week,
       count(*)                                                          as searches,
       count(distinct user_id)                                           as search_users,
       count(*) filter (where props->>'empty' is not null)               as recorded_searches,
       count(*) filter (where (props->>'empty')::boolean)                as empty_searches,
       count(distinct user_id) filter (where (props->>'empty')::boolean) as empty_search_users,
       count(*) filter (where props->>'empty' is null)                   as unrecorded_searches,
       round(100.0 * count(*) filter (where (props->>'empty')::boolean)
                 / nullif(count(*) filter (where props->>'empty' is not null), 0), 1) as empty_pct
from events
where name = 'search'
  and bot = 'docs'
  and user_id is not null
  and created_at >= now() - interval '12 weeks'
group by 1
order by 1 desc;

-- name: conversions
-- Что показывает: по неделям — сколько результатов обработки дошло до
-- пользователей и у скольких, по точке входа: document — PDF из альбома, а у
-- старых событий и другие действия с документом, standalone — диалог /convert,
-- которого больше нет. (unrecorded) — ещё более старые события без props.entry.
select date_trunc('week', created_at at time zone 'UTC')::date as week,
       coalesce(props->>'entry', '(unrecorded)')               as entry,
       count(*)                                                as conversions,
       count(distinct user_id)                                 as users
from events
where name = 'convert_done'
  and bot = 'docs'
  and user_id is not null
  and created_at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 2;

-- name: tools_offers
-- Что показывает: по неделям — сколько раз и скольким пользователям показали
-- ссылки на Most Tools: convert — в ответ на /convert и старые кнопки конвертера,
-- help — в справке о PDF. Это намерение: открыл ли человек другой бот и отправил ли туда файл, отсюда не видно.
select date_trunc('week', created_at at time zone 'UTC')::date as week,
       props->>'entry'                                         as entry,
       count(*)                                                as opened,
       count(distinct user_id)                                 as users
from events
where name = 'tools_offer'
  and bot = 'docs'
  and user_id is not null
  and created_at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 2;

-- name: cloud_funnel
-- Что показывает: какая доля новых пользователей, сохранивших документ, подключила
-- облако не позже 7 дней после первого сохранения (можно и раньше него), по
-- неделям первого сохранения и по облакам. Подключившие оба облака входят в
-- строку каждого; в знаменателе только те, чьё 7-дневное окно уже закрылось.
-- drive_connected без props.provider — Google Диск: пока свойства provider не
-- было, бот умел подключать только Google Диск.
with first_start as (
    select distinct user_id
    from events
    where name = 'start'
      and bot = 'docs'
      and user_id is not null
      and (props->>'new')::boolean
),
     first_saved as (
         select d.user_id, min(d.created_at) as at
         from events d
                  join first_start f on f.user_id = d.user_id
         where d.name = 'doc_saved'
           and d.bot = 'docs'
         group by d.user_id
     ),
     cohort as (
         select s.user_id,
                s.at,
                date_trunc('week', s.at at time zone 'UTC')::date as week,
                s.at <= now() - interval '7 days'                  as eligible
         from first_saved s
         where s.at >= now() - interval '12 weeks'
     ),
     connected as (
         select distinct c.user_id,
                         coalesce(e.props->>'provider', 'google') as provider
         from cohort c
                  join events e on e.user_id = c.user_id
         where e.name = 'drive_connected'
           and e.bot = 'docs'
           and e.created_at < c.at + interval '7 days'
     ),
     providers as (
         select 'google' as provider
         union
         select 'yandex'
         union
         select provider
         from connected
     )
select c.week                                                        as cohort_week,
       p.provider,
       count(*)                                                      as savers,
       count(*) filter (where c.eligible)                            as eligible_users,
       count(*) filter (where c.eligible and k.user_id is not null) as connected_users,
       round(100.0 * count(*) filter (where c.eligible and k.user_id is not null)
                 / nullif(count(*) filter (where c.eligible), 0), 1) as connected_pct
from cohort c
         cross join providers p
         left join connected k on k.user_id = c.user_id and k.provider = p.provider
group by c.week, p.provider
order by c.week desc, p.provider;

-- name: cloud_connections
-- Что показывает: сколько пользователей сейчас в каждом состоянии подключения,
-- по облакам: active — работает, revoked — доступ отозван у провайдера (нужно
-- подключить заново), disconnected — отключил сам. Текущее состояние, без истории.
select i.provider,
       i.status,
       count(*) as users
from integrations i
         join users u on u.id = i.user_id and u.deleted_at is null
where i.bot = 'docs'
group by 1, 2
order by 1, 2;

-- name: backup_outcomes
-- Что показывает: что сейчас с копиями сохранённых документов, по облакам.
-- provider — облако копии (documents.backup_provider); у документа без копии —
-- облако, выбранное пользователем сейчас (docs_settings.storage_provider), куда
-- идёт или шла загрузка; (none) — облако не выбрано. backup_reason есть только у
-- failed, sync_status показан только у backed_up (missing — файла в облаке нет).
select coalesce(d.backup_provider, s.storage_provider, '(none)')       as provider,
       d.backup_status,
       d.backup_reason,
       case when d.backup_status = 'backed_up' then d.sync_status end as sync_status,
       count(*)                                                        as documents,
       count(distinct d.user_id)                                       as users
from documents d
         join users u on u.id = d.user_id and u.deleted_at is null
         left join docs_settings s on s.user_id = d.user_id
where d.status = 'saved'
group by 1, 2, 3, 4
order by 1, 2, 3, 4;

-- name: jobs_ready
-- Что показывает: сколько задач River готовы к выполнению и сколько секунд ждёт
-- самая старая из них, по очередям. Готова — available, scheduled или retryable с
-- наступившим scheduled_at; задачи на будущее не в счёт. Нет строк — нет готовых
-- задач.
select queue,
       count(*)                                                     as ready_jobs,
       floor(extract(epoch from now() - min(scheduled_at)))::bigint as oldest_ready_seconds
from river_job
where state in ('available', 'scheduled', 'retryable')
  and scheduled_at <= now()
group by queue
order by queue;

-- name: jobs_recent
-- Что показывает: по очередям и видам задач — сколько задач выполняется сейчас и
-- сколько секунд идёт самая долгая, сколько завершилось за 24 ч и сколько длилась
-- успешная попытка (медиана и 95-й перцентиль, секунды), сколько брошено
-- (discarded) за 7 дней. Окна равны срокам, которые River по умолчанию хранит
-- завершённые и брошенные задачи.
select queue,
       kind,
       count(*) filter (where state = 'running') as running_jobs,
       floor(extract(epoch from now() - min(attempted_at) filter (where state = 'running')))::bigint
                                                 as oldest_running_seconds,
       count(*) filter (where state = 'completed'
                          and finalized_at >= now() - interval '24 hours') as completed_24h,
       round((percentile_cont(0.5) within group (order by extract(epoch from finalized_at - attempted_at)::float8)
              filter (where state = 'completed'
                        and finalized_at >= now() - interval '24 hours'))::numeric, 1) as p50_seconds,
       round((percentile_cont(0.95) within group (order by extract(epoch from finalized_at - attempted_at)::float8)
              filter (where state = 'completed'
                        and finalized_at >= now() - interval '24 hours'))::numeric, 1) as p95_seconds,
       count(*) filter (where state = 'discarded'
                          and finalized_at >= now() - interval '7 days') as discarded_7d
from river_job
where state in ('running', 'completed', 'discarded')
group by queue, kind
order by queue, kind;

-- name: support_weekly
-- Что показывает: нагрузка на поддержку по неделям — сколько обращений дошло до
-- чата обратной связи и от скольких пользователей. Обращение — один feedback_id
-- (шапка и копии сообщений), неделя — по его первому сообщению. Только счётчики:
-- текст не хранится.
with requests as (
    select feedback_id, user_id, min(created_at) as at
    from feedback_messages
    group by feedback_id, user_id
)
select date_trunc('week', r.at at time zone 'UTC')::date as week,
       count(*)                                          as requests,
       count(distinct r.user_id)                         as users
from requests r
where r.at >= now() - interval '12 weeks'
group by 1
order by 1 desc;

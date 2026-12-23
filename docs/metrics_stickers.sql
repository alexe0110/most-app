-- Метрики Most Stickers по его собственным таблицам (схема stickers). Определения,
-- недоступные метрики и еженедельный разбор — docs/metrics.md. Запросы только
-- читают, без параметров, время считается от now() по UTC, неделя начинается в
-- понедельник. Весь файл или один блок `-- name:` запускается в сессии только на
-- чтение — команды в docs/metrics.md, раздел «Запуск».
--
-- Деньги — только из stickers.payments, в звёздах (XTR) как списал Telegram; это
-- единственный источник выручки, без прогнозов и без стоимости вычислений. charge
-- id, payload и Telegram id в результат не выводятся. Без схемы stickers (бот не
-- выкатывался в эту базу) запросы падают с ошибкой: данных нет, это не ноль.
-- «Удалить мои данные» стирает пользователя с его паками, попытками мозаик и
-- событиями, поэтому их прошлые недели могут уменьшиться; платежи остаются без
-- пользователя.

-- name: packs_weekly
-- Что показывает: сколько паков стикеров и мозаик создано по неделям и сколько
-- пользователей их создали. Удалённые паки считаются: создание уже было.
select date_trunc('week', created_at at time zone 'UTC')::date as week,
       count(*) filter (where kind = 'stickers')               as sticker_packs,
       count(*) filter (where kind = 'mosaic')                 as mosaics,
       count(distinct user_id)                                 as creators
from stickers.packs
where created_at >= now() - interval '12 weeks'
group by 1
order by 1 desc;

-- name: pack_users
-- Что показывает: сколько пользователей бота сейчас и у скольких из них есть хотя
-- бы один пак: любой, пак стикеров, мозаика (удалённые паки тоже в счёт).
with per_user as (
    select u.id,
           bool_or(p.kind = 'stickers') as has_stickers,
           bool_or(p.kind = 'mosaic')   as has_mosaic
    from stickers.users u
             left join stickers.packs p on p.user_id = u.id
    group by u.id
)
select count(*)                                           as users,
       count(*) filter (where has_stickers or has_mosaic) as users_with_pack,
       count(*) filter (where has_stickers)               as users_with_sticker_pack,
       count(*) filter (where has_mosaic)                 as users_with_mosaic
from per_user;

-- name: mosaics_weekly
-- Что показывает: чем закончились попытки сделать мозаику, по неделям и по тому,
-- чем за них платили: pro, free, paid — купленная. made — пак сохранён (удалённый
-- потом тоже), not_made — мозаики нет и ничего не потрачено, unsettled — исход
-- ещё проверяется. Мозаики, сделанные до учёта попыток, видны только в packs_weekly.
select date_trunc('week', created_at at time zone 'UTC')::date as week,
       source,
       count(*)                                                as attempts,
       count(*) filter (where status = 'committed')            as made,
       count(*) filter (where status = 'released')             as not_made,
       count(*) filter (where status = 'reserved')             as unsettled,
       count(distinct user_id)                                 as users
from stickers.mosaic_uses
where created_at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 2;

-- name: mosaic_purchases
-- Что показывает: что стало с купленными мозаиками, за всё время, по продуктам.
-- units = used_units (сделаны или ещё проверяются) + unused_units (можно
-- потратить) + revoked_units (сняты возвратом) + unlinked_units (покупатель удалил
-- данные: сколько из них он потратил, уже неизвестно).
with purchase as (
    select p.product, p.units, p.user_id, p.refunded_at,
           (select count(*) from stickers.mosaic_uses m
            where m.payment_id = p.id and m.status <> 'released') as used
    from stickers.payments p
    where p.units is not null
)
select product,
       count(*)                                                                                       as purchases,
       sum(units)                                                                                     as units,
       coalesce(sum(used) filter (where user_id is not null), 0)                                      as used_units,
       coalesce(sum(units - used) filter (where user_id is not null and refunded_at is null), 0)      as unused_units,
       coalesce(sum(units - used) filter (where user_id is not null and refunded_at is not null), 0)  as revoked_units,
       coalesce(sum(units) filter (where user_id is null), 0)                                         as unlinked_units
from purchase
group by product
order by product;

-- name: purchase_funnel
-- Что показывает: путь от мозаики до оплаты по неделям, в разных пользователях:
-- offered — видели превью мозаики, made — сделали хотя бы одну, limit_hit — видели,
-- что мозаики закончились, invoiced — получили счёт, payers — с них списаны звёзды.
-- Шаги независимы: счёт можно открыть и из /pro, без превью. Событий до начала их
-- записи нет: в те недели offered, limit_hit и invoiced пусты не потому, что никто
-- не дошёл.
with step as (
    select created_at, user_id, name
    from stickers.events
    union all
    select created_at, user_id, 'made'
    from stickers.mosaic_uses
    where status = 'committed'
    union all
    select created_at, user_id, 'paid'
    from stickers.payments
    where amount > 0
)
select date_trunc('week', created_at at time zone 'UTC')::date           as week,
       count(distinct user_id) filter (where name = 'mosaic_offered')    as offered,
       count(distinct user_id) filter (where name = 'made')              as made,
       count(distinct user_id) filter (where name = 'free_limit_hit')    as limit_hit,
       count(distinct user_id) filter (where name = 'invoice_sent')      as invoiced,
       count(distinct user_id) filter (where name = 'paid')              as payers
from step
where created_at >= now() - interval '12 weeks'
  and user_id is not null
group by 1
order by 1 desc;

-- name: invoices_weekly
-- Что показывает: сколько счетов отправлено, на что и с какого экрана: command —
-- /pro, limit — превью, на которое не осталось мозаик, start — ссылка на /pro,
-- (none) — кнопка из старых сообщений.
select date_trunc('week', created_at at time zone 'UTC')::date as week,
       props ->> 'product'                                     as product,
       coalesce(props ->> 'entry', '(none)')                   as entry,
       count(*)                                                as invoices,
       count(distinct user_id)                                 as users
from stickers.events
where name = 'invoice_sent'
  and created_at >= now() - interval '12 weeks'
group by 1, 2, 3
order by 1 desc, 2, 3;

-- name: checkout_rejections
-- Что показывает: сколько оплат бот отклонил до списания звёзд и почему:
-- stale_offer — счёт устарел или этого больше не продаём, unresolved — прошлая
-- оплата плательщика ещё не разобрана, unavailable — бот не мог
-- записать оплату. Кто платил, не записывается. unavailable — нижняя граница:
-- событие пишется в ту же базу, которая только что не ответила; сбои видны в
-- логе, строка pre-checkout storage not ready (Warn).
select date_trunc('week', created_at at time zone 'UTC')::date as week,
       props ->> 'reason'                                      as reason,
       count(*)                                                as rejections
from stickers.events
where name = 'checkout_rejected'
  and created_at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 2;

-- name: payments_weekly
-- Что показывает: деньги по неделям платежа и продуктам. gross_xtr — все
-- списания, refunded_xtr — те из них, что уже возвращены (на момент запроса),
-- net_xtr = gross_xtr − refunded_xtr. settled_payments — платежи без возврата;
-- charge id в таблице уникален, так что каждый платёж учтён один раз. (none) —
-- платёж без продукта: записан до появления продуктов или не совпал ни с одним
-- предложением. Отметки о возврате без записанной оплаты (amount = 0) сюда не
-- входят: их сумма неизвестна, они видны в payment_outcomes.
select date_trunc('week', created_at at time zone 'UTC')::date               as week,
       coalesce(product, '(none)')                                           as product,
       count(*)                                                              as payments,
       count(*) filter (where refunded_at is null)                           as settled_payments,
       count(distinct tg_user_id)                                            as payers,
       sum(amount)                                                           as gross_xtr,
       coalesce(sum(amount) filter (where refunded_at is not null), 0)       as refunded_xtr,
       sum(amount) - coalesce(sum(amount) filter (where refunded_at is not null), 0) as net_xtr
from stickers.payments
where amount > 0
  and created_at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 2;

-- name: payment_outcomes
-- Что показывает: чем закончились записанные платежи, по неделям записи.
-- granted — выдал период Pro или мозаики; unknown_offer, payer_mismatch,
-- no_profile — звёзды списаны, а покупка не выдана (ждёт поддержки); legacy — записан до
-- того, как стали храниться предложение и период, исход неизвестен;
-- refund_marker — Telegram подтвердил возврат раньше, чем бот записал оплату,
-- сумма неизвестна. refunded — сколько из них возвращено, open_cases — сбои
-- выдачи без возврата.
select date_trunc('week', created_at at time zone 'UTC')::date               as week,
       case
           when amount = 0 then 'refund_marker'
           when issue is not null then issue
           when period_start is not null or units is not null then 'granted'
           else 'legacy'
           end                                                               as outcome,
       count(*)                                                              as payments,
       count(*) filter (where refunded_at is not null)                       as refunded,
       count(*) filter (where issue is not null and refunded_at is null)     as open_cases
from stickers.payments
where created_at >= now() - interval '12 weeks'
group by 1, 2
order by 1 desc, 2;

-- name: repeat_purchasers
-- Что показывает: сколько плательщиков платили хотя бы раз и сколько — два раза и
-- больше, за всё время; отдельно — без учёта возвращённых платежей. Плательщик —
-- Telegram id из платежа: он остаётся и после удаления данных, а с другими ботами
-- не сопоставляется.
with per_payer as (
    select tg_user_id,
           count(*)                                    as payments,
           count(*) filter (where refunded_at is null) as settled
    from stickers.payments
    where amount > 0
    group by tg_user_id
)
select count(*)                                             as payers,
       count(*) filter (where payments >= 2)                as repeat_payers,
       round(100.0 * count(*) filter (where payments >= 2) / nullif(count(*), 0), 1) as repeat_pct,
       count(*) filter (where settled >= 1)                 as settled_payers,
       count(*) filter (where settled >= 2)                 as repeat_settled_payers,
       round(100.0 * count(*) filter (where settled >= 2)
                 / nullif(count(*) filter (where settled >= 1), 0), 1) as repeat_settled_pct
from per_payer;

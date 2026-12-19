-- Метрики Most Stickers по его собственным таблицам (схема stickers). Определения,
-- недоступные метрики и еженедельный разбор — docs/metrics.md. Запросы только
-- читают, без параметров, время считается от now() по UTC, неделя начинается в
-- понедельник. Каждый блок `-- name:` можно запускать отдельно:
--   psql "$DATABASE_URL" -f docs/metrics_stickers.sql   (выполнит все подряд)
--
-- Деньги — только из stickers.payments, в звёздах (XTR) как списал Telegram; это
-- единственный источник выручки, без прогнозов и без стоимости вычислений. charge
-- id, payload и Telegram id в результат не выводятся. Без схемы stickers (бот не
-- выкатывался в эту базу) запросы падают с ошибкой: данных нет, это не ноль.
-- «Удалить мои данные» стирает пользователя с его паками, поэтому прошлые недели
-- паков могут уменьшиться; платежи остаются без пользователя.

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
-- granted — выдал период Pro; unknown_offer, payer_mismatch, no_profile — звёзды
-- списаны, а Pro не выдан (сбой выдачи, ждёт поддержки); legacy — записан до
-- того, как стали храниться предложение и период, исход неизвестен;
-- refund_marker — Telegram подтвердил возврат раньше, чем бот записал оплату,
-- сумма неизвестна. refunded — сколько из них возвращено, open_cases — сбои
-- выдачи без возврата.
select date_trunc('week', created_at at time zone 'UTC')::date               as week,
       case
           when amount = 0 then 'refund_marker'
           when issue is not null then issue
           when period_start is not null then 'granted'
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

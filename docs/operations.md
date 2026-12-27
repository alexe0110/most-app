# Эксплуатация

Деплой, миграции, диагностика, откат, ручные настройки. Переменные — [generated/env.md](generated/env.md), поведение кода при сбоях — [flows/README.md](flows/README.md).

| Ситуация | Раздел |
|---|---|
| Выкатить бота, завести сервис, не идёт деплой | [CI и деплой](#ci-и-деплой) |
| Процесс не стартует, упала миграция | [Процесс не стартует](#процесс-не-стартует) |
| `/readyz` 503, деплой ждёт готовности | [Проверки готовности](#проверки-готовности-railway) |
| Вернуть старую версию | [Откат](#откат) |
| Перейти с webhook на polling | [Старт](#старт-и-миграции) |
| Бот жив, но молчит, в логе `standing by` | [Приём апдейтов](#единственный-приём-апдейтов-intake_guard) |
| Растёт очередь, копии не доходят до облака | [Роли процессов](#роли-процессов-и-ёмкость-облачной-очереди), [`jobs_ready`](metrics.md#метрики-most-files) |
| Память у предела, «Сейчас много файлов в обработке» | [Проверка в dev и откат](#проверка-в-dev-и-откат) |
| Папка на Google Диске, Яндекс Диск | [Google](#корневая-папка-на-google-диске), [Яндекс](#яндекс-диск) |
| Смена `TOKEN_ENC_KEY`, возврат новой версии после старой | [Аккаунты облаков](#аккаунты-облаков) |
| Most Stickers упал, нет базы или Telegram | [Сбои](#сбои-most-stickers) |
| Звёзды списаны, покупки нет; возврат | [Обращения](#платежи-most-stickers-обращения) |
| Включить или выключить продажу мозаик | [Продажа мозаик](#продажа-мозаик-most-stickers) |
| `sticker set left without a pack`, мозаика зависла | [Наборы без пака](#наборы-most-stickers-без-пака) |
| Завести и выкатить Most Tools | [Запуск Most Tools](#запуск-most-tools) |

## Как работает

### CI и деплой

```mermaid
flowchart TD
    PR["Pull request"] --> CI["Tests и Linters"]
    CI --> M["Merge в main"]
    M --> TS["Tests: core"]
    M --> TD["Tests: docsbot"]
    M --> TT["Tests: stickerbot"]
    M --> TL["Tests: toolsbot"]
    TS --> RD["railway up docsbot в dev"]
    TD --> RD
    TS --> RS["railway up stickerbot в dev"]
    TT --> RS
    TS --> RT["railway up toolsbot в dev"]
    TL --> RT
    W["Ручной запуск Deploy prod: ref и бот"] --> RV["resolve: ref → один SHA"]
    RV --> DP["Tests: core и бота на этом SHA"]
    DP --> AP["Подтверждение в environment"]
    AP --> RP["railway up бота в prod с того же SHA"]
```

Деплоит только GitHub Actions (`railway up --ci`), автодеплой Railway не используется.

| Workflow | Когда | Что делает |
|---|---|---|
| Tests (`tests.yml`) | pull request и деплой | Части `core`, `docsbot`, `stickerbot`, `toolsbot` (`SCOPE_*` в `makefile`): `unit_tests` (сборка, `make test`, у ботов Docker-образ) и `integration_tests`. На pull request — все, в деплое — нужные |
| Linters (`linters.yml`) | pull request, push в `main` | `golangci-lint`. Деплой его не ждёт |
| Deploy dev (`deploy-dev.yml`) | push в `main` | Бот выкатывается после `core` и своих тестов. Новый запуск отменяет предыдущий |
| Deploy prod (`deploy-prod.yml`) | вручную | Тестирует и выкатывает один SHA. Идущий запуск не отменяется; из ожидающих остаётся последний |
| _Reusable / Railway deploy (`railway.yml`) | из двух предыдущих | Общий шаг деплоя одного бота |

**Что держит деплой.** Тесты бота держат только его деплой. `core` не компилирует код ботов ([границы](architecture.md#слои-и-пакеты)), но держит деплой всех ботов, если в одном из них:

- сломана миграция: тестовая БД (`platform/db/dbtest`) применяет миграции Most Files и Most Stickers;
- не обновлён `make sqlc` или `make docs`, ошибка в SQL, синтаксис в пакете `telegram`, меню команд не литералом;
- сломаны импорты: нет зависимости в `go.mod` или пакета (`go mod tidy`), цикл или разные имена пакета в папке (`make test-scopes`).

**Выкатить в prod:**

1. Actions → Deploy prod → Run workflow: `ref` (ветка, тег, SHA; по умолчанию `main`), `bot` (`docsbot`, `stickerbot`, `toolsbot`, `all`).
2. `resolve` пишет SHA в summary. `ref` не найден или есть и тег, и ветка с этим именем — передай SHA.
3. После тестов подтверди деплой в environment `Most / production`.
4. Успех: `starting` с `revision` = SHA, `/readyz` 200. `revision` = `unknown` — образ без файла `REVISION`.

Шаг деплоя падает до выката, если: не задана переменная сервиса этого бота, у любых двух ботов один сервис, SHA неполный, дерево не совпадает с SHA. Пустая переменная другого бота не мешает: он просто ещё не заведён. `REVISION` не добавляй в `.gitignore`, `.railwayignore`, `.dockerignore`.

**Настройки GitHub** (Settings → Environments, отдельно `Most / dev` и `Most / production`):

| Тип | Имя | Что это |
|---|---|---|
| secret | `RAILWAY_TOKEN` | токен Railway окружения |
| variable | `RAILWAY_SERVICE` | сервис Most Files |
| variable | `RAILWAY_STICKER_SERVICE` | сервис Most Stickers |
| variable | `RAILWAY_TOOLS_SERVICE` | сервис Most Tools |

**Сервис Railway** — свой на каждого бота, `Dockerfile` общий.

| Что | Значение |
|---|---|
| `BOT` | `docsbot`, `stickerbot` или `toolsbot`. Пусто — падает сборка; не совпала с бинарём — процесс не стартует |
| Переменные бота | [generated/env.md](generated/env.md) |
| `TELEGRAM_BOT_USERNAME` | задавай явно, иначе чужой токен не заметить. Most Tools без неё не стартует |
| Healthcheck Path | `/readyz` ([проверки](#проверки-готовности-railway)) |
| `RAILWAY_DEPLOYMENT_DRAINING_SECONDS` | `15`: бот [дорабатывает апдейты](architecture.md#система) до 10 с, Railway по умолчанию шлёт SIGKILL [сразу](https://docs.railway.com/deployments/reference) |
| Pre-Deploy Command, `MIGRATE_ON_START` | [переход на Pre-Deploy](#переход-на-pre-deploy-в-railway). Most Tools они не нужны |

Процесс работает не от root (uid 65532). Базовые образы закреплены по digest, обновляет Dependabot.

### Старт и миграции

Порядок старта, ошибка любого шага завершает процесс:

1. Переменные, лог `starting` с `revision`.
2. Postgres (до 10 с), миграции или проверка схемы.
3. `getMe`: имя токена сверяется с `TELEGRAM_BOT_USERNAME` (без регистра и `@`; пусто — берётся из ответа).
4. Most Stickers: [сверка платежей](flows/stars.md#сверка-с-историей-stars).
5. Webhook (`TELEGRAM_MODE=webhook`), очередь River (Most Files), HTTP.

У Most Tools базы нет, поэтому шагов 2 и 4 нет: переменные → `getMe` → webhook и HTTP.

**С webhook на polling.** Бот webhook не снимает, а с ним [`getUpdates` не работает](https://core.telegram.org/bots/api#getupdates) (`get telegram updates rejected`).

1. Поставь `TELEGRAM_MODE=polling`, дождись `bot started` с `mode=polling` и остановки старой реплики. Раньше webhook не снимай: при неудачном выкате старая реплика останется без апдейтов при `/readyz` 200.
2. `curl -s "https://api.telegram.org/bot$TELEGRAM_TOKEN/deleteWebhook"` без `drop_pending_updates`: среди ждущих апдейтов могут быть оплаты.
3. Успех: ошибок `rejected` нет, бот отвечает. Перезапуск не нужен.

**Миграции** (Most Files и Most Stickers):

| Способ | Что происходит |
|---|---|
| `/app migrate` в образе; локально `make migrate` или `go run ./cmd/<бот> migrate` | Только переменные БД. goose (и River у Most Files), проверка схемы |
| `MIGRATE_ON_START=true` (по умолчанию) | То же, затем запуск |
| `MIGRATE_ON_START=false` | Только чтение версий. Нет нужной — не стартует. Версии новее кода допустимы |

- У каждого из двух ботов свой набор и таблица: `goose_db_version`, `goose_db_version_stickerbot`. Порядок выката ботов не важен.
- Один advisory lock на базу: ожидание до 5 минут, всего 10. Повтор безопасен.
- Версии фиксируются по одной: после ошибки применённые остаются.
- Только вперёд, предыдущий бинарник продолжает работать. [Откат](#откат) кода не отменяет DDL.

#### Процесс не стартует

Причина — последняя строка stderr (текст, не JSON).

| Сообщение | Что делать |
|---|---|
| `missing migration <таблица> version <N>; run migrate`, `read migration history …`, `river schema check: …` | `/app migrate`, затем запуск |
| `goose up: migration version <N>: …` | Упала миграция N. Причина по SQLSTATE, исправь и повтори |
| `migration lock: …` | Миграции держит другой запуск: дождись или останови |
| `BOT does not match … binary` | `BOT` сменили без пересборки |
| `usage: toolsbot (no arguments)` | У Most Tools нет команд, `migrate` тоже: убери Pre-Deploy Command |
| `TELEGRAM_BOT_USERNAME is …, but the token belongs to …` | Токен или имя от другого бота |
| `TOOLS_BOT_USERNAME: …`, `FILES_BOT_USERNAME: …` | Имя [другого бота](#ссылки-между-most-files-и-most-tools) с ошибкой или это имя самого бота |
| `ping Postgres: …` | База недоступна или отказала (SQLSTATE). Проверь её и `DATABASE_URL` |
| `get me: …` | Причину покажет `curl -s "https://api.telegram.org/bot$TELEGRAM_TOKEN/getMe"`: 401/404 — исправь `TELEGRAM_TOKEN`, иначе жди Telegram |
| `set webhook: …` | Проверь `PUBLIC_URL` (публичный HTTPS) и [символы](https://core.telegram.org/bots/api#setwebhook) в `TELEGRAM_WEBHOOK_SECRET` |
| `reconcile stars: …` | `getStarTransactions` — жди Telegram; иначе проверь базу и `restore stars …` в логе. До сверки апдейты не принимаются |
| `<ПЕРЕМЕННАЯ>: …` | Ошибка в переменной, [правила](generated/env.md) |

### Переход на Pre-Deploy в Railway

Для каждого сервиса с базой и окружения, сначала dev.

1. Выкати ревизию с командой `migrate` при `MIGRATE_ON_START=true`. Дождись остановки старого экземпляра.
2. Settings → Deploy: Pre-Deploy Command `/app migrate`, timeout 600 с. Ненулевой код [останавливает деплой](https://docs.railway.com/deployments/pre-deploy-command).
3. Выкати ту же ревизию. В логе pre-deploy: `migration starting` с SHA, `goose schema ready` (и `river schema ready`), новых версий нет. Проверь SHA и `/readyz`.
4. `MIGRATE_ON_START=false`, выкати снова. Успех: процесс пишет только `… schema ready`, `/readyz` 200.
5. На временной dev-БД проверь отказ (например, нет прав на миграцию): новый контейнер не стартует, старый работает.

В логи не выводи DSN, токены и данные. Откат — [ниже](#откат).

### Проверки готовности Railway

| Маршрут | 200 | 503 |
|---|---|---|
| `/healthz` | HTTP отвечает, и во время остановки | — |
| `/readyz` | приём идёт, ping БД за 1 с, у Most Files работает River; у Most Tools — только приём | остановка, ошибка БД, River остановлен |

- Работают в webhook и polling. У [worker](#роли-процессов-и-ёмкость-облачной-очереди) — только БД и River. [Замок приёма](#единственный-приём-апдейтов-intake_guard) не влияет.
- Healthcheck Path `/readyz`: сначала dev. Перед сменой убедись, что выкаченная версия отвечает 200.
- Нет 200 за healthcheck timeout (300 с) — деплой [failed](https://docs.railway.com/deployments/healthchecks).
- После выката Railway [продолжает опрос](https://docs.railway.com/deployments/healthchecks#continuous-healthchecks) (кроме Serverless) и перезапускает Unresponsive по [restart policy](https://docs.railway.com/deployments/restart-policy): по умолчанию On Failure, до 10 раз. Что дальше, не описано: после долгого сбоя проверь, что сервис запущен.
- `/readyz` не показывает, обрабатываются ли апдейты и задачи и доступны ли внешние API: смотри [метрики](metrics.md#метрики-most-files) и логи.

### Откат

Deploy prod со старым `ref`. Схема остаётся новой; несовместимый DDL требует отдельного восстановления БД.

1. Проверь, чего нет в старом коммите (нет в выводе — нет в версии):

   ```bash
   git ls-tree -r --name-only <ref> -- migrations internal/platform/config internal/platform/stars internal/docsbot/jobs cmd/toolsbot
   git grep -hoE '^test-scopes|INTAKE_GUARD|PROCESS_ROLE|/readyz' <ref> -- makefile internal/platform/config internal/platform/tg | sort -u
   ```

2. Выполни все подходящие строки таблицы. Если команда `migrate` в старой версии есть, Pre-Deploy и `MIGRATE_ON_START` не меняй.
3. [Deploy prod](#ci-и-деплой) с этим `ref`.
4. Проверь `revision` и готовность.

| Нет в старом коммите | Что сделать и чем грозит |
|---|---|
| `test-scopes` в `makefile` (до Most Stickers) | Текущий workflow упадёт. Поставь тег на коммит и запусти Deploy prod из него («Use workflow from» и `ref` — тег): выкатится только Most Files, без `resolve` и `REVISION`. Проверяй по коммиту запуска |
| `cmd/toolsbot` | Most Tools на такой коммит не откатить: тесты и сборка упадут, останется прежняя версия. Мешает — [останови сервис](#запуск-most-tools). Остальных ботов выкатывай по одному или через `all`: их деплой это не держит |
| `internal/platform/config/migration.go` | Убери Pre-Deploy Command: версия мигрирует при старте |
| `/readyz` | Верни Healthcheck Path `/healthz` |
| `INTAKE_GUARD` | Сначала останови все реплики ([почему](#единственный-приём-апдейтов-intake_guard)) |
| `PROCESS_ROLE` | Most Files. Останови worker-сервис и не выкатывай на него: версия запустится полным процессом |
| `migrations/docsbot/0019_cloud_accounts.sql` или `internal/docsbot/jobs/ownership.go` | Только по [аккаунтам облаков](#аккаунты-облаков) |
| `migrations/docsbot/0020_…` | Inline включается у профилей без строки `docs_settings` (без `/start` или созданных между миграцией и стартом). Новая версия выключит |
| `migrations/docsbot/0021_…` | Напоминания не приходят, задачи ждут в `river_job`. Новая версия дошлёт, кроме просроченных по дню |
| `migrations/stickerbot/0002_…` | Ссылку `m1:…` не читает: неоплаченный счёт отклонит, списанный не запишет (`record payment`). Выдаст новая версия, звёзды не возвращай. Оплаты Pro пишет без периода: возврат в новой версии Pro не снимет. `/refund` — только в новой: эта снимает 30 дней Pro за любой платёж |
| `internal/platform/stars` (0002 есть) | Most Stickers. Списанный незаписанный платёж станет `unknown_offer` и не выдастся. Сначала дождись `stars reconciled` от прохода после последней `record payment`, останови процесс, потом выкатывай. Следи за `open_cases`, [возвращай](#платежи-most-stickers-обращения) |
| `migrations/stickerbot/0003_…` | Нет `/feedback`, ответы команды не доходят, `/paysupport` показывает `STICKER_SUPPORT`. Бот выйдет из группы поддержки: после возврата добавь снова |
| `migrations/stickerbot/0004_…` | Сначала [выключи продажу мозаик](#продажа-мозаик-most-stickers) |

Записанные покупки Pro действуют и в старых версиях.

Down-миграции не нужны и опасны: 0019 откажет при привязках; 0021 удалит напоминания и задачи; у Most Stickers 0002 удалит товар, период Pro и причину обращения у платежей, 0003 — связи обращений с пользователями, 0004 — попытки мозаик, события и число купленных мозаик.

### Единственный приём апдейтов (`INTAKE_GUARD`)

Most Files и Most Stickers: у Most Tools [замка нет](architecture.md#кто-владеет-приёмом-апдейтов). `advisory` — апдейты принимает один процесс, `off` (по умолчанию) — каждый. [Устройство](architecture.md#кто-владеет-приёмом-апдейтов). Нужны прямое соединение с PostgreSQL (не pgbouncer transaction) и свободное соединение в пуле. Без БД апдейты не принимаются.

- **Включить** (сначала dev, будет пауза): останови все реплики → `INTAKE_GUARD=advisory` → запусти. Успех: `intake lock acquired`, `/readyz` 200.
- **Выкат с замком** можно с перекрытием: новая пишет `standing by`, после остановки старой — `intake lock acquired`. Апдейты не теряются.
- **Выключить** или откатить на версию без замка: останови все, запусти одну.
- **Передать приём:** останови старую (SIGTERM), дождись `intake lock released`.

**Замок завис** после обрыва сети — Postgres снимет сам. Ускорить:

```sql
SELECT l.pid, a.backend_start, a.client_addr
FROM pg_locks l JOIN pg_stat_activity a USING (pid)
WHERE l.locktype = 'advisory' AND l.granted AND l.objsubid = 1
  AND ((l.classid::bigint << 32) | l.objid::bigint) = <ключ>;
```

| | dev | prod |
|---|---|---|
| Most Files | `2248654059296804039` | `-4019553978998793123` |
| Most Stickers | `-3070964856116035484` | `6905109962217388892` |

1. Есть реплика с `intake lock acquired` без `lost`/`released` после — это живой владелец, не трогай.
2. Иначе сверь сессию с остановленной репликой: `backend_start` между её `starting` и `intake lock acquired`, `client_addr` — её адрес.
3. `SELECT pg_terminate_backend(<pid>)`. Успех: ждущая пишет `intake lock acquired`.

Без ключа сессию не выбирай: advisory-замки держат и миграции, и облачные операции. Ключ — FNV-1a 64 (знаковый) от `intake:docs:<APP_ENV>` или `intake:stickers:<APP_ENV>` (`intakeKey`).

### Роли процессов и ёмкость облачной очереди

Только Most Files. Prod: `PROCESS_ROLE=all`, `CLOUD_WORKERS=1`, `CLOUD_WORKERS_PER_OWNER=1`, без worker-сервиса. Менять только по замеру. [Порядок задач](flows/queue.md#очередь).

| Переменная | Смысл |
|---|---|
| `CLOUD_WORKERS`, 1–4 | Задач `drive_upload` сразу. Загрузок не больше `MEDIA_SLOTS`: без `MEDIA_SLOTS=2` лишние воркеры ускоряют только синхронизацию и корзину |
| `CLOUD_WORKERS_PER_OWNER`, ≤ `CLOUD_WORKERS` | Задач одного пользователя сразу во всех процессах (лимиты Google и Яндекса) |
| `PROCESS_ROLE=worker` | Очереди, уведомления, probe. Нет приёма, OAuth, страниц, DDL. С `MIGRATE_ON_START=true` не стартует |

- Максимум 4: каждая задача держит сессию Postgres вне пула, до 16 на процесс.
- Сессии БД на процесс: пул pgx (max из 4 и числа CPU), до 16 замков, слушатель River. Сумму сверяй с `max_connections`.
- Бэклог одного владельца при `CLOUD_WORKERS` > `PER_OWNER`: лишние воркеры откладывают задачи на 5–10 с без расхода попытки.
- Периодические задачи ставит только лидер River.
- Перерисовка из worker не снимает ожидание названия в процессе приёма: истекает за 5 мин.

**Worker на Railway:**

1. Сервис из того же образа и `ref`, переменные — копия сервиса приёма (включая `PUBLIC_URL`) плюс `PROCESS_ROLE=worker`, без `MIGRATE_ON_START=true`.
2. Healthcheck `/readyz`, draining 15. Домен и Pre-Deploy не нужны.
3. Выкатывай после сервиса приёма. Deploy prod его не знает.
4. Успех: `bot started` с `worker_only=true`, `/readyz` 200.

**Замер** (ещё не проводился). Dev, реплика 2 vCPU / 3 GB, `LOG_LEVEL=debug`: пользователь A переносит в облако 50 документов, через 30 с B отправляет один файл; по 3 прогона. Конфигурации: 1/1; 2/1 (с `MEDIA_SLOTS=2`); 2/1 с worker.

| Метрика | Где взять |
|---|---|
| p95 до первой задачи B | `queue_wait_ms` в `upload started`, `attempt=1` |
| Возраст очереди | `oldest_waiting_job_age_seconds` в `sweep uploads finished`, [`jobs_ready`](metrics.md#метрики-most-files) |
| Пропускная способность | `upload finished` в минуту |
| Память | метрики Railway |
| Сессии БД | `select count(*) from pg_stat_activity where datname = current_database()` |
| Троттлинг | `status 429` (и 403 у Google) в `upload/sync/trash retry` |
| Отложенные задачи | Debug `owner cloud slots busy`, `cloud operation busy` |

**Поднимать в prod**, если одновременно: p95 для B ниже на ≥ 50 %, пропускная способность не ниже, память ≤ 80 % лимита, сессии БД ≤ 80 % `max_connections`, нет троттлинга.

**Канарейка:** `CLOUD_WORKERS=2`, `PER_OWNER=1`, 24 ч, `LOG_LEVEL=debug`. Стоп: троттлинг выше базового, сессии ≥ 80 %, память > 80 %, возраст очереди растёт два прохода подряд, ошибки `take owner cloud slot`.

**Откат:** `CLOUD_WORKERS=1` и выкат или остановка worker. Задачи [не теряются](flows/queue.md#очередь).

### Логи

JSON в stdout, уровень `LOG_LEVEL`. [Что можно писать](security.md#логи).

### Метрики

[metrics.md](metrics.md).

### Кастомные эмодзи

Иконки Most Files в сообщениях и на кнопках и Most Tools в сообщениях — кастомные эмодзи; для них у владельца каждого бота должен быть Telegram Premium. Telegram их не принял — бот сразу повторяет вызов с обычными, пользователь видит экран.

- **Признак:** WARN `custom emoji refused, falling back to ordinary ones`. Пока отказы идут, каждый экран с иконкой стоит двух вызовов Bot API.
- **Что делать:** `CUSTOM_EMOJI=false` и перезапуск всех процессов бота — сразу обычные эмодзи. Причина устранена — вернуть `true` (по умолчанию).

### Ресурсы обработки файлов

| Нагрузка | Граница |
|---|---|
| Скачивание из Telegram | 20 МиБ и 30 с на файл; в пачке — остаток общей квоты |
| Фото → PDF, альбом | 20 фото, 20 МиБ суммарно, 80 с |
| PDF и склейка | 20 МиБ суммарно, 500 страниц, 80 с; частей — до 20 |
| Декодирование | 25 Мп, проверка до декодирования |
| Результат | 50 МиБ; очищенная копия 20 МиБ; цель сжатия ≤ 20 МиБ |
| Stickers | стикер 512 px, до 50 плиток по 100 px, PNG ≤ 512 КиБ, превью ≤ 2 МиБ, обложка — [лимит Telegram](products/most-stickers.md#ограничения-telegram-которые-определяют-продукт) |
| Время | 20 с операция, 2 мин обработчик апдейта |
| Параллельность | `MEDIA_SLOTS` 1–2 (по умолчанию 1), очередь до 4, ожидание до 3 с ([бюджет](architecture.md#обработка-файлов)) |

**Среда:** 4 сервиса (Files и Stickers, dev и prod) по 2 vCPU и 3 GB (Railway Hobby, 21.12.2026).

- Одна принимающая реплика на бота: бюджет локален для процесса.
- Старт: `MEDIA_SLOTS=1`, `GOMEMLIMIT=2GiB` ([мягкий предел](https://go.dev/doc/gc-guide#Memory_limit), RSS не ограничивает).
- Семафор и `GOMEMLIMIT` не изолируют парсеры и не защищают от DDoS.

**Память Stickers:** вход до 20 МиБ, кадр 25 Мп (100 МБ, 16-битный PNG — 200 МБ), копия при повороте JPEG, буферы, плитки.

- Catmull–Rom берёт 32 байта × ширина результата × высота исходника: при оценке > 128 МиБ (`maxKernelScratch`) Stickers берёт ApproxBiLinear, а «Сжать» в Tools уменьшает картинку полосами тем же ядром.
- Широкий 16-битный PNG (25 000 000×1) съедает около 600 МБ до масштабирования.

#### Синтетические измерения Stickers

21.12.2026, Linux amd64 в Docker (2 CPU, 3 ГБ), Go 1.27.3, картинки 25 Мп. Худший случай — широкий PNG:

| Слоты | Память Go | RSS | cgroup |
|---:|---:|---:|---:|
| 1 | 580 МиБ | 400 МиБ | 416 МиБ |
| 2 | 1154 МиБ | 783 МиБ | 799 МиБ |

- Два слота помещаются, но замер без сети и базовой нагрузки: 2 — только после проверки в dev.
- `GOMEMLIMIT` на пики не повлиял. p95 по единичным сериям не обещать.

Сравнить один и два слота (бенчмарки — `sticker_benchmark_test.go`):

```bash
GOMAXPROCS=2 GOMEMLIMIT=2GiB go test -run '^$' -bench '^BenchmarkMediaAdmission$' -benchmem -benchtime=2x ./internal/platform/convert
```

#### Проверка в dev и откат

1. `LOG_LEVEL=debug`: `media admitted/rejected/released` с `wait_ms`, `duration_ms`.
2. Долгая смешанная нагрузка: PDF, пачки фото, сжатие, стикеры, загрузки, несколько пользователей, отмена.
3. Собери RSS (пик, p95), память Go, p95 ожидания слота, отказы, возврат слота после отмены.
4. `MEDIA_SLOTS=2` годится, если пик с запасом влезает в лимит.

**Стоп:** RSS у предела, долгое удержание слота, больше отказов, растёт очередь River, медленнее обычные действия.

**Откат:** `MEDIA_SLOTS=1`, одна реплика, прежний `GOMEMLIMIT`, повторить замер.

## Ручные шаги

### Корневая папка на Google Диске

`DRIVE_ROOT_FOLDER` (по умолчанию «Most Docs»), в dev — другое имя. Смена:

1. Задай переменную, дождись остановки старого процесса.
2. Очисти кеш папок:

   ```sql
   DELETE FROM drive_folders WHERE provider = 'google';
   ```

### Яндекс Диск

Без `YANDEX_CLIENT_ID` и `YANDEX_CLIENT_SECRET` работает только Google; задан один — ошибка старта. Приложение в Яндекс OAuth:

- Redirect URI `<PUBLIC_URL>/oauth/yandex/callback`;
- доступ `cloud_api:disk.app_folder`;
- имя приложения = `yandexAppFolder` (`cmd/docsbot/clouds.go`) и текст `/privacy`.

**Копия с [неизвестным исходом](flows/files-sync.md#проверка-копии-на-яндекс-диске):** новые — в папке категории под названием документа, прежние — в «Копии Most» под ID. Может появиться позже ответа API. Не нашлась — сохранить из Telegram вручную.

### Аккаунты облаков

Most Files без [ключей аккаунтов](flows/files-cloud.md#аккаунт-облака) (миграция 0019) и [захвата операций](flows/files-cloud.md#владение-облачной-операцией) (`jobs/ownership.go`) портит данные новой. Рядом с новой не запускать, включая выкат с перекрытием и Deploy dev.

| Что делает старая версия | Результат |
|---|---|
| Callback меняет токен без ключа и поколения | другой аккаунт с прежним ключом |
| «Загрузить заново» стирает `remote_id`, но не `backup_account` | копия с чужой привязкой |
| Правка и повтор стирают `in_flight`, `uncertain` | запись повторяется |
| Корзина по пути без проверки ID | на Яндекс Диске удаляется чужой файл |

**Откат на такую версию:** на время её работы отключить выдачу согласий, облачные операции и `drive_upload`. Настройки для этого нет — нет способа, не откатывайся.

1. Останови все процессы Most Files, включая worker.
2. Чей исход потеряется:

   ```sql
   select backup_status, backup_reason, sync_status, sync_reason, count(*)
   from documents
   where backup_status = 'uploading' or backup_reason in ('uncertain', 'manual', 'independent')
      or sync_reason in ('in_flight', 'uncertain', 'manual')
   group by 1, 2, 3, 4;
   ```

   `independent` — обычный успех на Яндексе. Ноль строк не разрешает работу с облаком: запрос не видит корзину в `river_job` и новые согласия.
3. Выкати по [общим шагам](#откат), схему оставь: down 0019 откажет при привязках.

**Возврат на новую версию и смена `TOKEN_ENC_KEY`:**

1. Останови все процессы Most Files, включая worker. Задачи в River оставь.
2. Сбрось привязки:

   ```sql
   begin;
   update integrations set account_key = null, generation = generation + 1 where bot = 'docs';
   update integrations set refresh_token_enc = null where bot = 'docs' and status = 'disconnected';
   update documents set backup_status = 'none', backup_reason = null
   where status = 'saved' and remote_id is null and backup_status in ('pending', 'uploading');
   update documents set backup_account = null where backup_account is not null;
   update drive_folders set account_key = null where account_key is not null;
   commit;
   ```

3. При смене ключа задай новый сейчас, до запуска (и у worker).
4. Запусти, проверь `/readyz`. Старая версия или старый ключ не должны подняться.

Без сброса новая версия может перепутать аккаунты и копии. После сброса:

- [копии не проверены](flows/files-cloud.md#старые-копии-после-переподключения);
- прерванная загрузка считается незагруженной, повтор запускает пользователь. Google найдёт файл по `most_doc_id`; на Яндексе непомеченный файл может задвоиться;
- `failed` с `uncertain`, `manual`, `independent` [не повторяется](model.md#documentsbackup_status);
- Google узнаёт аккаунт при обновлении токена, Яндекс — при новом подключении;
- после смены ключа пользователь должен отключить и подключить облако;
- старые ссылки на согласие (без `v3:`) не работают.

### Сбои Most Stickers

| Что случилось | Что делает бот | Что делать |
|---|---|---|
| Рестарт, выкат | [Дорабатывает апдейты](architecture.md#система). Черновики и превью [пропадают](architecture.md#состояние-в-памяти) | Ничего: пользователь шлёт картинку снова |
| Процесс упал | Апдейты [теряются](architecture.md#система). Оплаты найдёт [сверка](flows/stars.md#если-процесс-упал), мозаики закончит [восстановление](flows/stickers-mosaic.md#восстановление) | Причина в логе |
| База недоступна | `/readyz` 503. Без замка сообщения без ответа (`ensure user`), с [`advisory`](architecture.md#кто-владеет-приёмом-апдейтов) ждут в Telegram. Оплата [отклоняется](flows/stars.md#счёт-и-проверка-до-списания), незаписанную [найдёт сверка](flows/stars.md#платёж-не-записался). Старт без базы [падает](#процесс-не-стартует) | Почини базу, проверь сервис |
| Telegram недоступен при старте | [Завершается](#процесс-не-стартует), апдейты ждут | Проверь сервис, когда Telegram ответит |
| Telegram недоступен в работе | `/readyz` 200, ответы не уходят, `get telegram updates` в polling. Стикеры и паки [перепроверяет](flows/stickers-packs.md#стикеры-telegram-и-база), мозаики [позже](flows/stickers-mosaic.md#восстановление) | Жди, потом проверь `stars reconciled` и [наборы без пака](#наборы-most-stickers-без-пака) |
| `get telegram updates rejected` | Повторяет с паузой, `/readyz` 200. Код в `code` | 5xx, 429 — жди. 409 — стоит [webhook](#старт-и-миграции) или второй процесс (при перекрытии норма). 401 — новый токен и перезапуск. 409 и 401 сами не пройдут, через 24 ч апдейты пропадут |
| `stars reconcile failed` | Повторяет [с паузой](flows/stars.md#сверка-с-историей-stars), апдейты принимает | Причина в `err`: часть оплат и возвратов может быть не записана |

**После долгого сбоя:** проверь, что [перезапуски не кончились](#проверки-готовности-railway), есть `stars reconciled` и `/readyz` 200. Апдейты старше 24 ч Telegram [не хранит](https://core.telegram.org/bots/api#getting-updates), оплаты сверка найдёт.

### Продажа мозаик Most Stickers

Переменная `STICKER_MOSAIC_SALES`. [Что видит пользователь](products/most-stickers.md#купленные-мозаики), [протокол](flows/stars.md#счёт-и-проверка-до-списания).

- **Включить:** версия с миграцией 0004, `/readyz` 200, `true` и перезапуск. Сначала dev с покупкой и `/refund`, потом prod.
- **Выключить:** `false` и перезапуск. Купленное работает.

**Откат на версию без мозаик поштучно.** Версия с 0002 запишет их оплату как `unknown_offer` (только возврат), без 0002 [не запишет](#откат). Поэтому:

1. Выключи продажу.
2. Дождись `stars reconciled` от прохода, начатого после остановки старого процесса и после последней `record payment` (~5 минут; проход при старте не подходит).
3. Выкати старый `ref`, миграцию 0004 не откатывай.

На старой версии купленные мозаики недоступны, старые кнопки покупки мозаик открывают счёт на Pro. На новой остатки вернутся.

### Платежи Most Stickers: обращения

Пропущенные оплаты и возвраты бот [догоняет сам](flows/stars.md#сверка-с-историей-stars). Обращение — списано, но не выдано (`issue` в [model.md](model.md#most-stickers-stickers)). Выдать вручную нельзя, только вернуть звёзды.

**Найти:** `open_cases` > 0 в `stars reconciled`, в логе `payment needs support`. Источник правды — база:

```sql
SELECT charge_id, tg_user_id, issue, amount, created_at
FROM stickers.payments
WHERE issue IS NOT NULL AND refunded_at IS NULL
ORDER BY created_at;
```

**Закрыть:** админ (`STICKER_ADMIN_TG_ID`) пишет боту `/refund <charge_id>`; платежа нет в базе — `/refund <charge_id> <tg_user_id>`. Успех: `open_cases` уменьшился. Пустой `STICKER_ADMIN_TG_ID` — возвраты выключены.

**«Оплатил, а покупки нет».** Обращение из `/paysupport` приходит в [чат поддержки](#поддержка-most-stickers) с charge id.

1. Подожди сверку (до 5 минут), найди в `stickers.payments` по `charge_id` или `tg_user_id`.
2. Есть `refunded_at` — уже возвращено. Есть `issue` — закрой обращение.
3. Оба пусты — выдано: Pro и остаток мозаик в /pro, мозаики в /packs. Пустой `user_id` — пользователь удалил данные.
4. Вернуть выданное — `/refund <charge_id>`: все звёзды, снимается неиспользованное (дни Pro, несделанные мозаики). Старый платёж без периода Pro не меняет.
5. Нет ни в базе, ни в логе — ищи `stars reconcile failed`, `record payment`.

### Наборы Most Stickers без пака

[Стикер-паки](flows/stickers-packs.md#если-процесс-упал), [мозаики](flows/stickers-mosaic.md#сбои-и-потерянный-ответ-базы).

#### Мозаика зависла

Бот разбирает [сам](flows/stickers-mosaic.md#восстановление).

| В логе | Что делать |
|---|---|
| `outcome of making a mosaic is unknown` | Ничего: через 15–20 мин `mosaic recovered` (`made` — нашёлся ли набор). Нет ни его, ни открытой попытки — пак уже записан |
| `recover mosaic` с тем же `use_id` каждый проход | Устрани причину из `err` |

Незакрытые попытки (их наборы не удалять):

```sql
SELECT id, user_id, set_name, created_at FROM stickers.mosaic_uses WHERE status = 'reserved' ORDER BY created_at;
```

**Закрыть вручную** — только если причина не пройдёт и набор не прочитать никогда:

1. Открой `https://t.me/addemoji/<set_name>` или `getStickerSet`. Набор есть — не закрывай.
2. Набора нет (пользователю вернётся бесплатная мозаика или единица покупки, уведомления не будет; 0 строк — уже закрыто):

   ```sql
   UPDATE stickers.mosaic_uses SET status = 'released', settled_at = now() WHERE id = '<id>' AND status = 'reserved';
   ```

#### Набор стикеров без пака

1. **Найти** в логе Error с именем набора:
   - `sticker set left without a pack` — база не приняла пак, набор не удалён (`add sticker`, `add album sticker`; `make mosaic` — пользователь удалил данные);
   - `outcome of creating a sticker set is unknown` — неясно, создан набор или записан пак.
2. **Проверить:** убирать только без строк:

   ```sql
   SELECT id, user_id, deleted_at FROM stickers.packs WHERE name = '<имя>';
   SELECT id, user_id, status FROM stickers.mosaic_uses WHERE set_name = '<имя>' AND status = 'reserved';
   ```

   После неясного создания «not found» перепроверь позже: запрос мог опоздать.
3. **Убрать:** `curl -s "https://api.telegram.org/bot$TELEGRAM_TOKEN/deleteStickerSet" -d name=<имя>` с токеном Most Stickers.

Не трогай набор без такого лога: после «Удалить мои данные» паки остаются у пользователя. После падения процесса лога нет, сироту видно только в @Stickers. Warn `add sticker to <имя>` действий не требует.

### Поддержка Most Stickers

`/feedback` и `/paysupport` пишут в `FEEDBACK_CHAT_ID`. [Как идёт обращение](products/most-stickers.md#поддержка).

- **Чат:** закрытая группа команды или личка владельца. Из других групп бот выходит, читает только реплаи. Privacy mode не выключать.
- **Сотрудники** — участники чата: реплай на обращение уходит пользователю от имени бота.
- **Общий чат с Most Files** можно: отвечай реплаем на сообщение нужного бота.
- **Супергруппа** меняет [id](https://core.telegram.org/bots/api#message): узнай заново.
- **`STICKER_SUPPORT`** — запасной контакт (общая почта или канал, не личный аккаунт). Виден, если нет `FEEDBACK_CHAT_ID` или обращение не дошло. Проверяй вручную.

**Узнать id чата** (бот остановлен, иначе выйдет из группы):

1. Бот уже запускался — останови все реплики и сразу [`deleteWebhook`](#старт-и-миграции).
2. Добавь бота в группу, `curl -s "https://api.telegram.org/bot$TELEGRAM_TOKEN/getUpdates"`: `my_chat_member.chat.id` (для лички владелец пишет боту, `message.chat.id`).
   - Без параметров: без `offset` [апдейты не подтверждаются](https://core.telegram.org/bots/api#getupdates), а `allowed_updates` Telegram запомнит, и бот перестанет получать сообщения и оплаты.
   - В ответе чужие сообщения: не копируй.
   - Отдаются 100 самых старых. Нет нужного — запусти бота, дождись `pending_update_count: 0` в `getWebhookInfo` и начни заново, снова добавив бота.
3. Задай `FEEDBACK_CHAT_ID`, запусти бота.

### Запуск Most Tools

Список для владельца, сначала весь путь на dev, потом на prod. Что умеет бот — [products/most-tools.md](products/most-tools.md). Пока операции не включены в prod, бота не рекламируй: ни в каналах, ни на сайте. Ссылка на него из Most Files — [отдельный шаг](#ссылки-между-most-files-и-most-tools), последний.

**1. BotFather — два разных бота, dev и prod.**

1. `/newbot` для каждого. Токен клади сразу в переменную своего окружения Railway, в репозиторий и переписку — нет.
2. Команды не задавай: меню ставит сам бот при старте ([список](generated/commands.md#most-tools)).
3. Описание и «О боте» — честно: пока операции выключены — файлы он не обрабатывает, после включения — только включённое.
4. Оформление — из [#119](https://github.com/alexe0110/most-app/issues/119): у prod обычный аватар, у dev приглушённый, чтобы не перепутать; приветственная картинка общая.
5. Inline-режим и платежи не включай.

**2. Railway — свой сервис в каждом окружении**, по [общей таблице](#ci-и-деплой). Отличия:

- [ ] `BOT=toolsbot`; остальные переменные — [раздел «Most Tools»](generated/env.md#most-tools-cmdtoolsbot). `APP_ENV` и `TELEGRAM_BOT_USERNAME` — своего окружения.
- [ ] Для `TELEGRAM_MODE=webhook` — свой домен сервиса в `PUBLIC_URL` и новый `TELEGRAM_WEBHOOK_SECRET`, не от другого бота.
- [ ] Реплика одна.
- [ ] Размер на старте — до 2 vCPU и 3 GB, как у [Files и Stickers](#ресурсы-обработки-файлов); бюджет обработки тот же, `MEDIA_SLOTS=1`. Реальные пределы тарифа и цену ещё одного сервиса в dev и в prod проверь в Railway до создания.

**3. GitHub** — `RAILWAY_TOOLS_SERVICE` в `Most / dev` и `Most / production`. Пока её нет, задача `deploy_toolsbot` в Deploy dev красная, другие боты выкатываются.

**4. Проверка после выката:**

- [ ] В логе `starting` с нужным `revision` и `bot started` с `mode=webhook`, `/readyz` 200, ошибок нет.
- [ ] Меню команд на месте. `/start`, `/help`, `/cancel`, `/privacy` отвечают, в `/support` верный контакт — напиши по нему.
- [ ] `TOOLS_OPERATIONS` пуста: фото, файл, голосовое, обычный текст — по одному ответу; альбом — тоже один.
- [ ] Из группы бот выходит, написав, что работает в личке.
- [ ] Most Files и Most Stickers отвечают как раньше.

**5. Включение операций** — сначала dev, потом prod. [Имена операций](products/most-tools.md#операции-включены) через запятую в `TOOLS_OPERATIONS`, потом перезапуск. Ошибка в имени — процесс не стартует и в Telegram ничего не меняет.

В dev:

- [ ] `TOOLS_OPERATIONS=photo_pdf,compress,webp_jpg,pdf_rotate,pdf_pages,pdf_merge,file_info,file_clean`. `/help` называет все. Включать можно по одной: лишних кнопок и обещаний не появится.
- [ ] Фото, файл JPG, PNG и WEBP, альбом, ещё фото к альбому, «Обработать ещё», отмена до и во время обработки, файл больше 20 МБ, HEIC.
- [ ] «Сжать»: 1, 2, 5 МБ и «Свой размер», в том числе неверный; PNG — в JPG и в PNG. Иконки в сообщениях — из пака, предупреждения `custom emoji refused` в логе нет.
- [ ] PDF: повернуть; оставить и убрать страницы, в том числе с неверными номерами, «Назад» и `/cancel` на вопросе; склеить несколько, присланных по одному и альбомом; PDF с паролем.
- [ ] «О файле» и «Очистить метаданные»: JPG с геолокацией файлом, HEIC, PDF, DOCX, PDF с подписью. Предпросмотра ссылок нет, очищенная копия открывается.
- [ ] Несколько больших картинок подряд от двух пользователей: память и отказы — по [общей проверке](#проверка-в-dev-и-откат).
- [ ] В логе `file operation finished`; исходов `failed` нет, имён файлов и Telegram id тоже.

В prod — отдельным решением владельца:

- [ ] Проверка в dev пройдена на том же SHA, `/privacy` прочитан и верен.
- [ ] Операции включены, список для dev повторён на prod-боте.
- [ ] Описание в BotFather обновлено. Только после этого бота можно рекламировать.

**Выключить:** очисти `TOOLS_OPERATIONS` и перезапусти. Черновики пропадут, старые кнопки ответят, что не работают.

**6. Откат версии:** [Deploy prod](#откат) с прежним `ref`: данных у бота нет, терять нечего. Прежней версии ещё нет — останови сервис в Railway. Апдейты Telegram держит [до 24 часов](https://core.telegram.org/bots/api#getting-updates).

### Ссылки между Most Files и Most Tools

По умолчанию ссылок нет. Их включают две переменные, каждая у своего сервиса и в каждом окружении отдельно. Что они дают — [flows/handoff.md](flows/handoff.md).

| Сервис | Переменная | В dev | В prod |
|---|---|---|---|
| Most Files | `TOOLS_BOT_USERNAME` | имя dev-бота Most Tools | имя prod-бота Most Tools |
| Most Tools | `FILES_BOT_USERNAME` | имя dev-бота Most Files | имя prod-бота Most Files |

Имя — с `@` или без. Бот не стартует, если это не похоже на имя в Telegram или это он сам. Что имя чужое, с опечаткой или из другого окружения, код не узнает: проверяет только человек, открыв ссылку.

**Порядок** — сначала весь список на dev, потом на prod:

1. [ ] Most Tools в этом окружении работает, нужные операции включены и [проверены](#запуск-most-tools).
2. [ ] Most Tools: `FILES_BOT_USERNAME`, перезапуск. Под результатом есть «Сохранить в Most Files», «Открыть Most Files» открывает бота **этого** окружения, он отвечает «Сохранить файл из Most Tools».
3. [ ] Результат переслан туда, категория выбрана, документ открывается.
4. [ ] Most Files: `TOOLS_BOT_USERNAME`, перезапуск. `/convert` показывает три ссылки, «Справка» → «Работа с PDF» — «Обработать в Most Tools» и те же ссылки. Каждая открывает бота **этого** окружения с приветствием под свою задачу.
5. [ ] «Назад» из справки. Файл, присланный после `/convert`, сохраняется как обычно.
6. [ ] Есть событие `tools_offer`, в логе Most Tools — `started from another bot`.

На сайте ссылки на Most Tools нет, пока prod-бот не прошёл этот список.

**Откат** — очисти переменную и перезапусти сервис; переменные независимы. Кнопки пропадут, старые ответят, что не работают, а `/convert` в Most Files — что файлы он больше не преобразует. Уже показанные ссылки в чатах остаются, отозвать их нельзя: они открывают другого бота, и он отвечает как на обычный `/start`, если задача у него выключена.

### Выкат Most Files без конвертера

Версия, в которой у Most Files [остался только PDF из альбома](products/most-files.md#обработка-файлов-и-most-tools), выходит после того, как Most Tools её заменил, — в каждом окружении отдельно, сначала dev, потом prod.

**Merge в `main` сам выкатывает dev** ([как](#ci-и-деплой)), поэтому список для dev пройди до merge, для prod — до Deploy prod. Проверяй на живых ботах того же окружения:

1. [ ] В `TOOLS_OPERATIONS` все операции, и [список проверок](#запуск-most-tools) пройден со всеми форматами, которые умел Most Files: JPG, PNG, WEBP, PDF, а для метаданных — ещё HEIC, DOCX, XLSX, PPTX.
2. [ ] Most Tools умеет сжать до своего размера и отдать PNG: у Most Files это было. Версия без этого не подходит, даже если включены все операции.
3. [ ] Ссылки в обе стороны [настроены и проверены](#ссылки-между-most-files-и-most-tools). `TOOLS_BOT_USERNAME` задан у Most Files **до** выката этой версии, иначе `/convert` и старые кнопки никуда не ведут. В прежней версии `/convert` вместо трёх ссылок показывает кнопку «Обработать в Most Tools», они за ней.
4. [ ] В [логе Most Tools](metrics.md#лог-most-tools) нет необъяснённых `failed`, `timeout` и `delivery_unknown`, обращения об операциях разобраны.

Что `/convert` показывает ссылки, видно только после выката: пройди пункты 4–6 списка ссылок ещё раз и собери один альбом в PDF.

**Откат** — прежний проверенный релиз одного Most Files, Most Tools не трогай: в prod — [Deploy prod](#откат) с прежним `ref`, в dev — revert в `main`. Миграций в этой версии нет, данные не меняются. Очистка `TOOLS_BOT_USERNAME` конвертер не вернёт, только уберёт ссылки.

### Событие inline_sent

BotFather → `/setinlinefeedback` → бот → `Enabled`, для Most Files dev и prod. Без этого `inline_sent` не пишется.

## Инварианты

- В prod — только SHA, прошедший Tests в том же запуске.
- Схема меняется только миграциями, совместимыми с предыдущей версией кода.
- Секреты и переменные — в GitHub и Railway, не в репозитории.
- Один бот Most Stickers — одна база, насовсем: наборы меняет только [создавший бот](https://core.telegram.org/bots/api#addstickertoset), история Stars отдаётся [по токену](https://core.telegram.org/bots/api#getstartransactions), в `stickers.payments` нет колонки бота.

## Где в коде

| Что | Код |
|---|---|
| CI и деплой | `.github/workflows/`, `SCOPE_*` в `makefile`, `Dockerfile`, `.dockerignore`, `.github/dependabot.yml` |
| Порядок старта, `revision` | `cmd/docsbot/main.go`, `cmd/stickerbot/main.go`, `cmd/toolsbot/main.go` |
| Переменные, `migrate` | `internal/platform/config`, `migrations/command.go` |
| Миграции и схема | `migrations/`, `internal/platform/db` (`Schema.Prepare`) |
| Probe, остановка, роли, замок приёма, имя бота | `internal/platform/tg` (`Serve`, `ServeWorker`, `VerifyUsername`), `internal/platform/db/intake.go` |
| Облачная очередь | `internal/docsbot/jobs/ownership.go`, `queue.go`, `internal/docsbot/postgres/cloud_locks.go` |
| Обработка файлов, память | `internal/platform/admission`, `internal/platform/convert` (`sticker.go`, `sticker_benchmark_test.go`) |

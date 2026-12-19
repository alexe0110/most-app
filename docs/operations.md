# Эксплуатация

Как боты выкатываются, мигрирует, откатывается и что настраивается руками.
Читать перед деплоем, сменой окружения или настройкой нового бота. Переменные окружения — [generated/env.md](generated/env.md).

```mermaid
flowchart TD
    PR["Pull request"] --> CI["Tests и Linters"]
    CI --> M["Merge в main"]
    M --> TS["Tests: core"]
    M --> TD["Tests: docsbot"]
    M --> TT["Tests: stickerbot"]
    TS --> RD["railway up docsbot в dev"]
    TD --> RD
    TS --> RS["railway up stickerbot в dev"]
    TT --> RS
    W["Ручной запуск Deploy prod: ref и бот"] --> DP["Tests: core и бота"]
    DP --> AP["Подтверждение в environment"]
    AP --> RP["railway up бота в prod"]
```

## Как работает

### CI и деплой

Workflows — в `.github/workflows/`. Автодеплой платформы из GitHub не используется: выкатывают только GitHub Actions через Railway CLI (`railway up --ci`).

- **Tests** (`tests.yml`) — на каждый pull request и как часть деплоя. Пакеты разбиты на части (`SCOPE_*` в `makefile`): `core` (platform, миграции, docsgen), `docsbot`, `stickerbot`. У каждой части два job: `unit_tests` (сборка, `make test SCOPE=…`, у ботов ещё Docker-образ) и `integration_tests` (`make test-int SCOPE=…`). Проверки всего репо идут в `unit_tests (core)`: `go.mod` в порядке, у каждого пакета есть часть (`make test-scopes`), `sqlc generate` и `make docs` не дают diff. Такие проверки оформлены шагами, а не отдельными job: пропущенный job всё равно виден на графе запуска. На pull request тестируются все части, в деплое — та, что передана во входе `scope`.
- **Linters** (`linters.yml`) — `golangci-lint` на pull request и на push в `main` (для бейджа). Деплой линтеры не ждёт.
- **Deploy dev** (`deploy-dev.yml`) — на push в `main`: тесты `core`, `docsbot` и `stickerbot` параллельно; каждый бот выкатывается, когда прошли `core` и его тесты, — падение одного бота не держит другой. Новый запуск отменяет предыдущий.
- **Deploy prod** (`deploy-prod.yml`) — только вручную (`workflow_dispatch`) с входами `ref` (ветка, тег или SHA, по умолчанию `main`) и `bot` (`docsbot`, `stickerbot` или `all`): тесты `core` и выбранного бота на этом `ref`, затем `railway up` из него же. Job деплоя идёт в защищённом environment, запуск подтверждает ревьюер. Запуски prod не отменяют друг друга.
- **_Reusable / Railway deploy** (`railway.yml`) — не отдельный пайплайн, а общий шаг деплоя одного бота, его вызывают Deploy dev и Deploy prod. В списке workflows GitHub показывает его как обычный. Выбирает сервис по боту; если переменная сервиса не задана или у обоих ботов один сервис, падает с понятной ошибкой.

Каждый бот — свой сервис в одном проекте Railway. Образ один (`Dockerfile`), команду выбирает переменная сервиса `BOT` (Railway передаёт её в `ARG BOT`). `BOT` обязателен у каждого сервиса: без него сборка падает, а не собирает чужого бота.

Настройки в GitHub (Settings → Environments, у dev и prod свои значения):

| Тип | Имя | Что это |
|---|---|---|
| secret | `RAILWAY_TOKEN` | токен Railway для окружения |
| variable | `RAILWAY_SERVICE` | сервис Most Files |
| variable | `RAILWAY_STICKER_SERVICE` | сервис Most Stickers |

В Railway у сервиса Most Files — переменная `BOT=docsbot`, у сервиса Most Stickers — `BOT=stickerbot` и переменные из раздела «Most Stickers» в [generated/env.md](generated/env.md).

Образ собирается из `Dockerfile`: статический бинарь `cmd/$BOT` в distroless-образе.

### Старт и миграции

```mermaid
sequenceDiagram
    participant A as docsbot
    participant DB as Postgres
    A->>A: config.Load, проверка env
    A->>DB: goose: миграции migrations/docsbot/
    A->>DB: River: миграции очереди
    A->>A: сборка сервиса и воркеров
    A->>A: HTTP: /healthz, OAuth, страницы, webhook
```

- Миграции применяются при каждом старте: сначала goose (`platform/db.Migrate`), затем у Most Files — River (`platform/jobs.Migrate`). Ошибка миграции — сервис не стартует.
- Каждый бот применяет только свой набор (`migrations.Docsbot()`, `migrations.Stickerbot()`) и пишет версии в свою таблицу goose: `goose_db_version` у Most Files, `goose_db_version_stickerbot` у Most Stickers. Выкат одного бота не меняет схему другого, порядок выката ботов не важен.
- Миграции только вперёд. Откат — новый деплой старого `ref` через Deploy prod; старая версия должна работать с текущей схемой, поэтому миграция не ломает предыдущую версию кода.
- `GET /healthz` отвечает `ok` после успешного запуска. К этому моменту в webhook-режиме уже зарегистрирован webhook, а Most Stickers завершил [сверку платежей](stickerbot.md#решения). Ошибка запуска HTTP или регистрации webhook завершает процесс с ненулевым кодом.
- Для обоих сервисов Railway задайте `RAILWAY_DEPLOYMENT_DRAINING_SECONDS=15`, чтобы после SIGTERM у процесса было время [обработать принятые апдейты](architecture.md#система). По умолчанию Railway посылает SIGKILL без задержки. [Документация Railway](https://docs.railway.com/deployments/reference).
- Telegram: режим приёма апдейтов — `TELEGRAM_MODE` ([env.md](generated/env.md)).

### Логи

JSON в stdout (`platform/logging`, `slog`), уровень — `LOG_LEVEL` ([env.md](generated/env.md)). Что можно и нельзя писать в лог — [security.md](security.md#логи).

### Метрики

Продуктовые события пишутся в таблицу `events` (смысл — [model.md](model.md)). Готовые запросы — [metrics.sql](metrics.sql):

```bash
psql "$DATABASE_URL" -f docs/metrics.sql
```

Источник привлечения — payload ссылки `https://t.me/<бот>?start=<источник>` (`a-z`, `0-9`, `_`, до 32 символов), пишется при первом `/start`.

## Ручные шаги

### Корневая папка на Google Диске

Имя задаёт `DRIVE_ROOT_FOLDER` (по умолчанию «Most Docs»). Чтобы тестовый бот не писал в ту же папку, что основной, в dev задают другое имя.

После смены имени очистить кеш id папок Google в БД этого окружения, иначе категории указывают в старое дерево:

```sql
DELETE FROM drive_folders WHERE provider = 'google';
```

### Яндекс Диск

Необязателен: без `YANDEX_CLIENT_ID` и `YANDEX_CLIENT_SECRET` работает только Google Диск; задан только один — ошибка старта ([env.md](generated/env.md)). Приложение в Яндекс OAuth:

- Redirect URI — `<PUBLIC_URL>/oauth/yandex/callback`;
- доступ — `cloud_api:disk.app_folder`;
- имя приложения задаёт папку «Приложения/<имя>». Оно должно совпадать с `yandexAppFolder` (`cmd/docsbot/clouds.go`) и с текстом страницы `/privacy`.

Перед первым запуском версии с [новой проверкой копий](flows.md#проверка-копии-на-яндекс-диске) останови все старые процессы, которые потребляют `drive_upload`, и дождись завершения уже начатых задач. Это касается автоматического Deploy dev после пуша в main и ручного Deploy prod. Оставь ещё не начатые задачи в River для новой версии. Повторно проверь, что старые реплики не стартуют вместе с новыми. Старые потребители игнорируют дополнительный ID документа в задаче корзины и могут выполнить прежнюю запись по пути. Откат допустим только при отключённых старых потребителях этой очереди, пока риск сохраняется.

Для ручного восстановления пользователь открывает папку приложения, проверяет копию в прежней папке категории или проверяет имя из карточки в «Копии Most». У независимой копии нет расширения: имя должно переживать изменения формата, названия или категории и повтор работы. Документ можно снова скачать из Telegram, чтобы узнать подходящее расширение и сохранить копию вручную. Копия после `202` может появиться позже. Если пользователь переместил копию со стабильного пути до фиксации результата, повтор задачи после сбоя может создать ещё одну отдельную копию на освободившемся пути. Привязка прежних копий к конкретному аккаунту и неизменяемый ID объекта для записи требуют отдельного решения.

### Платежи Most Stickers: восстановление и обращения

Как бот сам догоняет пропущенные оплаты и возвраты — [сверка платежей](stickerbot.md#решения). Руками нужно только закрывать обращения: это платежи, которые списаны, но Pro не дали (`issue` в [model.md](model.md#most-stickers-stickers)).

- **Как заметить.** Каждый проход сверки пишет `stars reconciled` с `open_cases`. Пока открытые обращения есть, уровень — Warn. Новое обращение пишется в лог один раз: `payment needs support` с `charge_id`, `tg_user_id` и `issue`. Источник правды — база, лог может потеряться при падении:

  ```sql
  SELECT charge_id, tg_user_id, issue, amount, created_at
  FROM stickers.payments
  WHERE issue IS NOT NULL AND refunded_at IS NULL
  ORDER BY created_at;
  ```

- **Как закрыть.** Админ (`STICKER_ADMIN_TG_ID`) пишет боту в личку `/refund <charge_id>`. Бот возвращает звёзды и записывает возврат — обращение закрыто. Для платежа, которого нет в базе (он есть только в логе), команда — `/refund <charge_id> <tg_user_id>`.
- **Пользователь пишет в /paysupport, что оплатил, а Pro нет.** Подожди один проход сверки (до 5 минут, после сбоя — до 30). Если платёж стал обращением, верни звёзды по `charge_id`, как описано выше. Если платежа нет ни в базе, ни в логе, смотри ошибки `stars reconcile failed` и `record payment`.
- **Возврат, сделанный вне бота** (Telegram прислал `refunded_payment` или он есть в истории Stars), применяется сам; повторный `/refund` ответит «Этот платёж уже возвращён.».

### Событие inline_sent

Telegram присылает выбор inline-результата, только если для бота включена обратная связь: BotFather → `/setinlinefeedback` → бот → `Enabled`. Делается руками для каждого бота (dev и prod); без этого `inline_sent` не пишется.

## Инварианты

- В prod попадает только `ref`, на котором прошли Tests в том же запуске.
- Схема меняется только миграциями при старте; миграции не ломают предыдущую версию кода.
- Значения секретов и переменных живут в GitHub и Railway, не в репозитории.

## Где в коде

- `.github/workflows/` — `tests.yml`, `linters.yml`, `deploy-dev.yml`, `deploy-prod.yml`, `railway.yml`; части пакетов — `SCOPE_*` в `makefile`.
- `cmd/docsbot/main.go` — порядок старта, миграции, `/healthz`.
- `migrations/` — наборы миграций ботов (`docsbot/`, `stickerbot/`, `embed.go`); `internal/platform/db` — `Migrate` (goose); `internal/platform/jobs` — `Migrate` (River).
- `internal/platform/config` — чтение и проверка env.
- `internal/platform/logging` — логгер.
- `Dockerfile`, `docs/metrics.sql`.

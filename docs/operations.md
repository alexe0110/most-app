# Эксплуатация

Как боты выкатываются, мигрирует, откатывается и что настраивается руками.
Читать перед деплоем, сменой окружения или настройкой нового бота. Переменные окружения — [generated/env.md](generated/env.md).

```mermaid
flowchart TD
    PR["Pull request"] --> CI["Tests и Linters"]
    CI --> M["Merge в main"]
    M --> TS["Tests: shared"]
    M --> TD["Tests: docsbot"]
    M --> TT["Tests: stickerbot"]
    TS --> RD["railway up docsbot в dev"]
    TD --> RD
    TS --> RS["railway up stickerbot в dev"]
    TT --> RS
    W["Ручной запуск Deploy prod: ref и бот"] --> DP["Tests: shared и бота"]
    DP --> AP["Подтверждение в environment"]
    AP --> RP["railway up бота в prod"]
```

## Как работает

### CI и деплой

Workflows — в `.github/workflows/`. Автодеплой платформы из GitHub не используется: выкатывают только GitHub Actions через Railway CLI (`railway up --ci`).

- **Tests** (`tests.yml`) — на каждый pull request и как часть деплоя. Пакеты разбиты на части (`SCOPE_*` в `makefile`): `shared` (platform, миграции, docsgen), `docsbot`, `stickerbot`; у каждой свои jobs unit- и integration-тестов (`make test SCOPE=…`, `make test-int SCOPE=…`). Ещё: `go.mod` в порядке и у каждого пакета есть часть (`make test-scopes`), Docker-образ бота собирается, `sqlc generate` и `make docs` не дают diff. На pull request — все части; в деплое — вход `scope`.
- **Linters** (`linters.yml`) — `golangci-lint`, только на pull request. Деплой их не запускает.
- **Deploy dev** (`deploy-dev.yml`) — на push в `main`: тесты `shared`, `docsbot` и `stickerbot` параллельно; каждый бот выкатывается, когда прошли `shared` и его тесты, — падение одного бота не держит другой. Новый запуск отменяет предыдущий.
- **Deploy prod** (`deploy-prod.yml`) — только вручную (`workflow_dispatch`) с входами `ref` (ветка, тег или SHA, по умолчанию `main`) и `bot` (`docsbot`, `stickerbot` или `all`): тесты `shared` и выбранного бота на этом `ref`, затем `railway up` из него же. Job деплоя идёт в защищённом environment, запуск подтверждает ревьюер. Запуски prod не отменяют друг друга.
- **Railway deploy** (`railway.yml`) — общий шаг деплоя одного бота: выбирает сервис по боту, без переменной сервиса падает с понятной ошибкой.

Каждый бот — свой сервис в одном проекте Railway. Образ один (`Dockerfile`), команду выбирает переменная сервиса `BOT` (Railway передаёт её в `ARG BOT`). `BOT` обязателен у каждого сервиса: без него сборка падает, а не собирает чужого бота.

Настройки в GitHub (Settings → Environments, у dev и prod свои значения):

| Тип | Имя | Что это |
|---|---|---|
| secret | `RAILWAY_TOKEN` | токен Railway для окружения |
| variable | `RAILWAY_SERVICE` | сервис Most Files |
| variable | `RAILWAY_STICKER_SERVICE` | сервис Most Stickers |

В Railway у сервиса Most Files — переменная `BOT=docsbot`, у сервиса Most Stickers — `BOT=stickerbot` и переменные из раздела «Most Stickers» в [generated/env.md](generated/env.md).

Миграции общие: их применяет любой бот при старте, поэтому новый бот может изменить схему под старым кодом соседа. Первый выкат Most Stickers в prod — сначала `bot=docsbot` с тем же `ref` (новый `purge_users` умеет пропускать пользователей, которых держит другой бот), потом `bot=stickerbot`. Иначе старый `purge_users` падает на первом таком пользователе и каждый день не чистит ни пользователей, ни старые события.

Образ собирается из `Dockerfile`: статический бинарь `cmd/$BOT` в distroless-образе.

### Старт и миграции

```mermaid
sequenceDiagram
    participant A as docsbot
    participant DB as Postgres
    A->>A: config.Load, проверка env
    A->>DB: goose: миграции migrations/
    A->>DB: River: миграции очереди
    A->>A: сборка сервиса и воркеров
    A->>A: HTTP: /healthz, OAuth, страницы, webhook
```

- Миграции применяются при каждом старте (`cmd/docsbot/main.go`): сначала goose (`platform/db.Migrate`), затем River (`platform/jobs.Migrate`). Ошибка миграции — сервис не стартует.
- Миграции только вперёд. Откат — новый деплой старого `ref` через Deploy prod; старая версия должна работать с текущей схемой, поэтому миграция не ломает предыдущую версию кода.
- `GET /healthz` отвечает `ok`, когда HTTP-сервер поднят. База им не проверяется.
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

### Событие inline_sent

Telegram присылает выбор inline-результата, только если для бота включена обратная связь: BotFather → `/setinlinefeedback` → бот → `Enabled`. Делается руками для каждого бота (dev и prod); без этого `inline_sent` не пишется.

## Инварианты

- В prod попадает только `ref`, на котором прошли Tests в том же запуске.
- Схема меняется только миграциями при старте; миграции не ломают предыдущую версию кода.
- Значения секретов и переменных живут в GitHub и Railway, не в репозитории.

## Где в коде

- `.github/workflows/` — `tests.yml`, `linters.yml`, `deploy-dev.yml`, `deploy-prod.yml`, `railway.yml`; части пакетов — `SCOPE_*` в `makefile`.
- `cmd/docsbot/main.go` — порядок старта, миграции, `/healthz`.
- `internal/platform/db` — `Migrate` (goose); `internal/platform/jobs` — `Migrate` (River).
- `internal/platform/config` — чтение и проверка env.
- `internal/platform/logging` — логгер.
- `Dockerfile`, `docs/metrics.sql`.

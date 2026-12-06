# Эксплуатация

Как бот выкатывается, мигрирует, откатывается и что настраивается руками.
Читать перед деплоем, сменой окружения или настройкой нового бота. Переменные окружения — [generated/env.md](generated/env.md).

```mermaid
flowchart TD
    PR["Pull request"] --> CI["Tests и Linters"]
    CI --> M["Merge в main"]
    M --> DD["Deploy dev: Tests"]
    DD --> RD["railway up в dev"]
    W["Ручной запуск Deploy prod с ref"] --> DP["Deploy prod: Tests"]
    DP --> AP["Подтверждение в environment"]
    AP --> RP["railway up в prod"]
```

## Как работает

### CI и деплой

Workflows — в `.github/workflows/`. Автодеплой платформы из GitHub не используется: выкатывают только GitHub Actions через Railway CLI (`railway up --ci`).

- **Tests** (`tests.yml`) — на каждый pull request и как часть деплоя: unit-тесты (`make test`) и проверка, что `go.mod` в порядке; integration-тесты (`make test-int`); проверка генерации — `sqlc generate` и `make docs` не дают diff.
- **Linters** (`linters.yml`) — `golangci-lint`, только на pull request. Деплой их не запускает.
- **Deploy dev** (`deploy-dev.yml`) — на push в `main`: Tests, затем `railway up` в dev. Новый запуск отменяет предыдущий.
- **Deploy prod** (`deploy-prod.yml`) — только вручную (`workflow_dispatch`) с входом `ref` (ветка, тег или SHA, по умолчанию `main`): Tests на этом `ref`, затем `railway up` из него же. Job деплоя идёт в защищённом environment, запуск подтверждает ревьюер. Запуски prod не отменяют друг друга.

Настройки в GitHub (Settings → Environments, у dev и prod свои значения):

| Тип | Имя | Что это |
|---|---|---|
| secret | `RAILWAY_TOKEN` | токен Railway для окружения |
| variable | `RAILWAY_SERVICE` | сервис, в который идёт `railway up` |

Образ собирается из `Dockerfile`: статический бинарь `cmd/docsbot` в distroless-образе.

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
- Telegram: `TELEGRAM_MODE` — `polling` или `webhook` (тогда нужен `TELEGRAM_WEBHOOK_SECRET`).

### Логи

JSON в stdout (`platform/logging`, `slog`), уровень — `LOG_LEVEL` (`debug`, `info`, `warn`, `error`; по умолчанию `info`). Что можно и нельзя писать в лог — [security.md](security.md#логи).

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

Необязателен: без `YANDEX_CLIENT_ID` и `YANDEX_CLIENT_SECRET` работает только Google Диск; задан только один — ошибка старта. Приложение в Яндекс OAuth:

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

- `.github/workflows/` — `tests.yml`, `linters.yml`, `deploy-dev.yml`, `deploy-prod.yml`.
- `cmd/docsbot/main.go` — порядок старта, миграции, `/healthz`.
- `internal/platform/db` — `Migrate` (goose); `internal/platform/jobs` — `Migrate` (River).
- `internal/platform/config` — чтение и проверка env.
- `internal/platform/logging` — логгер.
- `Dockerfile`, `docs/metrics.sql`.

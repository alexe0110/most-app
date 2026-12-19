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
    A->>A: HTTP: /healthz, /readyz, OAuth, страницы, webhook
```

- Миграции применяются при каждом старте: сначала goose (`platform/db.Migrate`), затем у Most Files — River (`platform/jobs.Migrate`). Ошибка миграции — сервис не стартует.
- Каждый бот применяет только свой набор (`migrations.Docsbot()`, `migrations.Stickerbot()`) и пишет версии в свою таблицу goose: `goose_db_version` у Most Files, `goose_db_version_stickerbot` у Most Stickers. Выкат одного бота не меняет схему другого, порядок выката ботов не важен.
- Миграции только вперёд. Откат — новый деплой старого `ref` через Deploy prod; старая версия должна работать с текущей схемой, поэтому миграция не ломает предыдущую версию кода.
- `GET /healthz` отвечает 200 (`ok`), пока HTTP-сервер доступен, включая остановку. БД и внешние API при этом не вызываются. `GET /readyz` отвечает 200 при готовности принимать апдейты, доступной БД (до 1 с на ping) и работающем клиенте River у Most Files. При остановке приёма, ошибке БД или остановленном River — 503. К запуску HTTP уже зарегистрирован webhook (в этом режиме), а Most Stickers завершил [сверку платежей](products/most-stickers.md#решения). Ошибки запуска, listener и остановки завершают процесс с ненулевым кодом.
- Для обоих сервисов Railway задайте `RAILWAY_DEPLOYMENT_DRAINING_SECONDS=15`, чтобы после SIGTERM у процесса было время [обработать принятые апдейты](architecture.md#система). По умолчанию Railway посылает SIGKILL без задержки. [Документация Railway](https://docs.railway.com/deployments/reference).
- Telegram: режим приёма апдейтов — `TELEGRAM_MODE` ([env.md](generated/env.md)). Оба HTTP probe доступны в webhook и polling.

### Проверки готовности Railway

В настройках каждого сервиса (Most Files и Most Stickers) в dev и prod укажите HTTP Healthcheck Path `/readyz`. Сначала выкатите версию с этим маршрутом на dev, убедитесь, что оба probe отвечают 200, затем переключите путь в Railway и проверьте следующий деплой. После проверки dev повторите для prod. Порт проверки — `PORT` сервиса, draining — как описано выше. При откате на версию без `/readyz` сначала верните прежний путь `/healthz`, затем выкатывайте старый ref.

Проверка готовности нужна для допуска реплики к трафику. Приём апдейтов и доступность очереди ещё не гарантируют завершения их обработки. Railway также поддерживает [непрерывные healthchecks](https://docs.railway.com/deployments/healthchecks#continuous-healthchecks) в зависимости от настроек сервиса. Для наблюдения за БД, обработкой задач и внешними API нужны отдельные метрики и оповещения.

### Логи

JSON в stdout (`platform/logging`, `slog`), уровень — `LOG_LEVEL` ([env.md](generated/env.md)). Что можно и нельзя писать в лог — [security.md](security.md#логи).

### Метрики

Продуктовые события пишутся в таблицу `events` (смысл — [model.md](model.md)). Готовые запросы — [metrics.sql](metrics.sql):

```bash
psql "$DATABASE_URL" -f docs/metrics.sql
```

Для Most Files отдельно следите за количеством готовых к выполнению задач River и возрастом самой старой из них (по каждой очереди). В БД River — это строки `river_job` в состояниях `available`, `scheduled` или `retryable` с `scheduled_at <= now()`; задержка — `now() - min(scheduled_at)`. Следите также за временем исполнения задач в состоянии `running` по `attempted_at` и за задачами `discarded`. Рост этих показателей при зелёном `/readyz` требует проверки воркеров, логов и облачных API. Ожидающие будущего запуска задачи не считаются просроченными.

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

### Платежи Most Stickers: обращения

Пропущенные оплаты и возвраты бот догоняет сам: [сверка платежей](products/most-stickers.md#решения). Руками закрывают только обращения, то есть списанные платежи без Pro (`issue` в [model.md](model.md#most-stickers-stickers)).

- **Найти.** Сигнал — `open_cases` в логе сверки. Новое обращение один раз пишется в лог как `payment needs support` (`charge_id`, `tg_user_id`, `issue`). Лог может потеряться при падении, поэтому источник правды — база:

  ```sql
  SELECT charge_id, tg_user_id, issue, amount, created_at
  FROM stickers.payments
  WHERE issue IS NOT NULL AND refunded_at IS NULL
  ORDER BY created_at;
  ```

- **Закрыть.** Админ (`STICKER_ADMIN_TG_ID`) пишет боту в личку `/refund <charge_id>`: бот возвращает звёзды и записывает возврат. Платёж, который есть только в логе, а в базе нет: `/refund <charge_id> <tg_user_id>`.
- **«Оплатил, а Pro нет» в /paysupport.** Подожди ближайший проход сверки. Если платёж стал обращением, закрой его, как описано выше. Если его нет ни в базе, ни в логе, ищи в логе ошибки `stars reconcile failed` и `record payment`.

### Событие inline_sent

Telegram присылает выбор inline-результата, только если для бота включена обратная связь: BotFather → `/setinlinefeedback` → бот → `Enabled`. Делается руками для каждого бота (dev и prod); без этого `inline_sent` не пишется.

## Инварианты

- В prod попадает только `ref`, на котором прошли Tests в том же запуске.
- Схема меняется только миграциями при старте; миграции не ломают предыдущую версию кода.
- Значения секретов и переменных живут в GitHub и Railway, не в репозитории.

## Где в коде

- `.github/workflows/` — `tests.yml`, `linters.yml`, `deploy-dev.yml`, `deploy-prod.yml`, `railway.yml`; части пакетов — `SCOPE_*` в `makefile`.
- `cmd/docsbot/main.go` — порядок старта и миграции.
- `migrations/` — наборы миграций ботов (`docsbot/`, `stickerbot/`, `embed.go`); `internal/platform/db` — `Migrate` (goose); `internal/platform/jobs` — `Migrate` (River).
- `internal/platform/config` — чтение и проверка env.
- `internal/platform/logging` — логгер.
- `Dockerfile`, `docs/metrics.sql`.

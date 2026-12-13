# Most

Серия Telegram-ботов на общем Go-ядре. Первый бот — **Most Files** (`docsbot`): принимает документы в Telegram, раскладывает по категориям и находит их. Документы остаются в Telegram, а копии уходят на Google Диск или Яндекс Диск пользователя, если он подключил облако.

Второй бот — **Most Stickers** (`stickerbot`): делает из картинок стикеры и мозаики из эмодзи, складывает в паки пользователя. Подробно — [docs/stickerbot.md](docs/stickerbot.md).

```mermaid
flowchart LR
    U["Пользователь"] -->|"файл"| B["Most Files"]
    B -->|"документ: file_id, название, категория"| DB[("Postgres")]
    B -->|"копия файла"| G["Google Диск"]
    B -->|"копия файла"| Y["Яндекс Диск"]
    B -->|"прислать, найти, inline"| U
```

Как устроен код — [CLAUDE.md](CLAUDE.md) и [docs/](#документация).

## Требования

- Go 1.27+
- Docker — Postgres для локального запуска и integration-тестов
- `golangci-lint` v2
- для `make migrate` и `make sqlc`: CLI `goose` и `sqlc`

```bash
go install github.com/pressly/goose/v3/cmd/goose@latest
go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0
```

## Переменные окружения

Приложение читает только переменные окружения; `.env` само не загружает. Шаблон — `.env.example`, описание всех переменных — [docs/generated/env.md](docs/generated/env.md).

```bash
cp .env.example .env      # заполнить значения
set -a; source .env; set +a
```

## Запуск

```bash
make db-up    # Postgres в Docker
make run      # бот; миграции применяются при старте
```

## Команды

| Команда | Что делает |
|---|---|
| `make help` | список целей |
| `make run` | запустить бота |
| `make test` | unit-тесты, `-race` и случайный порядок, без Docker; `SCOPE=shared\|docsbot\|stickerbot` — только эта часть |
| `make test-int` | integration-тесты (нужен Docker); `SCOPE` — так же |
| `make test-cover` | покрытие unit + integration по пакетам (нужен Docker) |
| `make test-e2e` | e2e-тесты (заготовка) |
| `make lint` | `golangci-lint`, включая `depguard` |
| `make db-up` | поднять Postgres |
| `make migrate` | применить миграции обоих ботов к `$DATABASE_URL` |
| `make sqlc` | сгенерировать код из SQL |
| `make docs` | сгенерировать `docs/generated/` |

Перед push — «Before done» в [CLAUDE.md](CLAUDE.md#commands).

## Стек

| Что | Чем |
|---|---|
| Язык | Go |
| Telegram | `github.com/go-telegram/bot` |
| БД | PostgreSQL, `pgx`, запросы через `sqlc`, миграции `goose` |
| Очередь задач | River (на той же Postgres) |
| OAuth | `golang.org/x/oauth2` |
| PDF и изображения | `pdfcpu`, `go-pdf/fpdf`, `golang.org/x/image`, `bep/imagemeta` |
| Тесты | `testify`, `testcontainers-go` |

Google Диск и Яндекс Диск вызываются по HTTP своими клиентами (`internal/platform/gdrive`, `internal/platform/yadisk`), без SDK.

## Документация

| Файл | О чём |
|---|---|
| [docs/product.md](docs/product.md) | сценарии пользователя: экраны, кнопки, правила |
| [docs/architecture.md](docs/architecture.md) | слои, пакеты, сборка, инварианты |
| [docs/flows.md](docs/flows.md) | фоновые потоки: загрузка в облако, синхронизация, корзина, OAuth, отключение |
| [docs/model.md](docs/model.md) | таблицы, их владельцы и статусы |
| [docs/security.md](docs/security.md) | что храним, токены, логи, удаление данных |
| [docs/operations.md](docs/operations.md) | деплой, миграции, откат, ручные шаги, метрики |
| [docs/code_conventions.md](docs/code_conventions.md) | как пишется код |
| [docs/learning.md](docs/learning.md) | шпаргалка Python → Go |
| [docs/texts.md](docs/texts.md) | пользовательские тексты: термины, эмодзи |
| [docs/metrics.sql](docs/metrics.sql) | запросы продуктовых метрик |
| [docs/generated/](docs/generated/) | схема БД, env, команды, пакеты — `make docs`, руками не правится |

## Деплой

GitHub Actions: dev — после merge в `main`, prod — вручную с выбором `ref`. Подробно — [docs/operations.md](docs/operations.md).

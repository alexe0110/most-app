# Most

[![Deploy dev](https://github.com/alexe0110/most-app/actions/workflows/deploy-dev.yml/badge.svg)](https://github.com/alexe0110/most-app/actions/workflows/deploy-dev.yml)
[![Linters](https://github.com/alexe0110/most-app/actions/workflows/linters.yml/badge.svg)](https://github.com/alexe0110/most-app/actions/workflows/linters.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/alexe0110/most-app)](go.mod)

Серия Telegram-ботов на общем Go-ядре:

- **Most Files** (`docsbot`) хранит документы в Telegram, раскладывает их по категориям и находит. Если пользователь подключил облако, бот копирует файлы на его Google Диск или Яндекс Диск.
- **Most Stickers** (`stickerbot`) делает из картинок стикеры и мозаики из эмодзи и складывает их в паки пользователя. Подробнее в [docs/products/most-stickers.md](docs/products/most-stickers.md).
- **Most Tools** (`toolsbot`) — утилиты для фото и файлов, без базы и аккаунтов. PDF из фото, сжатие картинок, WEBP в JPG, поворот, страницы и склейка PDF, просмотр и очистка метаданных; операции включаются настройкой, по умолчанию выключены. Подробнее в [docs/products/most-tools.md](docs/products/most-tools.md).

```mermaid
flowchart LR
    U(["👤 Пользователь<br/>в Telegram"])

    subgraph core["Общее ядро · internal/platform"]
        F["📄 Most Files<br/>docsbot"]
        S["🎨 Most Stickers<br/>stickerbot"]
        T["🧰 Most Tools<br/>toolsbot"]
    end

    DB[("🐘 Postgres<br/>у Most Files и Most Stickers свои таблицы<br/>очередь River у Most Files")]
    G["Google Диск"]
    Y["Яндекс Диск"]
    P["Паки<br/>и Stars в Telegram"]

    U <-->|"документы, поиск, inline"| F
    U <-->|"картинки → стикеры, мозаики"| S
    U <-->|"фото → PDF, сжатие, JPG"| T
    F --> DB
    S --> DB
    F -.->|"копия файла"| G
    F -.->|"копия файла"| Y
    S --> P
```

## Быстрый старт

Нужны Go (версия в [go.mod](go.mod)), Docker и `golangci-lint` v2.

```bash
cp .env.example .env          # заполнить, описание: docs/generated/env.md
set -a; source .env; set +a   # бот читает только env, .env сам не грузит
make db-up                    # Postgres в Docker
make run                      # Most Files; Most Stickers: make run-stickers; Most Tools: make run-tools
```

Most Tools база не нужна: для него `make db-up` можно пропустить, а `.env` нужен свой: переменные — [раздел «Most Tools»](docs/generated/env.md#most-tools-cmdtoolsbot).

Локально миграции применяются при старте; отдельно можно выполнить `make migrate`. Порядок выката в Railway (сначала миграции, затем запуск) и отката описан в [операциях](docs/operations.md#старт-и-миграции). Список команд выводит `make help`. Перед push выполните проверки из абзаца `Before "done"` в [CLAUDE.md](CLAUDE.md#commands).

## Документация

- [docs/products/most-files.md](docs/products/most-files.md): Most Files — что видит пользователь. Оглавление сценариев, сами они в [docs/products/most-files/](docs/products/most-files/).
- [docs/products/most-stickers.md](docs/products/most-stickers.md): Most Stickers — сценарии, требования и решения.
- [docs/products/most-tools.md](docs/products/most-tools.md): Most Tools — что видит пользователь и решения.
- [docs/flows/README.md](docs/flows/README.md): что происходит внутри — выгрузка, OAuth, платежи, сбои. Оглавление каталога [docs/flows/](docs/flows/).
- [docs/architecture.md](docs/architecture.md): слои, пакеты, путь апдейта, состояние в памяти.
- [docs/model.md](docs/model.md): таблицы и статусы.
- [docs/security.md](docs/security.md): что храним, токены, логи.
- [docs/operations.md](docs/operations.md): CI, деплой, миграции, действия оператора.
- [docs/metrics.md](docs/metrics.md): метрики.
- [CLAUDE.md](CLAUDE.md): обязательные правила кода и архитектуры.
- [docs/code_conventions.md](docs/code_conventions.md): как пишется код, тесты.
- [docs/texts.md](docs/texts.md): пользовательские тексты.
- [docs/generated/](docs/generated/): env и команды ботов, генерирует `make docs`.
- [tests/e2e/README.md](tests/e2e/README.md): локальные сквозные сценарии.

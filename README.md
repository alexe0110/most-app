# Most

[![Deploy dev](https://github.com/alexe0110/most-app/actions/workflows/deploy-dev.yml/badge.svg)](https://github.com/alexe0110/most-app/actions/workflows/deploy-dev.yml)
[![Linters](https://github.com/alexe0110/most-app/actions/workflows/linters.yml/badge.svg)](https://github.com/alexe0110/most-app/actions/workflows/linters.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/alexe0110/most-app)](go.mod)

Серия Telegram-ботов на общем Go-ядре:

- **Most Files** (`docsbot`) хранит документы в Telegram, раскладывает их по категориям и находит. Если пользователь подключил облако, бот копирует файлы на его Google Диск или Яндекс Диск.
- **Most Stickers** (`stickerbot`) делает из картинок стикеры и мозаики из эмодзи и складывает их в паки пользователя. Подробнее в [docs/stickerbot.md](docs/stickerbot.md).

```mermaid
flowchart LR
    U(["👤 Пользователь<br/>в Telegram"])

    subgraph core["Общее ядро · internal/platform"]
        F["📄 Most Files<br/>docsbot"]
        S["🎨 Most Stickers<br/>stickerbot"]
    end

    DB[("🐘 Postgres<br/>у каждого бота свои таблицы<br/>очередь River у Most Files")]
    G["Google Диск"]
    Y["Яндекс Диск"]
    P["Стикерпаки<br/>и Stars в Telegram"]

    U <-->|"документы, поиск, inline"| F
    U <-->|"картинки → стикеры, мозаики"| S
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
make run                      # Most Files; Most Stickers: make run-stickers
```

Миграции применяются при старте. Список команд выводит `make help`. Перед push выполните шаги из раздела «Before done» в [CLAUDE.md](CLAUDE.md#commands).

## AI-разработка

Claude Code и Codex используют общие правила [CLAUDE.md](CLAUDE.md).
Конфигурация Claude Code остаётся в `.claude/`; Codex читает
[AGENTS.md](AGENTS.md), роли из `.codex/agents/` и навыки из `.agents/skills/`.

Для Codex CLI (из корня репозитория) или IDE с открытым репозиторием:

- `$most-task <номер issue> [уточнения]` — план, реализация через go-dev,
  тесты через go-qa, ревью через go-reviewer и PR после проверок.
- `$most-docs-check [файл или область]` — аудит документации без правок.
- `/subagents` в CLI — посмотреть работу сабагентов.

Нужна актуальная версия Codex; для workflow с PR — доступ к GitHub.
Модель, sandbox и подтверждения выбираются в родительской сессии.
Подробнее: [Subagents](https://developers.openai.com/codex/subagents),
[Skills](https://developers.openai.com/codex/skills).

## Документация

- [CLAUDE.md](CLAUDE.md): правила кода и архитектуры.
- [docs/product.md](docs/product.md): сценарии, экраны, кнопки.
- [docs/architecture.md](docs/architecture.md): слои, пакеты, сборка.
- [docs/flows.md](docs/flows.md): фоновые потоки, загрузка в облако, OAuth.
- [docs/model.md](docs/model.md): таблицы и статусы.
- [docs/security.md](docs/security.md): что храним, токены, логи.
- [docs/operations.md](docs/operations.md): CI, деплой, миграции, метрики.
- [docs/code_conventions.md](docs/code_conventions.md): как пишется код, тесты.
- [docs/texts.md](docs/texts.md): пользовательские тексты.
- [docs/learning.md](docs/learning.md): шпаргалка Python → Go.
- [docs/generated/](docs/generated/): схема БД, env, команды ботов, пакеты. Генерируется `make docs`.

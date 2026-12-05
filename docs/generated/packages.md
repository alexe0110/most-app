<!-- Сгенерировано make docs (cmd/docsgen) — не править руками. -->

# Пакеты

Пакеты модуля и импорты между ними, по `go list` (без тестовых пакетов). Полная справочная схема; правило 5–12 блоков относится к рукописным схемам.

```mermaid
flowchart LR
    subgraph sg_cmd["cmd"]
        p_cmd_docsbot["cmd/docsbot"]
    end
    subgraph sg_docsbot["internal/docsbot"]
        p_docsbot["docsbot"]
        p_docsbot_jobs["docsbot/jobs"]
        p_docsbot_postgres["docsbot/postgres"]
        p_docsbot_telegram["docsbot/telegram"]
        p_docsbot_telegram_converter["docsbot/telegram/converter"]
        p_docsbot_web["docsbot/web"]
    end
    subgraph sg_platform["internal/platform"]
        p_platform_config["platform/config"]
        p_platform_convert["platform/convert"]
        p_platform_db["platform/db"]
        p_platform_gdrive["platform/gdrive"]
        p_platform_jobs["platform/jobs"]
        p_platform_logging["platform/logging"]
        p_platform_oauth["platform/oauth"]
        p_platform_tg["platform/tg"]
        p_platform_yadisk["platform/yadisk"]
    end
    subgraph sg_migrations["migrations"]
        p_migrations["migrations"]
    end
    p_cmd_docsbot --> p_docsbot
    p_cmd_docsbot --> p_docsbot_jobs
    p_cmd_docsbot --> p_docsbot_postgres
    p_cmd_docsbot --> p_docsbot_telegram
    p_cmd_docsbot --> p_docsbot_web
    p_cmd_docsbot --> p_platform_config
    p_cmd_docsbot --> p_platform_convert
    p_cmd_docsbot --> p_platform_db
    p_cmd_docsbot --> p_platform_gdrive
    p_cmd_docsbot --> p_platform_jobs
    p_cmd_docsbot --> p_platform_logging
    p_cmd_docsbot --> p_platform_oauth
    p_cmd_docsbot --> p_platform_tg
    p_cmd_docsbot --> p_platform_yadisk
    p_docsbot_jobs --> p_docsbot
    p_docsbot_jobs --> p_platform_jobs
    p_docsbot_postgres --> p_docsbot
    p_docsbot_postgres --> p_platform_gdrive
    p_docsbot_postgres --> p_platform_oauth
    p_docsbot_postgres --> p_platform_tg
    p_docsbot_telegram --> p_docsbot
    p_docsbot_telegram --> p_docsbot_telegram_converter
    p_docsbot_telegram --> p_platform_gdrive
    p_docsbot_telegram --> p_platform_oauth
    p_docsbot_telegram --> p_platform_tg
    p_docsbot_telegram_converter --> p_docsbot
    p_docsbot_telegram_converter --> p_platform_convert
    p_docsbot_telegram_converter --> p_platform_tg
    p_platform_config --> p_platform_gdrive
    p_platform_db --> p_migrations
    p_platform_gdrive --> p_platform_oauth
    p_platform_yadisk --> p_platform_oauth
```

| Пакет | Назначение |
|---|---|
| `cmd/docsbot` | Main package |
| `internal/docsbot` | Package docsbot is the Most Docs domain: entities, use cases and ports. |
| `internal/docsbot/jobs` | Package jobs holds the Most Docs background workers (River). |
| `internal/docsbot/postgres` | Package postgres is the outbound adapter that persists docsbot entities. |
| `internal/docsbot/telegram` | Package telegram is the docsbot inbound adapter: it turns Telegram updates into Service calls and renders the replies back as messages and buttons. |
| `internal/docsbot/telegram/converter` | Package converter is the /convert inbound adapter of docsbot: the dialogue that turns photos into a PDF, compresses an image or edits a PDF, and the convert menu of stored documents. |
| `internal/docsbot/web` | Package web serves the public pages (home, privacy policy, terms) that Google OAuth verification requires on the production domain. |
| `internal/platform/config` | Package config loads application settings from environment variables. |
| `internal/platform/convert` | Package convert makes a PDF from images, shrinks images under a size limit and merges, trims and rotates PDFs. |
| `internal/platform/db` | Package db provides the Postgres connection pool and the goose migration runner shared by every bot in the series. |
| `internal/platform/gdrive` | Package gdrive is a minimal Google Drive client (scope drive.file) built on the REST API — no SDK. |
| `internal/platform/jobs` | Package jobs wraps the Postgres-backed River job queue shared by every bot. |
| `internal/platform/logging` | Package logging builds the application logger. |
| `internal/platform/oauth` | Package oauth runs an OAuth flow for one provider per Service (Google or Yandex, see Provider): build the consent URL (one-time state + PKCE), handle the callback, store an encrypted refresh token, and hand out authenticated HTTP clients. |
| `internal/platform/tg` | Package tg is the shared Telegram entry point for every bot: it builds the client, wires the common middleware, and runs polling or webhook mode. |
| `internal/platform/yadisk` | Package yadisk is a minimal Yandex Disk client (scope cloud_api:disk.app_folder) built on the REST API — no SDK. |
| `migrations` | Package migrations embeds the goose SQL migration files so they can be applied at startup and from integration tests without depending on the working directory. |

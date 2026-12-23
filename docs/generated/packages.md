<!-- Сгенерировано make docs (cmd/docsgen) — не править руками. -->

# Пакеты

Пакеты модуля и импорты между ними, по `go list` (без тестовых пакетов). Полная справочная схема; правило 5–12 блоков относится к рукописным схемам.

```mermaid
flowchart LR
    subgraph sg_cmd["cmd"]
        p_cmd_docsbot["cmd/docsbot"]
        p_cmd_stickerbot["cmd/stickerbot"]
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
        p_platform_admission["platform/admission"]
        p_platform_config["platform/config"]
        p_platform_convert["platform/convert"]
        p_platform_db["platform/db"]
        p_platform_feedback["platform/feedback"]
        p_platform_gdrive["platform/gdrive"]
        p_platform_jobs["platform/jobs"]
        p_platform_logging["platform/logging"]
        p_platform_oauth["platform/oauth"]
        p_platform_stars["platform/stars"]
        p_platform_stars_starstest["platform/stars/starstest"]
        p_platform_tg["platform/tg"]
        p_platform_yadisk["platform/yadisk"]
    end
    subgraph sg_migrations["migrations"]
        p_migrations["migrations"]
    end
    p_stickerbot["stickerbot"]
    p_stickerbot_imaging["stickerbot/imaging"]
    p_stickerbot_postgres["stickerbot/postgres"]
    p_stickerbot_stickerbottest["stickerbot/stickerbottest"]
    p_stickerbot_telegram["stickerbot/telegram"]
    p_cmd_docsbot --> p_docsbot
    p_cmd_docsbot --> p_docsbot_jobs
    p_cmd_docsbot --> p_docsbot_postgres
    p_cmd_docsbot --> p_docsbot_telegram
    p_cmd_docsbot --> p_docsbot_web
    p_cmd_docsbot --> p_platform_admission
    p_cmd_docsbot --> p_platform_config
    p_cmd_docsbot --> p_platform_convert
    p_cmd_docsbot --> p_platform_db
    p_cmd_docsbot --> p_platform_gdrive
    p_cmd_docsbot --> p_platform_jobs
    p_cmd_docsbot --> p_platform_logging
    p_cmd_docsbot --> p_platform_oauth
    p_cmd_docsbot --> p_platform_tg
    p_cmd_docsbot --> p_platform_yadisk
    p_cmd_docsbot --> p_migrations
    p_cmd_stickerbot --> p_platform_admission
    p_cmd_stickerbot --> p_platform_config
    p_cmd_stickerbot --> p_platform_db
    p_cmd_stickerbot --> p_platform_logging
    p_cmd_stickerbot --> p_platform_tg
    p_cmd_stickerbot --> p_stickerbot
    p_cmd_stickerbot --> p_stickerbot_imaging
    p_cmd_stickerbot --> p_stickerbot_postgres
    p_cmd_stickerbot --> p_stickerbot_telegram
    p_cmd_stickerbot --> p_migrations
    p_docsbot --> p_platform_admission
    p_docsbot_jobs --> p_docsbot
    p_docsbot_jobs --> p_platform_admission
    p_docsbot_jobs --> p_platform_jobs
    p_docsbot_postgres --> p_docsbot
    p_docsbot_postgres --> p_platform_gdrive
    p_docsbot_postgres --> p_platform_oauth
    p_docsbot_postgres --> p_platform_tg
    p_docsbot_telegram --> p_docsbot
    p_docsbot_telegram --> p_docsbot_telegram_converter
    p_docsbot_telegram --> p_platform_admission
    p_docsbot_telegram --> p_platform_feedback
    p_docsbot_telegram --> p_platform_gdrive
    p_docsbot_telegram --> p_platform_oauth
    p_docsbot_telegram --> p_platform_tg
    p_docsbot_telegram --> p_platform_yadisk
    p_docsbot_telegram_converter --> p_docsbot
    p_docsbot_telegram_converter --> p_platform_admission
    p_docsbot_telegram_converter --> p_platform_convert
    p_docsbot_telegram_converter --> p_platform_tg
    p_platform_config --> p_platform_admission
    p_platform_config --> p_platform_gdrive
    p_platform_convert --> p_platform_admission
    p_platform_feedback --> p_platform_tg
    p_platform_gdrive --> p_platform_oauth
    p_platform_stars_starstest --> p_platform_stars
    p_platform_tg --> p_platform_stars
    p_platform_yadisk --> p_platform_oauth
    p_stickerbot --> p_platform_admission
    p_stickerbot --> p_platform_stars
    p_stickerbot_imaging --> p_platform_convert
    p_stickerbot_imaging --> p_stickerbot
    p_stickerbot_postgres --> p_platform_stars
    p_stickerbot_postgres --> p_platform_tg
    p_stickerbot_postgres --> p_stickerbot
    p_stickerbot_stickerbottest --> p_platform_stars
    p_stickerbot_stickerbottest --> p_stickerbot
    p_stickerbot_telegram --> p_platform_admission
    p_stickerbot_telegram --> p_platform_convert
    p_stickerbot_telegram --> p_platform_feedback
    p_stickerbot_telegram --> p_platform_stars
    p_stickerbot_telegram --> p_platform_tg
    p_stickerbot_telegram --> p_stickerbot
    p_migrations --> p_platform_config
    p_migrations --> p_platform_db
    p_migrations --> p_platform_logging
```

| Пакет | Назначение |
|---|---|
| `cmd/docsbot` | Command docsbot runs Most Files, the Telegram bot that keeps the user's documents in Telegram and, once a cloud is connected, in their Google Drive or Yandex Disk. |
| `cmd/stickerbot` | Command stickerbot runs Most Stickers, the Telegram bot that turns pictures into stickers in the user's own packs and cuts a picture into a custom-emoji mosaic. |
| `internal/docsbot` | Package docsbot is the Most Files domain: entities (Document, categories, statuses), the use cases as Service methods and the ports in ports.go that the adapters implement. |
| `internal/docsbot/jobs` | Package jobs holds the Most Files background workers on River: upload a document to the cloud, sync its title, category or content, trash a deleted file, and the periodic sweep of stuck uploads and syncs and purge of documents left without a category. |
| `internal/docsbot/postgres` | Package postgres is the outbound adapter that persists docsbot entities. |
| `internal/docsbot/telegram` | Package telegram is the docsbot inbound adapter: it turns Telegram updates into Service calls and renders the replies back as messages and buttons. |
| `internal/docsbot/telegram/converter` | Package converter is the /convert inbound adapter of docsbot: the dialogue that turns photos into a PDF, compresses an image or edits a PDF, the convert menu of stored documents and the "О файле" metadata view with cleaning. |
| `internal/docsbot/web` | Package web serves the public pages (home, privacy policy, terms) that Google OAuth verification requires on the production domain. |
| `internal/platform/admission` | Package admission bounds expensive media work before inputs are downloaded. |
| `internal/platform/config` | Package config loads application settings from environment variables: Load reads them, applies defaults and validates them into Config. |
| `internal/platform/convert` | Package convert makes a PDF from images, shrinks images under a size limit, merges, trims and rotates PDFs, and reads and strips file metadata (Inspect, Strip). |
| `internal/platform/db` | Package db provides the Postgres connection pool, schema migrations, read-only startup checks and the intake lock shared by services in the series. |
| `internal/platform/feedback` | Package feedback is the support desk the bots share: a user writes to the team from their private chat, and the team answers by replying in the support chat. |
| `internal/platform/gdrive` | Package gdrive is a minimal Google Drive client (scope drive.file) built on the REST API — no SDK. |
| `internal/platform/jobs` | Package jobs wraps the Postgres-backed River job queue shared by every bot. |
| `internal/platform/logging` | Package logging builds the application logger: JSON slog to stdout at the configured level. |
| `internal/platform/oauth` | Package oauth runs an OAuth flow for one provider per Service (Google or Yandex, see Provider): build the consent URL (one-time state + PKCE), handle the callback, store an encrypted refresh token, hand out authenticated HTTP clients and revoke access. |
| `internal/platform/stars` | Package stars is the Telegram Stars payment protocol the bots share, with no I/O: the one currency, versioned order references (OrderRef) that bind an invoice to a bot, a product, a payer and an expiry, the checks before a charge (Catalog.Check), and the facts of a charge with what they mean (Charge, Classify, Subscription). |
| `internal/platform/stars/starstest` | Package starstest holds fixtures of the Stars payment protocol over the SDK models, for the tests of the transport (platform/tg) and of every bot that takes Stars: duplicate update, stale offer, two bots with independent ids, late refund, recurring renewal, cancellation with remaining access, old product, partial page and uncertain response. |
| `internal/platform/tg` | Package tg is the shared Telegram entry point for every bot: it builds the client, wires the common middleware, and runs polling or webhook mode. |
| `internal/platform/yadisk` | Package yadisk is a minimal Yandex Disk client (scope cloud_api:disk.app_folder) built on the REST API — no SDK. |
| `internal/stickerbot` | Package stickerbot is the domain of Most Stickers: it turns a user's images into stickers in their own sticker packs and into custom-emoji mosaics, and sells Pro for Telegram Stars. |
| `internal/stickerbot/imaging` | Package imaging is the stickerbot.Converter: it makes stickers and mosaic tiles with the shared image code of platform/convert, which caps how many images are decoded at once across the process. |
| `internal/stickerbot/postgres` | Package postgres is the outbound adapter that persists stickerbot users, packs, settings and payments in the bot's own schema, stickers. |
| `internal/stickerbot/stickerbottest` | Package stickerbottest holds in-memory fakes of the stickerbot ports, shared by the tests of the domain and of its adapters. |
| `internal/stickerbot/telegram` | Package telegram is the Telegram adapter of Most Stickers: the inbound handlers that turn updates into stickerbot.Service calls, and the outbound adapters (Files, Sets, Payments) over the Bot API. |
| `migrations` | Package migrations embeds each bot's SQL migrations and defines the schema ownership for startup and the standalone migration command. |

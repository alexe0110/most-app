<!-- Сгенерировано make docs (cmd/docsgen) — не править руками. -->

# Переменные окружения

Что читает `config.Load` (`internal/platform/config/config.go`). Значения по умолчанию не выводятся — только есть ли они.

| Переменная | Обязательна | По умолчанию | Описание |
|---|---|---|---|
| `APP_ENV` | нет | есть | dev \| prod |
| `DATABASE_URL` | да | есть | Postgres DSN |
| `DRIVE_ROOT_FOLDER` | нет | есть | Drive root folder name, default gdrive.DefaultRootFolder |
| `FEEDBACK_CHAT_ID` | нет | — | FeedbackChatID is the chat that receives user feedback and where replies are written: a private chat or a group. Zero disables feedback. |
| `GOOGLE_CLIENT_ID` | да | — | required |
| `GOOGLE_CLIENT_SECRET` | да | — | required |
| `LOG_LEVEL` | нет | есть | debug \| info \| warn \| error |
| `PORT` | нет | есть | listen address, e.g. ":8080" |
| `PUBLIC_URL` | в prod | — | PublicURL is the base for the webhook and the OAuth callback. Defaults to http://localhost:8080 in dev; required in prod. |
| `TELEGRAM_BOT_USERNAME` | нет | — | bot @username, for the post-OAuth redirect |
| `TELEGRAM_MODE` | нет | есть | polling \| webhook |
| `TELEGRAM_TOKEN` | да | — | bot API token, required |
| `TELEGRAM_WEBHOOK_SECRET` | при TELEGRAM_MODE=webhook | — | X-Telegram-Bot-Api-Secret-Token, required in webhook mode |
| `TOKEN_ENC_KEY` | да | — | base64-encoded 32-byte key, required |
| `YANDEX_CLIENT_ID` | парой (оба или ни одного) | — | Yandex OAuth: both empty turns Yandex Disk off, see YandexEnabled. |
| `YANDEX_CLIENT_SECRET` | парой (оба или ни одного) | — | — |

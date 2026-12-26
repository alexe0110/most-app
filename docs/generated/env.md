<!-- Сгенерировано make docs (cmd/docsgen) — не править руками. -->

# Переменные окружения

Что читают функции `Load*` пакета `internal/platform/config`; у каждого бота свой сервис и своё окружение. Значения по умолчанию не выводятся — только есть ли они.

## Most Files (`cmd/docsbot`)

Функция `config.Load`.

| Переменная | Обязательна | По умолчанию | Описание |
|---|---|---|---|
| `APP_ENV` | нет | есть | dev \| prod |
| `CLOUD_WORKERS` | нет | есть | cloud jobs (drive_upload) this process works at once |
| `CLOUD_WORKERS_PER_OWNER` | нет | есть | cloud jobs of one user running at once across all processes |
| `CUSTOM_EMOJI` | нет | есть | custom emoji in texts and on buttons; false shows ordinary emoji instead |
| `DATABASE_URL` | да | есть | Postgres DSN |
| `DRIVE_ROOT_FOLDER` | нет | есть | Drive root folder name |
| `FEEDBACK_CHAT_ID` | нет | — | FeedbackChatID is the chat that receives user feedback and where replies are written: a private chat or a group. Zero disables feedback. |
| `GOOGLE_CLIENT_ID` | да | — | required |
| `GOOGLE_CLIENT_SECRET` | да | — | required |
| `INTAKE_GUARD` | нет | есть | off \| advisory: one replica at a time takes Telegram updates, under a PostgreSQL advisory lock |
| `LOG_LEVEL` | нет | есть | debug \| info \| warn \| error |
| `MEDIA_SLOTS` | нет | есть | heavy media operations per process |
| `MIGRATE_ON_START` | нет | есть | apply schema migrations at runtime startup |
| `PORT` | нет | есть | listen address, ":" + PORT |
| `PROCESS_ROLE` | нет | есть | all \| worker: worker runs only the cloud queue and health probes, without Telegram intake or web pages |
| `PUBLIC_URL` | в prod | — | PublicURL is the base for the webhook and the OAuth callback. |
| `TELEGRAM_BOT_USERNAME` | нет | — | bot username, optional: checked against getMe at startup, empty takes getMe's |
| `TELEGRAM_MODE` | нет | есть | polling \| webhook |
| `TELEGRAM_TOKEN` | да | — | bot API token, required |
| `TELEGRAM_WEBHOOK_SECRET` | при TELEGRAM_MODE=webhook | — | X-Telegram-Bot-Api-Secret-Token, required in webhook mode |
| `TOKEN_ENC_KEY` | да | — | base64-encoded 32-byte key, required |
| `TOOLS_BOT_USERNAME` | нет | — | ToolsBotUsername is the Most Tools of this environment that Most Files offers for one-off work, without the @; empty turns every offer off. Set by hand in each environment: nothing derives it or tells a dev bot from a prod one. |
| `YANDEX_CLIENT_ID` | парой (оба или ни одного) | — | Yandex OAuth: both empty turns Yandex Disk off, see YandexEnabled. |
| `YANDEX_CLIENT_SECRET` | парой (оба или ни одного) | — | — |

## Most Stickers (`cmd/stickerbot`)

Функция `config.LoadStickers`.

| Переменная | Обязательна | По умолчанию | Описание |
|---|---|---|---|
| `APP_ENV` | нет | есть | dev \| prod |
| `DATABASE_URL` | да | есть | Postgres DSN |
| `FEEDBACK_CHAT_ID` | нет | — | FeedbackChatID is the support chat of /feedback and /paysupport, where staff replies are written: a private chat or a group. Zero turns sending requests off. |
| `INTAKE_GUARD` | нет | есть | off \| advisory: one replica at a time takes Telegram updates, under a PostgreSQL advisory lock |
| `LOG_LEVEL` | нет | есть | debug \| info \| warn \| error |
| `MEDIA_SLOTS` | нет | есть | heavy media operations per process |
| `MIGRATE_ON_START` | нет | есть | apply schema migrations at runtime startup |
| `PORT` | нет | есть | listen address, ":" + PORT |
| `PUBLIC_URL` | при TELEGRAM_MODE=webhook | — | PublicURL is the base for the webhook. |
| `STICKER_ADMIN_TG_ID` | нет | — | AdminTgID is the Telegram user who may refund payments; zero: nobody. |
| `STICKER_MOSAIC_MESSAGE` | нет | есть | MosaicMessage also sends a finished mosaic as a message of custom emoji, unless false. Telegram takes them only while the bot's owner has Telegram Premium; otherwise the user gets the pack and is told how to use it. |
| `STICKER_MOSAIC_SALES` | нет | — | MosaicSales sells mosaics by the piece, only if true. |
| `STICKER_SUPPORT` | да | — | Support is the non-personal fallback support contact, an email or a support channel, never a staff member's account: shown when the support chat is not set or a request could not reach it. The code cannot check it. |
| `TELEGRAM_BOT_USERNAME` | нет | — | TelegramBotUsername is the bot username, optional: startup checks it against getMe and takes getMe's when empty. It ends every sticker set name ("..._by_<bot>"). |
| `TELEGRAM_MODE` | нет | есть | polling \| webhook |
| `TELEGRAM_TOKEN` | да | — | bot API token, required |
| `TELEGRAM_WEBHOOK_SECRET` | при TELEGRAM_MODE=webhook | — | required in webhook mode |

## Most Tools (`cmd/toolsbot`)

Функция `config.LoadTools`.

| Переменная | Обязательна | По умолчанию | Описание |
|---|---|---|---|
| `APP_ENV` | да | — | dev \| prod: each environment is a Telegram bot of its own |
| `CUSTOM_EMOJI` | нет | есть | custom emoji in texts and on buttons; false shows ordinary emoji instead |
| `FILES_BOT_USERNAME` | нет | — | FilesBotUsername is the Most Files of this environment that a result can be taken to, without the @; empty hides the button. Set by hand in each environment: nothing derives it or tells a dev bot from a prod one. |
| `LOG_LEVEL` | нет | есть | debug \| info \| warn \| error |
| `MEDIA_SLOTS` | нет | есть | heavy media operations per process |
| `PORT` | нет | есть | listen address, ":" + PORT |
| `PUBLIC_URL` | при TELEGRAM_MODE=webhook | — | PublicURL is the base for the webhook. |
| `TELEGRAM_BOT_USERNAME` | да | — | TelegramBotUsername is the username of this environment's bot, required: startup refuses a token that belongs to another bot. It is never taken from getMe, or a swapped token would pass unnoticed. |
| `TELEGRAM_MODE` | нет | есть | polling \| webhook |
| `TELEGRAM_TOKEN` | да | — | bot API token, required |
| `TELEGRAM_WEBHOOK_SECRET` | при TELEGRAM_MODE=webhook | — | required in webhook mode |
| `TOOLS_OPERATIONS` | нет | — | Operations is the comma-separated allowlist of file operations; empty turns all of them off. The bot itself knows their names and checks them at startup. |
| `TOOLS_SUPPORT` | да | — | Support is the non-personal support contact, an email or a support channel, never a staff member's account: /support shows it. The code cannot check it. |

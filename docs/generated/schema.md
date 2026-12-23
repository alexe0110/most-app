<!-- Сгенерировано make docs (cmd/docsgen) — не править руками. -->

# Схема базы данных

Таблицы и колонки после всех миграций бота (секции `-- +goose Up`): у каждого бота свой набор миграций и своя таблица версий goose. Полная справочная схема; правило 5–12 блоков относится к рукописным схемам.
Таблицы очереди River создаются её собственными миграциями и здесь не показаны.

## Most Files

Миграции `migrations/docsbot/`.

```mermaid
erDiagram
    documents ||--o| document_reminders : "document_id"
    status_messages |o--o{ documents : "status_message_id"
    users |o--o{ events : "user_id"
    users ||--o{ document_reminders : "user_id"
    users ||--o{ documents : "user_id"
    users ||--o{ drive_folders : "user_id"
    users ||--o{ feedback_messages : "user_id"
    users ||--o{ integrations : "user_id"
    users ||--o{ oauth_states : "user_id"
    users ||--o{ status_messages : "user_id"
    users ||--o| docs_settings : "user_id"
    docs_settings {
        uuid user_id PK, FK
        boolean inline_enabled
        timestamptz updated_at
        text storage_provider
        timestamptz reconnect_prompt_at
    }
    document_reminders {
        uuid document_id PK, FK
        uuid user_id FK
        date expires_on
        int lead_days
        timestamptz remind_at
        bigint version
        timestamptz sent_at
        timestamptz created_at
        timestamptz updated_at
    }
    documents {
        uuid id PK
        uuid user_id FK, UK
        text status
        text category
        text title
        text tg_file_id
        text tg_file_unique_id UK
        text remote_id
        timestamptz created_at
        timestamptz updated_at
        text kind
        text backup_status
        uuid status_message_id FK
        bigint file_size
        text mime_type
        text media_group_id
        text sync_status
        text sync_reason
        integer meta_version
        boolean content_dirty
        integer page_count
        integer image_width
        integer image_height
        text backup_reason
        text backup_provider
        text backup_account
    }
    drive_folders {
        uuid user_id PK, FK
        text category PK
        text drive_folder_id
        timestamptz created_at
        text provider PK
        text account_key
    }
    events {
        uuid id PK
        uuid user_id FK
        text bot
        text name
        jsonb props
        timestamptz created_at
    }
    feedback_messages {
        uuid id PK
        uuid feedback_id
        uuid user_id FK
        bigint chat_id UK
        bigint chat_message_id UK
        timestamptz created_at
    }
    integrations {
        uuid id PK
        uuid user_id FK, UK
        text bot UK
        text provider UK
        bytea refresh_token_enc
        text status
        timestamptz created_at
        timestamptz updated_at
        text account_key
        bigint generation
    }
    oauth_states {
        text state PK
        uuid user_id FK
        text bot
        text verifier
        timestamptz expires_at
        timestamptz created_at
        text provider
    }
    status_messages {
        uuid id PK
        uuid user_id FK
        bigint chat_id
        bigint message_id
        timestamptz created_at
        timestamptz closed_at
        text kind
        timestamptz last_edit_at
    }
    users {
        uuid id PK
        bigint tg_user_id UK
        text lang
        timestamptz created_at
        timestamptz deleted_at
        text source
        timestamptz first_start_at
    }
```

### Колонки

| Таблица | Колонка | Тип | Null | Ключ |
|---|---|---|---|---|
| docs_settings | user_id | uuid | нет | PK, FK → users |
| docs_settings | inline_enabled | boolean | нет | — |
| docs_settings | updated_at | timestamptz | нет | — |
| docs_settings | storage_provider | text | да | — |
| docs_settings | reconnect_prompt_at | timestamptz | да | — |
| document_reminders | document_id | uuid | нет | PK, FK → documents |
| document_reminders | user_id | uuid | нет | FK → users |
| document_reminders | expires_on | date | нет | — |
| document_reminders | lead_days | int | нет | — |
| document_reminders | remind_at | timestamptz | нет | — |
| document_reminders | version | bigint | нет | — |
| document_reminders | sent_at | timestamptz | да | — |
| document_reminders | created_at | timestamptz | нет | — |
| document_reminders | updated_at | timestamptz | нет | — |
| documents | id | uuid | нет | PK |
| documents | user_id | uuid | нет | FK → users, UK |
| documents | status | text | нет | — |
| documents | category | text | нет | — |
| documents | title | text | нет | — |
| documents | tg_file_id | text | нет | — |
| documents | tg_file_unique_id | text | нет | UK |
| documents | remote_id | text | да | — |
| documents | created_at | timestamptz | нет | — |
| documents | updated_at | timestamptz | нет | — |
| documents | kind | text | нет | — |
| documents | backup_status | text | нет | — |
| documents | status_message_id | uuid | да | FK → status_messages |
| documents | file_size | bigint | да | — |
| documents | mime_type | text | да | — |
| documents | media_group_id | text | да | — |
| documents | sync_status | text | нет | — |
| documents | sync_reason | text | да | — |
| documents | meta_version | integer | нет | — |
| documents | content_dirty | boolean | нет | — |
| documents | page_count | integer | да | — |
| documents | image_width | integer | да | — |
| documents | image_height | integer | да | — |
| documents | backup_reason | text | да | — |
| documents | backup_provider | text | да | — |
| documents | backup_account | text | да | — |
| drive_folders | user_id | uuid | нет | PK, FK → users |
| drive_folders | category | text | нет | PK |
| drive_folders | drive_folder_id | text | нет | — |
| drive_folders | created_at | timestamptz | нет | — |
| drive_folders | provider | text | нет | PK |
| drive_folders | account_key | text | да | — |
| events | id | uuid | нет | PK |
| events | user_id | uuid | да | FK → users |
| events | bot | text | нет | — |
| events | name | text | нет | — |
| events | props | jsonb | нет | — |
| events | created_at | timestamptz | нет | — |
| feedback_messages | id | uuid | нет | PK |
| feedback_messages | feedback_id | uuid | нет | — |
| feedback_messages | user_id | uuid | нет | FK → users |
| feedback_messages | chat_id | bigint | нет | UK |
| feedback_messages | chat_message_id | bigint | нет | UK |
| feedback_messages | created_at | timestamptz | нет | — |
| integrations | id | uuid | нет | PK |
| integrations | user_id | uuid | нет | FK → users, UK |
| integrations | bot | text | нет | UK |
| integrations | provider | text | нет | UK |
| integrations | refresh_token_enc | bytea | да | — |
| integrations | status | text | нет | — |
| integrations | created_at | timestamptz | нет | — |
| integrations | updated_at | timestamptz | нет | — |
| integrations | account_key | text | да | — |
| integrations | generation | bigint | нет | — |
| oauth_states | state | text | нет | PK |
| oauth_states | user_id | uuid | нет | FK → users |
| oauth_states | bot | text | нет | — |
| oauth_states | verifier | text | нет | — |
| oauth_states | expires_at | timestamptz | нет | — |
| oauth_states | created_at | timestamptz | нет | — |
| oauth_states | provider | text | нет | — |
| status_messages | id | uuid | нет | PK |
| status_messages | user_id | uuid | нет | FK → users |
| status_messages | chat_id | bigint | нет | — |
| status_messages | message_id | bigint | нет | — |
| status_messages | created_at | timestamptz | нет | — |
| status_messages | closed_at | timestamptz | да | — |
| status_messages | kind | text | нет | — |
| status_messages | last_edit_at | timestamptz | да | — |
| users | id | uuid | нет | PK |
| users | tg_user_id | bigint | нет | UK |
| users | lang | text | нет | — |
| users | created_at | timestamptz | нет | — |
| users | deleted_at | timestamptz | да | — |
| users | source | text | да | — |
| users | first_start_at | timestamptz | да | — |

### Составные ключи

- `documents`: UNIQUE (user_id, tg_file_unique_id)
- `drive_folders`: PK (user_id, provider, category)
- `feedback_messages`: UNIQUE (chat_id, chat_message_id)
- `integrations`: UNIQUE (user_id, bot, provider)

## Most Stickers

Миграции `migrations/stickerbot/`.

```mermaid
erDiagram
    stickers_packs |o--o| stickers_mosaic_uses : "pack_id"
    stickers_payments |o--o{ stickers_mosaic_uses : "payment_id"
    stickers_users |o--o{ stickers_events : "user_id"
    stickers_users |o--o{ stickers_payments : "user_id"
    stickers_users ||--o{ stickers_feedback_messages : "user_id"
    stickers_users ||--o{ stickers_mosaic_uses : "user_id"
    stickers_users ||--o{ stickers_packs : "user_id"
    stickers_users ||--o| stickers_settings : "user_id"
    stickers_events {
        uuid id PK
        uuid user_id FK
        text name
        jsonb props
        timestamptz created_at
    }
    stickers_feedback_messages {
        uuid id PK
        uuid feedback_id
        uuid user_id FK
        bigint chat_id UK
        bigint chat_message_id UK
        timestamptz created_at
    }
    stickers_mosaic_uses {
        uuid id PK
        uuid user_id FK
        text source
        uuid payment_id FK
        text status
        text set_name UK
        text title
        integer cols
        integer rows
        uuid pack_id FK, UK
        timestamptz created_at
        timestamptz settled_at
    }
    stickers_packs {
        uuid id PK
        uuid user_id FK
        text kind
        text name UK
        text title
        integer count
        integer cols
        integer rows
        boolean current
        timestamptz created_at
        timestamptz deleted_at
    }
    stickers_payments {
        uuid id PK
        uuid user_id FK
        bigint tg_user_id
        text charge_id UK
        text payload
        bigint amount
        timestamptz created_at
        timestamptz refunded_at
        text product
        timestamptz period_start
        timestamptz period_end
        text issue
        integer units
    }
    stickers_settings {
        uuid user_id PK, FK
        timestamptz pro_until
        text next_title
        timestamptz updated_at
    }
    stickers_users {
        uuid id PK
        bigint tg_user_id UK
        text lang
        timestamptz created_at
    }
```

### Колонки

| Таблица | Колонка | Тип | Null | Ключ |
|---|---|---|---|---|
| stickers.events | id | uuid | нет | PK |
| stickers.events | user_id | uuid | да | FK → stickers.users |
| stickers.events | name | text | нет | — |
| stickers.events | props | jsonb | нет | — |
| stickers.events | created_at | timestamptz | нет | — |
| stickers.feedback_messages | id | uuid | нет | PK |
| stickers.feedback_messages | feedback_id | uuid | нет | — |
| stickers.feedback_messages | user_id | uuid | нет | FK → stickers.users |
| stickers.feedback_messages | chat_id | bigint | нет | UK |
| stickers.feedback_messages | chat_message_id | bigint | нет | UK |
| stickers.feedback_messages | created_at | timestamptz | нет | — |
| stickers.mosaic_uses | id | uuid | нет | PK |
| stickers.mosaic_uses | user_id | uuid | нет | FK → stickers.users |
| stickers.mosaic_uses | source | text | нет | — |
| stickers.mosaic_uses | payment_id | uuid | да | FK → stickers.payments |
| stickers.mosaic_uses | status | text | нет | — |
| stickers.mosaic_uses | set_name | text | нет | UK |
| stickers.mosaic_uses | title | text | нет | — |
| stickers.mosaic_uses | cols | integer | нет | — |
| stickers.mosaic_uses | rows | integer | нет | — |
| stickers.mosaic_uses | pack_id | uuid | да | FK → stickers.packs, UK |
| stickers.mosaic_uses | created_at | timestamptz | нет | — |
| stickers.mosaic_uses | settled_at | timestamptz | да | — |
| stickers.packs | id | uuid | нет | PK |
| stickers.packs | user_id | uuid | нет | FK → stickers.users |
| stickers.packs | kind | text | нет | — |
| stickers.packs | name | text | нет | UK |
| stickers.packs | title | text | нет | — |
| stickers.packs | count | integer | нет | — |
| stickers.packs | cols | integer | нет | — |
| stickers.packs | rows | integer | нет | — |
| stickers.packs | current | boolean | нет | — |
| stickers.packs | created_at | timestamptz | нет | — |
| stickers.packs | deleted_at | timestamptz | да | — |
| stickers.payments | id | uuid | нет | PK |
| stickers.payments | user_id | uuid | да | FK → stickers.users |
| stickers.payments | tg_user_id | bigint | нет | — |
| stickers.payments | charge_id | text | нет | UK |
| stickers.payments | payload | text | нет | — |
| stickers.payments | amount | bigint | нет | — |
| stickers.payments | created_at | timestamptz | нет | — |
| stickers.payments | refunded_at | timestamptz | да | — |
| stickers.payments | product | text | да | — |
| stickers.payments | period_start | timestamptz | да | — |
| stickers.payments | period_end | timestamptz | да | — |
| stickers.payments | issue | text | да | — |
| stickers.payments | units | integer | да | — |
| stickers.settings | user_id | uuid | нет | PK, FK → stickers.users |
| stickers.settings | pro_until | timestamptz | да | — |
| stickers.settings | next_title | text | да | — |
| stickers.settings | updated_at | timestamptz | нет | — |
| stickers.users | id | uuid | нет | PK |
| stickers.users | tg_user_id | bigint | нет | UK |
| stickers.users | lang | text | нет | — |
| stickers.users | created_at | timestamptz | нет | — |

### Составные ключи

- `stickers.feedback_messages`: UNIQUE (chat_id, chat_message_id)

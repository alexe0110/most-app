# Модель данных

Что хранится в Postgres, кто владеет таблицей и как меняются статусы документа и подключения облака.
Читать перед миграцией, новым запросом в `postgres/queries/` или изменением статусов. Полная схема (колонки, типы, ключи, ER) — [generated/schema.md](generated/schema.md); потоки, которые двигают статусы, — [flows.md](flows.md).

```mermaid
flowchart LR
    U["users"]
    I["integrations"]
    OS["oauth_states"]
    E["events"]
    FM["feedback_messages"]
    D["documents"]
    SM["status_messages"]
    DF["drive_folders"]
    DS["docs_settings"]
    U --> I
    U --> OS
    U --> E
    U --> FM
    U --> D
    U --> SM
    U --> DF
    U --> DS
    SM --> D
```

## Таблицы

Все ссылки на `users` — `on delete cascade`: удаление пользователя насовсем уносит его данные. Таблицы River создаёт её собственная миграция.

| Таблица | Смысл | Владелец |
|---|---|---|
| `users` | Пользователь Most: один Telegram-аккаунт — один пользователь на все боты. `deleted_at` — мягкое удаление; `source` — метка из ссылки первого `/start`; `first_start_at` — время первого `/start` | platform (порт `tg.Users`, реализация — `postgres.Users`) |
| `integrations` | Подключение облака к боту: `(user_id, bot, provider)`, зашифрованный refresh token, статус | platform (`platform/oauth`, хранилище — `postgres.OAuthStore`) |
| `oauth_states` | Одноразовый `state` + PKCE verifier, привязан к пользователю, боту и провайдеру; живёт 10 мин | platform (`platform/oauth`) |
| `events` | Продуктовые события для метрик; `bot` — какой бот; в `props` только перечислимые значения | platform (общая для ботов), пишет `postgres.Events` |
| `feedback_messages` | Связь «сообщение в чате обратной связи → пользователь»; `feedback_id` объединяет шапку и копии одного обращения. Текст не хранится | platform (общая для ботов), пишет `postgres.Feedback` |
| `documents` | Документ: файл в Telegram (`tg_file_id`), категория, название, статусы выгрузки и синхронизации, копия в облаке | docs |
| `status_messages` | Сообщение со статусом загрузки (одного документа или пачки); `closed_at` — больше не принимает документы | docs |
| `drive_folders` | Кеш id папок категорий в облаке, ключ `(user_id, provider, category)` | docs (`postgres.FolderCache`) |
| `docs_settings` | Настройки пользователя в боте: inline-режим, выбранное облако `storage_provider` | docs |

## Статусы документа

### `documents.status`

| Из → в | Когда | Где в коде |
|---|---|---|
| — → `pending` | Пришёл файл | `Service.Receive` → `InsertDocument` |
| `pending` → `saved` | Выбрана категория | `SaveChosen` → `SaveDocumentCategory` (`postgres/documents_sync.go`) |
| `pending` → удалён | Не сохранён за 24 ч; альбом отменён | задача `purge_pending` → `DeleteStalePending`; `Service.DiscardAlbum` |
| `saved` → удалён | Удаление документа; удаление данных пользователя | `Service.Delete` → `DeleteDocument`; `DeleteUserData` |

Повторный файл с тем же `tg_file_unique_id` строку не создаёт (`on conflict do nothing`). Из двух одновременных нажатий категории сохраняет только одно: `SaveDocumentCategory` обновляет лишь `pending`.

### `documents.backup_status`

```mermaid
stateDiagram-v2
    [*] --> none
    none --> pending: SaveChosen, ClaimTransferable
    none --> too_large: SaveChosen, размер больше 20 МБ
    pending --> uploading: MarkUploading
    uploading --> backed_up: MarkBackedUp
    uploading --> too_large: SetBackupStatus при скачивании
    uploading --> failed: FailBackup
    pending --> failed: FailBackup, подметальщик 24 ч
    failed --> pending: ClaimFailed, ClaimAllFailed, ClaimTransferable
    backed_up --> pending: ClaimFailed, если sync missing
    pending --> none: ResetPendingUploads, нет облака
    uploading --> none: ResetPendingUploads, нет облака
```

- `failed` переходит в `pending`, а не сразу в `uploading`: повтор ставит новую задачу, `uploading` выставляет уже воркер.
- `backup_reason`: `quota`, `revoked`, `unavailable` — только у `failed`; очищается при любом другом переходе.
- «Загрузить заново» для пропавшего файла (`backed_up` + `missing`) обнуляет `remote_id` и `backup_provider`, `sync_status` → `ok`: загрузка идёт с нуля, возможно в другое облако.
- Без облака или после отключения во время загрузки `Backup` сам возвращает документ в `none` (`SetBackupStatus`).
- В каталоге «ещё не в облаке» — `saved`, кроме `backed_up` и `too_large`.
- `MarkUploading`, `FailBackup`, `SetBackupStatus`, `MarkBackedUp` не проверяют текущий статус: это корректно только при одном воркере очереди `drive_upload`.

### `documents.sync_status`

Имеет смысл только для `backed_up`.

```mermaid
stateDiagram-v2
    [*] --> ok
    ok --> pending: SetTitle, SetCategory, ReplaceContent
    pending --> ok: MarkSynced
    pending --> failed: SetSyncStatus
    pending --> missing: файл пропал при sync
    failed --> pending: RetrySync или новая правка
    ok --> missing: TransitionSyncStatus при открытии карточки
    missing --> ok: TransitionSyncStatus или ClaimFailed
```

- Правка ставит `pending` только документу, загруженному в активное облако, и не трогает `missing`. `MarkBackedUp` тоже ставит `pending`, если `meta_version` сдвинулся во время загрузки.
- `sync_reason`: `revoked` или пусто.
- `MarkSynced` срабатывает, только если `meta_version` не изменился и статус ещё `pending`; иначе воркер сохраняет новый `remote_id` (`SetRemoteID`) и ставит синхронизацию снова.
- Открытие карточки проверяет файл не чаще раза в минуту на документ, с таймаутом 3 с; `TransitionSyncStatus` не перетирает свежую правку и другой `remote_id`.
- `content_dirty` — содержимое заменено, облаку нужна новая версия; сбрасывается в `MarkSynced`.

### `integrations.status`

| Из → в | Когда | Где в коде |
|---|---|---|
| — → `active` | Подключение облака (OAuth callback) | `oauth.Service.Callback` → `SaveIntegration` (`UpsertIntegration`) |
| `active` → `revoked` | Провайдер вернул `invalid_grant`; удаление данных пользователя | `platform/oauth/client.go`; `RevokeBestEffort` → `UpdateIntegrationStatus` |
| `active` → `disconnected` | Пользователь отключил облако; второе облако при активном первом | `Service.Disconnect`, `Service.OnStorageConnected` → `DisconnectBestEffort` |
| `revoked` / `disconnected` → `active` | Повторное подключение | `oauth.Service.Callback` → `SaveIntegration` |

- `revoked` — доступ отозван у провайдера (или при удалении данных); выбор облака сохраняется, пользователя просят подключить заново.
- `disconnected` — пользователь отключил облако сам, или второе облако отклонено при активном первом; в той же транзакции снимается `docs_settings.storage_provider`, если он указывал на это облако. Выгрузки тихо остаются в Telegram.
- Новое подключение перезаписывает токен и статус (`UpsertIntegration`) и делает облако выбранным, если другое не активно (`SetStorageProvider`).

## Необязательные поля

`null` значит «неизвестно» или «нет»:
- `documents`: `remote_id` и `backup_provider` (заданы вместе, CHECK), `status_message_id` (`on delete set null`), `file_size`, `mime_type`, `media_group_id`, `page_count`, `image_width`, `image_height`, `backup_reason`, `sync_reason`.
- `users`: `deleted_at`, `source`, `first_start_at` (последние два очищаются при удалении данных).
- `events.user_id` — пуст только у анонимного `data_deleted`.
- `integrations.refresh_token_enc`, `status_messages.closed_at`, `docs_settings.storage_provider` (нет выбранного облака).

## Хранение и очистка

| Что | Срок | Кто удаляет |
|---|---|---|
| Документы без категории | 24 ч с создания | `purge_pending` (каждый час) |
| Закрытые статус-сообщения | 24 ч после закрытия; с `failed`-документами остаются | `purge_pending` |
| `events`, `feedback_messages` | 180 дней | `purge_users` (раз в сутки) |
| Мягко удалённые пользователи | до ближайшего `purge_users` | `purge_users`, данные — каскадом |
| `oauth_states` | 10 мин (`expires_at`); использованный удаляется сразу | callback (`TakeOAuthState`), `purge_oauth_states` (раз в сутки) |
| Данные пользователя | по его запросу | `DeleteUserData` — одна транзакция |

## Инварианты

- Запросы к данным пользователя фильтруют по `user_id`; без него — только глобальные очистки и подметальщик (`StuckUploads`, `StuckSyncs`, `DeleteStalePending`, `DeleteClosedStatusMessages`) и поиск автора обратной связи по сообщению в чате.
- `(user_id, tg_file_unique_id)` уникален в `documents`; `(user_id, bot, provider)` — в `integrations`.
- `remote_id is null` ⇔ `backup_provider is null` (CHECK).
- `backup_provider`, `docs_settings.storage_provider` — только `google` или `yandex` (CHECK); значения совпадают с `docsbot.ProviderGoogle`/`ProviderYandex`.
- `meta_version` растёт при каждой правке названия, категории и содержимого.
- Строка и её задача (`upload_document`, `storage_sync`, `storage_trash`) пишутся одной транзакцией.
- Refresh token хранится только зашифрованным (AES-256-GCM).

## Где в коде

- Миграции: `migrations/*.sql`; запросы: `internal/docsbot/postgres/queries/*.sql` (`documents.sql`, `status_messages.sql`, `docs_settings.sql`, `integrations.sql`).
- Статусы в домене: `internal/docsbot/document.go` (`Status`, `BackupStatus`, `BackupReason`, `SyncStatus`); статусы интеграций: `internal/platform/oauth/oauth.go`.
- Адаптеры: `internal/docsbot/postgres/documents_backup.go`, `documents_sync.go`, `settings.go` (`DeleteUserData`), `oauth.go` (`SaveIntegration`, `UpdateIntegrationStatus`).
- Очистки: `internal/docsbot/jobs/purge_pending.go`, `internal/platform/jobs/purge.go`, `purge_oauth.go`.

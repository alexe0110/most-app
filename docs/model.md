# Модель данных

Что хранится в Postgres, кто владеет таблицей и как меняются статусы документа и подключения облака.
Читать перед миграцией, новым запросом в `postgres/queries/` или изменением статусов. Таблицы и колонки — `internal/<bot>/postgres/models.go` (пишет `make sqlc`), типы, ключи и `null` — миграции `migrations/<bot>/`; потоки, которые двигают статусы, — [flows/README.md](flows/README.md).

## Таблицы

Каждый бот владеет своими данными ([миграции](operations.md#старт-и-миграции)). Most Files и общие таблицы платформы живут в схеме `public`, Most Stickers — в своей схеме `stickers`. Между схемами нет ссылок; общий для серии ключ — `tg_user_id`. Таблицы River создаёт её собственная миграция.

### Most Files и платформа (`public`)

Все ссылки на `users` — `on delete cascade`: удаление пользователя насовсем уносит его данные.

| Таблица | Смысл | Владелец |
|---|---|---|
| `users` | Пользователь Most Files: один Telegram-аккаунт — один пользователь. `deleted_at` — мягкое удаление; `source` — метка из ссылки первого `/start`; `first_start_at` — время первого `/start` | platform (порт `tg.Users`, реализация — `postgres.Users`) |
| `integrations` | Подключение облака к боту: `(user_id, bot, provider)`, зашифрованный refresh token, статус, ключ аккаунта, поколение | platform (`platform/oauth`, хранилище — `postgres.OAuthStore`) |
| `oauth_states` | Попытка OAuth: SHA-256 одноразового state, PKCE verifier до обмена и внутренний идентификатор до финализации; привязка к пользователю, боту и провайдеру | platform (`platform/oauth`) |
| `events` | Продуктовые события для метрик ([словарь](metrics.md#события-most-files)); `bot` — какой бот; в `props` только перечислимые значения | platform (общая для ботов), пишет `postgres.Events` |
| `feedback_messages` | Связь «сообщение в чате обратной связи → пользователь»; `feedback_id` объединяет шапку и копии одного обращения. Текст не хранится | platform (общая для ботов), пишет `postgres.Feedback` |
| `documents` | Документ: файл в Telegram (`tg_file_id`), категория, название, статусы выгрузки и синхронизации, копия в облаке | docs |
| `document_reminders` | Срок документа и одно напоминание о нём: дата срока, вариант (`lead_days`: 30, 7, 1 или 0 дней до срока), момент `remind_at`, номер версии `version`, `sent_at` — когда напоминание пришло или закрылось. Строка живёт вместе с документом (`on delete cascade`) | docs (`postgres.Reminders`) |
| `status_messages` | Сообщение со статусом загрузки (одного документа или пачки); `closed_at` — больше не принимает документы. Время последней правки ограничивает частоту обновлений всеми воркерами | docs |
| `drive_folders` | Кеш id папок категорий в облаке, ключ `(user_id, provider, category)`, ключ аккаунта | docs (`postgres.FolderCache`) |
| `docs_settings` | Настройки пользователя в боте: inline-режим, выбранное облако `storage_provider`, время последнего предложения переподключиться | docs |

### Most Stickers (`stickers`)

«Удалить мои данные» удаляет строку `stickers.users` насовсем: `packs`, `settings`, `mosaic_uses`, `events` и `feedback_messages` уходят с ней (`on delete cascade`), `payments` остаются без пользователя (`on delete set null`) — для возврата звёзд нужны charge id и `tg_user_id`. Вернувшийся пользователь получает новый id, без паков, Pro и прежних платежей в `/paysupport`.

| Таблица | Смысл |
|---|---|
| `stickers.users` | Пользователь Most Stickers: `tg_user_id`, `lang`; без мягкого удаления |
| `stickers.packs` | Пак пользователя: `kind` (`stickers` или `mosaic`), имя и название в Telegram, число стикеров, сетка мозаики, текущий ли; `deleted_at` — удалён, строка остаётся |
| `stickers.mosaic_uses` | Попытка сделать мозаику и чем она оплачена: `source` (`pro`, `free`, `paid`), у `paid` — `payment_id`; `status`: `reserved` (итог неизвестен), `committed` (пак записан, `pack_id`), `released` (набора нет, ничего не потрачено); имя набора-кандидата, сетка. `created_at` ставит бот по своим часам. Id попытки — id операции, его создаёт домен |
| `stickers.events` | Продуктовые события по [контракту](metrics.md#контракт-событий-stickers-и-tools), пишет `stickerbot.Service.Track`; какие — [metrics.md](metrics.md#события-most-stickers) |
| `stickers.settings` | `pro_until`, `next_title` (название для следующего пака); нет строки — нет Pro и названия |
| `stickers.feedback_messages` | Связь «сообщение в чате поддержки → пользователь», как `feedback_messages` у Most Files: `feedback_id` объединяет шапку и копии одного обращения. Текст не хранится. Ответ команды на обращение удалённого пользователя его не находит |
| `stickers.payments` | Платежи Stars: charge id, `tg_user_id`, сумма как списана, `refunded_at`; предложение `product`, по которому платёж рассчитан; период Pro, который он выдал (`period_start`–`period_end`), или число купленных мозаик (`units`), но не то и другое; `issue` — почему платёж ничего не выдал и ждёт поддержки: `unknown_offer` (не совпал ни с одним предложением), `payer_mismatch` (счёт выставлен другому пользователю), `no_profile` (у плательщика нет профиля). У строк до появления этих колонок они пустые |

Если Telegram подтвердил возврат и оплаченный счёт ещё не записан, в `stickers.payments` остаётся отметка о возврате с ключом платежа и идентификатором плательщика. У неё нет ссылки на пользователя, сумма равна нулю, а payload пустой. Поздний апдейт об оплате по этому ключу не начислит Pro.

`settings.pro_until` выводится из `payments` в той же транзакции. Покупка выдаёт период `[max(сейчас, pro_until), +срок предложения)`. Возврат обрезает `period_end` своего платежа до момента возврата (у ещё не начавшегося периода — до `period_start`). Неотозванные периоды того же пользователя, начинающиеся не раньше прежнего `period_end`, и `pro_until` сдвигаются назад на срезанный остаток. Строки без периода (до появления колонок, обращения, отметки о возврате) Pro не меняют — [правила](products/most-stickers.md#решения). Открытое обращение — строка с `issue` и без `refunded_at`; возврат его закрывает. Индекс `payments_user_id_idx` нужен для сдвига периодов пользователя и для `on delete set null`.

Покупка мозаик — сама строка платежа с `units`, она не меняется. Остаток считается: `units` минус её попытки `reserved` и `committed`; у возвращённого платежа остатка нет. Бесплатные мозаики за 30 дней — попытки `free`, кроме `released`, плюс паки мозаик за это время без попытки (сделаны до появления таблицы или старой версией во время выката: чем они оплачены, неизвестно). Удалённые паки считаются. Мозаики по Pro и купленные бесплатный счёт не трогают. Правило выбора — `stickerbot.Allowance.Choose`, порядок операции и блокировок — [flows/stickers-mosaic.md](flows/stickers-mosaic.md#учёт-мозаики).

## Статусы документа

### `documents.status`

| Из → в | Когда | Где в коде |
|---|---|---|
| — → `pending` | Пришёл файл | `Service.Receive` → `Admit` → `InsertDocument` (`postgres/admit.go`) |
| `pending` → `saved` | Выбрана категория или «Входящие» (`inbox`) | `SaveChosen` → `SaveDocumentCategory` (`postgres/documents_sync.go`) |
| `pending` → удалён | Не сохранён за 24 ч; оригинал вошёл в доставленный [PDF из альбома](flows/files-saving.md#pdf-из-альбома) | задача `purge_pending` → `DeleteStalePending`; `Service.DiscardAlbum` → `DeletePendingAlbumDocuments` |
| `saved` → удалён | Удаление документа; удаление данных пользователя | `Service.Delete` → `DeleteDocument`; `DeleteUserData` |

Повторный файл с тем же `tg_file_unique_id` строку не создаёт (`on conflict do nothing`). Из двух одновременных нажатий категории сохраняет только одно: `SaveDocumentCategory` обновляет лишь `pending`.

При одновременном сохранении и очистке оба запроса проверяют `pending` под блокировкой строки. Если первым завершилось сохранение, оригинал остаётся в каталоге. Если первой завершилась очистка, выбор категории не затронет строку и задача выгрузки для неё не появится.

### `documents.backup_status`

```mermaid
stateDiagram-v2
    [*] --> none
    none --> pending: SaveChosen, StartGroupedUpload
    none --> too_large: SaveChosen, размер больше лимита скачивания
    pending --> uploading: MarkUploading
    uploading --> backed_up: MarkBackedUp
    uploading --> too_large: SetBackupStatus при скачивании
    uploading --> failed: FailBackup
    pending --> failed: FailBackup, подметальщик 24 ч
    failed --> pending: RetryUpload, StartGroupedUpload
    backed_up --> pending: RetryUpload, если sync missing
    pending --> none: ResetPendingUploads, нет облака
    uploading --> failed: ResetPendingUploads, неизвестный исход
```

- `failed` переходит в `pending`, а не сразу в `uploading`: повтор ставит новую задачу, `uploading` выставляет уже воркер.
- `backup_reason`: `quota`, `revoked`, `unavailable` — только у `failed`; очищается при любом другом переходе.
- «Загрузить заново» для пропавшего файла (`backed_up` + `missing`) обнуляет `remote_id` и `backup_provider`, `sync_status` → `ok`: загрузка идёт с нуля, возможно в другое облако.
- Без активного облака ожидающая загрузка возвращается в none. Исход уже начатой записи при отключении остаётся неопределённым.
- В каталоге «ещё не в облаке» — `saved`, кроме `backed_up` и `too_large`.
- Захват и завершение загрузки используют ожидаемое состояние под [блокировкой операции](flows/files-cloud.md#владение-облачной-операцией). Причина uncertain у failed сохраняет неопределённый исход загрузки и исключает автоматический повтор.

Исходы загрузок на Яндекс Диск хранятся в `backup_reason` при `failed`: `independent` — подтверждённое создание отдельной копии, `manual` — результат или связь с файлом нужно проверить. Это разные пользовательские исходы, а не ошибки загрузки. Перед внешней записью резервируется `manual` с фактическим путём (`remote_id`), провайдером и аккаунтом; прежние записи могут не содержать этих сведений. `remote_id` в таком состоянии — только адрес попытки, не привязка управляемой копии. Эти исходы исключены из повторных и массовых загрузок. Можно сохранить файл из Telegram вручную. `independent` учитывается среди записанных облачных копий, `manual` — отдельно как неизвестный результат.

### `documents.sync_status`

Имеет смысл только для `backed_up`.

```mermaid
stateDiagram-v2
    [*] --> ok
    ok --> pending: SetTitle, SetCategory, ReplaceContent
    pending --> ok: CompleteRemoteSync
    pending --> failed: CompleteRemoteSync, TransitionSyncStatus
    pending --> missing: файл пропал при sync
    failed --> pending: RetrySync или новая правка
    ok --> missing: TransitionSyncStatus при открытии карточки
    missing --> ok: TransitionSyncStatus или RetryUpload
```

- Правка ставит `pending` только документу, загруженному в активное облако, и не трогает `missing`. `MarkBackedUp` тоже ставит `pending`, если `meta_version` сдвинулся во время загрузки.
- sync_reason принимает revoked, manual, in_flight (захват перед внешней записью), uncertain (неподтверждённая запись) или пустое значение.
- CompleteRemoteSync завершает захват только для прежней привязки и locator. При новой версии успешный результат и следующая задача записываются одной транзакцией. Причина uncertain запрещает автоматические изменения облачной копии до ручной проверки.
- Открытие карточки проверяет файл не чаще раза в минуту на копию в текущем подключении, с таймаутом 3 с; `TransitionSyncStatus` не перетирает свежую правку и другой `remote_id`.
- `content_dirty` — содержимое заменено, облаку нужна новая версия; сбрасывается при успешном завершении захвата.

`sync_reason = manual` означает, что копию на Яндекс Диске или запрошенное изменение нужно проверить вручную. Это состояние отлично от `missing`, при котором известный путь пуст. Временная ошибка проверки сохраняет текущий статус. Открытие карточки восстанавливает `ok` только для проверенной копии без незавершённой замены содержимого. См. [решения по копии](flows/files-sync.md#проверка-копии-на-яндекс-диске).

### `integrations.status`

| Из → в | Когда | Где в коде |
|---|---|---|
| — → `active` | Подключение облака (OAuth callback) | `oauth.Service.Callback` → `Finalize` (`UpsertIntegration`) |
| `active` → `active` | Повторное согласие подтверждённого того же аккаунта | `oauth.Service.Callback` → `Finalize` |
| `active` → `revoked` | Провайдер вернул `invalid_grant`; удаление данных пользователя | `platform/oauth/client.go`; `RevokeBestEffort` → `RevokeMatching` |
| `active` → `disconnected` | Пользователь отключил облако | `Service.Disconnect` → `DisconnectBestEffort` (`DisconnectIntegration`) |
| `revoked` / `disconnected` → `active` | Повторное подключение, любой аккаунт | `oauth.Service.Callback` → `Finalize` |

- `revoked` — доступ отозван у провайдера (или при удалении данных); выбор облака сохраняется, пользователя просят подключить заново.
- `disconnected` — пользователь отключил облако сам; в той же транзакции снимается `docs_settings.storage_provider`, если он указывал на это облако, и удаляется refresh token. Выгрузки тихо остаются в Telegram.
- Новое подключение перезаписывает токен, статус и ключ аккаунта, увеличивает `generation` (`UpsertIntegration`) и делает облако выбранным, если другое не активно (`SetStorageProvider`). При активном другом облаке или когда нельзя подтвердить тот же аккаунт активного подключения интеграция не меняется. Правила аккаунтов — [flows/files-cloud.md](flows/files-cloud.md#аккаунт-облака).
- `account_key` пуст — аккаунт неизвестен: подключение старше ключей или Яндекс ID не ответил. У Google его заполняет обновление access token (`SetIntegrationAccountKey`), только для того же токена и поколения; у Яндекса — только новое подключение.

## Необязательные поля

`null` значит «неизвестно» или «нет». Какие колонки его допускают — в миграциях `migrations/<bot>/` (в `models.go` это видно не всегда: `uuid` и `timestamptz` там одного типа и с `null`, и без); здесь — то, чего схема не показывает:
- `documents.status_message_id` — `on delete set null`; `remote_id` и `backup_provider` — пара, см. [Инварианты](#инварианты).
- `users.source` и `first_start_at` очищаются при удалении данных.
- `events.user_id` пуст только у анонимного `data_deleted`; `stickers.events.user_id` — только у `checkout_rejected`.
- `docs_settings.storage_provider` пуст — облако не выбрано.
- `document_reminders.sent_at` пуст — напоминание ещё впереди; задан — пришло или закрыто без сообщения ([почему](flows/files-reminders.md#напоминания-о-сроке)).
- `integrations.account_key`, `documents.backup_account`, `drive_folders.account_key` пусты — аккаунт неизвестен; так у всех строк, записанных до миграции 0019. `refresh_token_enc` пуст у отключённого облака.

## Хранение и очистка

Как и когда запускаются задачи очистки — [flows/files-sync.md](flows/files-sync.md#подметальщик-и-очистки).

| Что | Срок | Кто удаляет |
|---|---|---|
| Документы без категории | 24 ч с создания | `purge_pending` |
| Закрытые статус-сообщения | 24 ч после закрытия; с доступными для повтора `failed`-документами остаются: их «Повторить» ищет строку | `purge_pending` |
| `events`, `feedback_messages` | 180 дней | `purge_users` |
| `stickers.feedback_messages` | 180 дней (`stickerbot.FeedbackRetention`) | каждое новое обращение в Most Stickers, в той же транзакции (`Feedback.RecordFeedback`): без новых обращений старые связи ждут следующего |
| `stickers.events` | 180 дней (`stickerbot.EventRetention`) | [восстановление мозаик](flows/stickers-mosaic.md#учёт-мозаики), каждым проходом (`PurgeEvents`) |
| Мягко удалённые пользователи | до ближайшего `purge_users` | `purge_users`, данные — каскадом |
| `oauth_states` | 10 мин (`expires_at`); verifier заменяется при захвате, запись удаляется при завершении/отказе, отмене согласия, отключении провайдера или удалении пользователя | callback (`ClaimState`, `Finalize`, `DiscardClaim`), `purge_oauth_states` |
| `document_reminders` | пока жив документ; пришедшее напоминание остаётся как срок документа | удаление документа (каскад), «Удалить напоминание», `DeleteUserData` |
| Данные пользователя | по его запросу | `DeleteUserData` — одна транзакция |

## Инварианты

- Запросы к данным пользователя фильтруют по `user_id`; без него — только глобальные очистки и подметальщик (`StuckUploads`, `StuckSyncs`, `DeleteStalePending`, `DeleteClosedStatusMessages`; у Most Stickers `DeleteExpiredFeedback`, `DeleteEventsBefore` и `ListStaleUses`) и поиск автора обратной связи по сообщению в чате. Открытое обращение (`HasOpenPaymentCase`) ищется по `tg_user_id` намеренно: у оплаты без профиля или после удаления данных `user_id` нет, а запрос отвечает только «есть или нет». Платежи для `/paysupport` ищутся по `user_id`, не по `tg_user_id`.
- `(user_id, tg_file_unique_id)` уникален в `documents`; `(user_id, bot, provider)` — в `integrations`.
- `remote_id is null` ⇔ `backup_provider is null` (CHECK).
- В `stickers.mosaic_uses` (CHECK): `payment_id` задан ⇔ `source = 'paid'`; `pack_id` задан ⇔ `status = 'committed'`; `settled_at` пуст ⇔ `status = 'reserved'`. Имя набора и пак уникальны: один пак — одна попытка.
- `backup_account` что-то значит, только пока задан `remote_id`; CHECK нет, чтобы старая версия могла стереть `remote_id` одна. Каждый новый запрос, который стирает `remote_id`, стирает и `backup_account`; читатели без `remote_id` его не учитывают.
- `backup_provider`, `docs_settings.storage_provider` — только `google` или `yandex` (CHECK); значения совпадают с `docsbot.ProviderGoogle`/`ProviderYandex`.
- Нет строки `docs_settings` — inline-режим выключен (`GetInlineEnabled`). Значение колонки `inline_enabled` по умолчанию — `true`, оно осталось от прежнего правила, поэтому каждая вставка в `docs_settings` пишет `inline_enabled` явно: `SetInlineEnabled` — выбор пользователя, `SetStorageProvider` — `false` у новой строки, существующую не трогает; первый `/start` (`RecordStart`, в той же транзакции) пишет `false`, если строки нет, — чтобы откат кода не включил inline новым профилям. Живым пользователям без строки миграция 0020 записала `true` — их прежнее состояние.
- `meta_version` растёт при каждой правке названия, категории и содержимого.
- `document_reminders.version` берётся из общей последовательности `document_reminders_version_seq` при каждой записи, поэтому не повторяется и после удаления строки; задача `expiry_reminder` действует, только пока её версия совпадает со строкой.
- `document_reminders.user_id` — владелец документа: строка пишется только через документ этого пользователя.
- Строка и её задача пишутся одной транзакцией — методы перечислены в [architecture.md](architecture.md#инварианты).
- Refresh token хранится только зашифрованным — [security.md](security.md#токены-облаков).

## Где в коде

- Миграции: `migrations/docsbot/*.sql`, `migrations/stickerbot/*.sql`; запросы: `internal/docsbot/postgres/queries/*.sql` (`documents.sql`, `reminders.sql`, `status_messages.sql`, `docs_settings.sql`, `integrations.sql`).
- Статусы в домене: `internal/docsbot/document.go` (`Status`, `BackupStatus`, `BackupReason`, `SyncStatus`); статусы интеграций: `internal/platform/oauth/oauth.go`.
- Адаптеры: `internal/docsbot/postgres/documents_backup.go`, `documents_sync.go`, `settings.go` (`DeleteUserData`), `oauth.go` (`Finalize`, `CompleteDisconnect`).
- Очистки: `internal/docsbot/jobs/purge_pending.go`, `internal/platform/jobs/purge.go`, `purge_oauth.go`.

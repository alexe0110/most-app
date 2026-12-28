# Модель данных

Что хранится в Postgres, кто владеет таблицей и как меняются статусы документа и подключения облака.
Читать перед миграцией, новым запросом в `postgres/queries/` или изменением статусов.

Колонки — `internal/<bot>/postgres/models.go` (пишет `make sqlc`); типы, ключи, `null` и CHECK — миграции `migrations/<bot>/`. Как операции двигают статусы, что при сбое и повторе — [flows/README.md](flows/README.md).

## Таблицы

Каждый бот владеет своими данными ([миграции](operations.md#старт-и-миграции)). Most Files и общие таблицы платформы живут в схеме `public`, Most Stickers — в своей схеме `stickers`. Между схемами нет ссылок; общий для серии ключ — `tg_user_id`. Таблицы River создаёт её собственная миграция.

### Most Files и платформа (`public`)

Все ссылки на `users` — `on delete cascade`: удаление пользователя насовсем уносит его данные.

| Таблица | Смысл | Владелец |
|---|---|---|
| `users` | Один Telegram-аккаунт — один пользователь Most Files. `deleted_at` — мягкое удаление: вернулся до очистки — та же строка и тот же id, но без данных. `source` — метка из ссылки первого `/start`, `first_start_at` — его время; оба очищаются при удалении данных | platform (порт `tg.Users`, реализация — `postgres.Users`) |
| `integrations` | Подключение облака: `(user_id, bot, provider)`, зашифрованный refresh token, статус, ключ аккаунта, поколение | platform (`platform/oauth`, хранилище — `postgres.OAuthStore`) |
| `oauth_states` | Попытка подключения: SHA-256 одноразового state, привязка к пользователю, боту и провайдеру. `verifier` до обмена — PKCE verifier, потом — внутренний идентификатор обмена | platform (`platform/oauth`) |
| `events` | Продуктовые события ([словарь](metrics.md#события-most-files)); в `props` только перечислимые значения | platform (общая для ботов), пишет `postgres.Events` |
| `feedback_messages` | Связь «сообщение в чате обратной связи → пользователь»; `feedback_id` объединяет шапку и копии одного обращения. Текст не хранится | platform (общая для ботов), пишет `postgres.Feedback` |
| `documents` | Документ: файл в Telegram (`tg_file_id`), категория, название, статусы загрузки и синхронизации, копия в облаке | docs |
| `document_reminders` | Срок документа и одно напоминание о нём: вариант `lead_days` (за 30, 7, 1 или 0 дней), момент `remind_at`, версия, `sent_at` | docs (`postgres.Reminders`) |
| `status_messages` | Сообщение со статусом загрузки одного документа или пачки. `closed_at` — новых документов не принимает; `last_edit_at` ограничивает частоту правок всеми воркерами | docs |
| `drive_folders` | Папки категорий на Google Диске. На категорию — одна строка: её держит аккаунт, который нашёл папку последним, другому аккаунту она не видна. Здесь же резервы создаваемых папок (`!pending:<хеш>`): исход прошлого запроса неизвестен — папка второй раз не создаётся 2 минуты (`folderReservationTTL`), потом бот ищет её по имени и, если не нашёл, создаёт. Найденная папка снимает резерв сразу | docs (`postgres.FolderCache`) |
| `docs_settings` | Inline-режим, выбранное облако `storage_provider`, время последнего предложения переподключиться | docs |

### Most Stickers (`stickers`)

Мягкого удаления нет: «Удалить мои данные» удаляет строку `stickers.users` насовсем, и всё остальное уходит с ней (`on delete cascade`). Остаются только `payments` без пользователя (`on delete set null`): для возврата звёзд нужны charge id и `tg_user_id`. Вернувшийся пользователь получает новый id, без паков, Pro и прежних платежей в `/paysupport`.

| Таблица | Смысл |
|---|---|
| `stickers.users` | Пользователь Most Stickers |
| `stickers.packs` | Пак (`stickers`) или мозаика (`mosaic`): имя и название в Telegram, сетка мозаики, текущий ли. Число стикеров — кеш, правду знает Telegram. `deleted_at` — удалён, строка остаётся: удалённые мозаики входят в бесплатный счёт |
| `stickers.settings` | `pro_until` и `next_title` (название для следующего пака); нет строки — нет ни того, ни другого |
| `stickers.payments` | Платежи Stars, один на charge id: сколько списано, по какому предложению (`product`) рассчитано, что выдано, возвращён ли |
| `stickers.mosaic_uses` | Попытка сделать мозаику: чем оплачена (`source`: `pro`, `free`, `paid`), чем кончилась (`status`), имя набора-кандидата и сетка. Id создаёт домен — это id операции, `created_at` — часы бота |
| `stickers.events` | Продуктовые события ([список](metrics.md#события-most-stickers), [контракт](metrics.md#контракт-событий-stickers-и-tools)) |
| `stickers.feedback_messages` | То же, что `feedback_messages` у Most Files |

**Платежи и Pro.** Запись и выдача — [flows/stars.md](flows/stars.md#запись-платежа-и-выдача), снятие остатка — [возврат](flows/stars.md#возврат).

- Платёж выдаёт период Pro (`period_start`–`period_end`) или мозаики (`units`), но не то и другое.
- `issue` — платёж ничего не выдал и ждёт поддержки: `unknown_offer`, `payer_mismatch` или `no_profile`. Открытое обращение — строка с `issue` без `refunded_at`, закрывает его только возврат.
- `settings.pro_until` выводится из платежей и меняется в одной транзакции с ними. Покупка выдаёт период `[max(сейчас, pro_until), +срок предложения)`.
- Возврат обрезает `period_end` своего платежа до момента возврата, у ещё не начавшегося периода — до `period_start`. На срезанный остаток сдвигаются назад `pro_until` и периоды этого пользователя, купленные позже и не возвращённые: их длина не меняется.
- Строка без периода и `units` Pro и мозаики не меняет: платёж до появления этих колонок, обращение или отметка о возврате.
- Отметка о возврате — возврат, пришедший раньше оплаты: нет пользователя, сумма 0, payload пустой. Она занимает charge id, поэтому поздняя оплата ничего не выдаст.

**Мозаики.** Кто и когда меняет попытку — [учёт мозаики](flows/stickers-mosaic.md#учёт-мозаики) и [восстановление](flows/stickers-mosaic.md#восстановление).

- Статусы: `reserved` (исход неизвестен, единица занята) → `committed` (пак записан, `pack_id`) или `released` (набора нет, ничего не потрачено). Других переходов нет.
- Остаток покупки не хранится, а считается: `units` минус её попытки `reserved` и `committed`. У возвращённого платежа остатка нет.
- Бесплатные за 30 дней, вместе с удалёнными, — попытки `free`, кроме `released`, плюс мозаики без попытки: они сделаны до появления таблицы или старой версией во время выката, и чем оплачены, неизвестно.

## Статусы документа

### `documents.status`

| Из → в | Когда | Где в коде |
|---|---|---|
| — → `pending` | Пришёл файл | `Service.Receive` → `Admit` → `InsertDocument` (`postgres/admit.go`) |
| `pending` → `saved` | Выбрана категория или «Входящие» (`inbox`) | `SaveChosen` → `SaveDocumentCategory` (`postgres/documents_sync.go`) |
| `pending` → удалён | Не сохранён за 24 ч; оригинал вошёл в сохранённый [PDF из альбома](flows/files-saving.md#pdf-из-альбома); удаление данных | `purge_pending` → `DeleteStalePending`; `Service.DiscardAlbum` → `DeletePendingAlbumDocuments`; `DeleteUserData` |
| `saved` → удалён | Удаление документа; удаление данных | `Service.Delete` → `DeleteDocument`; `DeleteUserData` |

- Повторный файл с тем же `tg_file_unique_id` строку не создаёт (`on conflict do nothing`). У `pending` он обновляет `created_at` и может сменить `media_group_id` ([зачем](flows/files-saving.md#сохранение-и-выгрузка)); `saved` не меняет.
- Сохранение и обе очистки перепроверяют `pending` под блокировкой строки. Из двух нажатий категории сработает одно; сохранённый документ очистка не тронет, а для удалённого не появится задача загрузки.

### `documents.backup_status`

```mermaid
stateDiagram-v2
    [*] --> none
    none --> pending: SaveChosen, StartGroupedUpload
    none --> too_large: SaveChosen, файл больше лимита скачивания
    pending --> too_large: Telegram не отдаёт файл
    pending --> uploading: MarkUploading, Google
    pending --> backed_up: нашлась прежняя копия на Яндекс Диске
    uploading --> backed_up: MarkBackedUp
    uploading --> pending: первая попытка ничего не отправила
    pending --> failed: FailBackup, ReserveIndependent (Яндекс)
    uploading --> failed: FailBackup, ResetPendingUploads
    pending --> none: ResetPendingUploads или облака нет
    failed --> pending: RetryUpload, StartGroupedUpload, ReleaseIndependent (Яндекс)
    failed --> uploading: RetryUpload, StartGroupedUpload, если uncertain
    backed_up --> pending: RetryUpload, если sync missing
```

- `uploading` — только для Google: файл мог уйти, [что делает повтор](flows/files-saving.md#неясный-исход-на-google-диске). Для Яндекса перед отправкой пишется сразу `failed` (`manual`), ответ меняет причину, а отказ Диска возвращает `pending` ([как создаётся копия](flows/files-sync.md#проверка-копии-на-яндекс-диске)).
- `ResetPendingUploads` срабатывает при отключении выбранного облака и при новом подключении, если облако уже было выбрано: `pending` → `none`, `uploading` → `failed` (`uncertain`, для Яндекса `manual`).
- «Загрузить заново» для пропавшего файла (`backed_up` + `missing`) стирает `remote_id`, `backup_provider` и `backup_account`, ставит `sync_status` = `ok` и начинает загрузку с нуля. Действует, только если копия своя: то же облако и тот же аккаунт.
- Массовая загрузка берёт `saved` в статусе `none` и `failed`, кроме причин без повтора из таблицы ниже; их число — `SettingsView.Uploadable`. Подключение не готово к загрузке (`Binding.CanUpload`) — ноль.

`backup_reason` есть только у `failed`, любой другой переход её очищает:

| Причина | Смысл | Повтор |
|---|---|---|
| `quota` | в облаке нет места | да |
| `revoked` | доступ отозван | да |
| `unavailable` | остальное: кончились попытки или загрузка зависла до отправки, аккаунт подключения неизвестен | да |
| `uncertain` | Google: файл мог дойти, чем бы загрузка ни кончилась, или у файла другой владелец, или их несколько. Повтор сначала ищет файл по `most_doc_id` | да, если выбран Google Диск |
| `manual` | Яндекс: результат или связь с файлом не подтверждены | только сама задача, [по записанному пути](flows/files-sync.md#проверка-копии-на-яндекс-диске) |
| `independent` | Яндекс: отдельная копия создана. Это успех, а не ошибка | нет |

- Без повтора — значит исключены и «Повторить загрузку», и массовая загрузка: вторая запись могла бы создать дубль. Файл остаётся в Telegram, его можно сохранить в облако вручную.
- При `uncertain` аккаунт, в который ушёл файл, не записан: повтор идёт в подключённый. Он другой — файл там не найдётся, и появится копия в нём.
- При `manual` и `independent` `remote_id` — путь попытки, а не управляемая копия: бот её не меняет и не удаляет. Пути может не быть: байты не отправлялись или запись старая.

### `documents.sync_status`

Имеет смысл только для `backed_up`.

```mermaid
stateDiagram-v2
    [*] --> ok
    ok --> pending: правка, MarkBackedUp
    pending --> ok: CompleteRemoteSync, версия та же
    pending --> failed: CompleteRemoteSync, TransitionSyncStatus
    pending --> missing: файл пропал
    failed --> pending: RetrySync, правка
    ok --> missing: проверка копии
    missing --> ok: проверка копии, RetryUpload
    ok --> failed: проверка копии, связь с файлом не подтверждена
    missing --> failed: то же
```

| `sync_reason` | При каком статусе | Смысл | Что снимает |
|---|---|---|---|
| нет | любой | для `failed` — попытки кончились, синхронизация зависла или копия не в подключённом облаке и аккаунте | «Повторить обновление», правка |
| `revoked` | `failed` | доступ отозван | «Повторить обновление», правка |
| `manual` | `failed` | копию или изменение нужно проверить вручную | правка; подтверждённая проверкой копия остаётся `failed`, но без причины |
| `in_flight` | `pending` | воркер начал запись в облако, правка её не снимает | `CompleteRemoteSync`; воркер умер — захват следующей попыткой, если запись [можно повторить](flows/files-sync.md#повтор-записи), иначе станет `uncertain` |
| `uncertain` | `failed` | запись могла дойти, исход неизвестен | «Повторить обновление» и правка, только если запись можно повторить |

- **Правка** (`SetTitle`, `SetCategory`; `ReplaceContent` — замена файла, ни один экран её сейчас не вызывает) ставит `pending` не всегда ([условия](flows/files-sync.md#синхронизация)); иначе документ меняется только в боте. `ReplaceContent` к тому же отказывает, пока идёт загрузка или синхронизация, файл пропал или исход прошлой записи неизвестен.
- `MarkBackedUp` ставит `pending`, если за время загрузки сменилась `meta_version` или найденная копия лежит не под тем именем.
- `CompleteRemoteSync` закрывает захват только у той же привязки и того же `remote_id`. Версия ушла вперёд — остаётся `pending`, следующая задача ставится той же транзакцией.
- **Проверка копии** ([когда](products/most-files/card.md#карточка-документа)) меняет статус через `TransitionSyncStatus`, только если строка не изменилась с её начала. `missing` возвращается в `ok`, лишь когда замена содержимого не ждёт отправки. Временный сбой статус не меняет.
- `missing` — известно, что файла нет; `manual` — неизвестно, та ли это копия.
- `content_dirty` — содержимое заменено, облаку нужны новые байты; сбрасывает успешный `CompleteRemoteSync` той же версии или `RetryUpload`.

### `integrations.status`

| Из → в | Когда | Где в коде |
|---|---|---|
| — → `active` | Подключение облака (OAuth callback) | `oauth.Service.Callback` → `Finalize` (`UpsertIntegration`) |
| `active` → `active` | Повторное согласие подтверждённого того же аккаунта | то же |
| `revoked` / `disconnected` → `active` | Повторное подключение, любой аккаунт | то же |
| `active` → `revoked` | Провайдер вернул `invalid_grant`; удаление данных пользователя | `platform/oauth/client.go`; `RevokeBestEffort` → `RevokeMatching` |
| `active` / `revoked` → `disconnected` | Пользователь отключил облако | `Service.Disconnect` → `DisconnectBestEffort` (`DisconnectIntegration`) |

- `revoked` — доступа нет, но выбор облака сохраняется: пользователя просят подключить заново. Шифротекст refresh token остаётся до нового подключения, отключения или удаления данных.
- `disconnected` — пользователь отключил сам. Та же транзакция удаляет refresh token и снимает `docs_settings.storage_provider`, если он указывал на это облако. Новые документы молча остаются в Telegram.
- Подключение перезаписывает токен, статус и ключ аккаунта, увеличивает `generation` и делает облако выбранным. Активно другое облако или нельзя подтвердить тот же аккаунт — не меняется ничего ([правила](flows/files-cloud.md#аккаунт-облака)).
- `generation` растёт только при согласии, даже к тому же аккаунту. Обновление токена, отзыв и отключение её не меняют.

## Необязательные поля

`null` значит «неизвестно» или «нет». Какие колонки его допускают — в миграциях: в `models.go` `uuid` и `timestamptz` одного типа и с `null`, и без. Здесь — чего схема не показывает:

- `integrations.account_key` пуст — подключение старше ключей, Яндекс ID не ответил или привязки сбросил [оператор](operations.md#аккаунты-облаков). У Google его дописывает обновление access token (`SetIntegrationAccountKey`), у Яндекса — только новое подключение. Пока ключа нет, бот в облако не пишет.
- `documents.backup_account` пуст при заданном `remote_id` — копия не проверена: загружена до появления ключей или привязки сброшены. Копия Google получает ключ, когда подтверждён владелец файла (`BindCopy`), копия Яндекса остаётся непроверенной ([старые копии](flows/files-cloud.md#старые-копии-после-переподключения)).
- `drive_folders.account_key` пуст по тем же причинам — строка не подходит ни одному аккаунту и не читается.
- `documents.status_message_id` — `on delete set null`: сообщение удаляется раньше документа.
- `events.user_id` пуст только у анонимного `data_deleted`, `stickers.events.user_id` — только у `checkout_rejected`.
- `docs_settings.storage_provider` пуст — облако не выбрано.
- `document_reminders.sent_at` пуст — напоминание впереди; задан — пришло или закрыто без сообщения ([почему](flows/files-reminders.md#напоминания-о-сроке)).
- `stickers.payments`: `product`, период, `units` и `issue` пусты у строк старше этих колонок.

## Хранение и очистка

Как и когда запускаются задачи — [flows/files-sync.md](flows/files-sync.md#подметальщик-и-очистки).

| Что | Срок | Кто удаляет |
|---|---|---|
| Документы без категории | 24 ч с последней отправки файла (`created_at`) | `purge_pending` |
| Статус-сообщения | 24 ч после закрытия; дольше, пока в них есть `failed`, доступный для повтора: «Повторить загрузку» ищет строку. Незакрытые по сроку не удаляются | `purge_pending` |
| Мягко удалённые пользователи | сутки: так обещает политика конфиденциальности (`internal/docsbot/web/templates/privacy.html`) | `purge_users`, остатки данных — каскадом |
| `events`, `feedback_messages` | 180 дней | `purge_users` |
| `oauth_states` | действует 10 мин (`expires_at`) | завершение, отказ, отмена, отключение провайдера, удаление данных; просроченные — `purge_oauth_states` |
| `document_reminders` | пока жив документ; пришедшее остаётся как срок документа | удаление документа (каскад), «Удалить напоминание», удаление данных |
| Строки задач River с id пользователя и документа и адресом файла | выполненные и отменённые — 24 ч, исчерпавшие попытки — 7 дней (умолчания River; эти же сроки называет политика конфиденциальности) | River; ожидающие задачи пользователя — `DeleteUserData` |
| `stickers.events` | 180 дней (`stickerbot.EventRetention`) | [восстановление мозаик](flows/stickers-mosaic.md#восстановление), в конце прохода (`PurgeEvents`) |
| `stickers.feedback_messages` | 180 дней (`stickerbot.FeedbackRetention`) | каждое новое обращение, в той же транзакции: без новых обращений старые связи ждут следующего |
| `stickers.payments` | без срока: нужны для возврата | никто |
| Данные пользователя | по его запросу | Most Files — `DeleteUserData`, одна транзакция ([что входит](flows/files-deletion.md#удаление-всех-данных)); Most Stickers — удаление строки `stickers.users` |

## Инварианты

**Доступ к строкам.** Запросы к данным пользователя фильтруют по `user_id`. Без него — только:

- глобальные очистки и подметальщик: `StuckUploads`, `StuckSyncs`, `DeleteStalePending`, `DeleteClosedStatusMessages`, задачи `purge_*`; у Most Stickers `DeleteExpiredFeedback`, `DeleteEventsBefore`, `ListStaleUses`;
- автор обратной связи по сообщению в чате команды;
- попытка OAuth по хешу state: пользователя называет сама строка;
- резервы папок Google по ключу аккаунта: один аккаунт может быть подключён у двух пользователей;
- платежи по charge id (запись, возврат, сверка), число открытых обращений и попытка мозаики по её id внутри своей операции;
- открытое обращение (`HasOpenPaymentCase`) — по `tg_user_id`: у оплаты без профиля или после удаления данных `user_id` нет, а ответ — только «есть или нет».

Платежи для `/paysupport` ищутся по `user_id`, не по `tg_user_id`: платежи до удаления данных новому профилю не видны.

**Ключи и пары:**

- `(user_id, tg_file_unique_id)` уникален в `documents`; `(user_id, bot, provider)` — в `integrations`; charge id — в `stickers.payments`.
- `remote_id is null` ⇔ `backup_provider is null` (CHECK).
- `backup_account` что-то значит, только пока задан `remote_id`. CHECK нет, чтобы старая версия могла стереть `remote_id` одна. Новый запрос, который стирает `remote_id`, стирает и `backup_account`; читатели без `remote_id` его не учитывают.
- `backup_provider`, `docs_settings.storage_provider` — только `google` или `yandex` (CHECK), как `docsbot.ProviderGoogle` и `ProviderYandex`.
- В `stickers.mosaic_uses` (CHECK): `payment_id` задан ⇔ `source = 'paid'`; `pack_id` задан ⇔ `status = 'committed'`; `settled_at` пуст ⇔ `status = 'reserved'`. Имя набора и пак уникальны: один пак — одна попытка.

**Версии:**

- `meta_version` растёт при каждой правке названия, категории и содержимого.
- `document_reminders.version` берётся из общей последовательности при каждой записи и не повторяется даже после удаления строки. Задача `expiry_reminder` действует, только пока её версия совпадает со строкой.

**Inline-режим** выключен, пока пользователь его не включил: нет строки `docs_settings` — выключен (`GetInlineEnabled`).

- Значение колонки `inline_enabled` по умолчанию — `true`, оно осталось от прежнего правила. Поэтому каждая вставка в `docs_settings` пишет `inline_enabled` явно.
- `SetStorageProvider` пишет `false` новой строке, существующую не трогает.
- Первый `/start` (`RecordStart`, в той же транзакции) пишет `false`, если строки нет: иначе откат кода включил бы inline новым профилям.
- Живым пользователям без строки миграция 0020 записала `true` — их прежнее состояние.

**Остальное:**

- `document_reminders.user_id` — владелец документа: строка пишется только через документ этого пользователя.
- Строка и её задача пишутся одной транзакцией — методы перечислены в [architecture.md](architecture.md#инварианты).
- Refresh token хранится только зашифрованным — [security.md](security.md#токены-облаков).

## Где в коде

| Что | Код |
|---|---|
| Миграции и запросы | `migrations/<bot>/*.sql`, `internal/<bot>/postgres/queries/*.sql` |
| Статусы и причины документа | `internal/docsbot/document.go` |
| Статусы интеграций | `internal/platform/oauth/oauth.go` |
| Запись статусов документа | `internal/docsbot/postgres`: `documents_backup.go`, `documents_upload.go`, `documents_sync.go`, `documents_claims.go` |
| Подключение, отключение, удаление данных | `internal/docsbot/postgres`: `oauth.go` (`Finalize`, `CompleteDisconnect`), `settings.go` (`DeleteUserData`) |
| Платежи и попытки мозаик | `internal/stickerbot/postgres`: `payments.go`, `uses.go`; правила — `internal/stickerbot/payment.go` (`Retract`), `allowance.go` |
| Очистки | `internal/docsbot/jobs/purge_pending.go`, `internal/platform/jobs/purge.go`, `purge_oauth.go` |

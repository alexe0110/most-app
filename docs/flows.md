# Фоновые потоки

Как документ попадает в облако и как бот держит облако в согласии со своей базой: выгрузка, синхронизация, корзина, подметальщик, OAuth, отключение, обратная связь.
Читать перед изменением воркеров `docsbot/jobs`, портов `Uploads`/`Syncs`, запросов статусов или OAuth. Статусы — в [model.md](model.md), устройство процесса — в [architecture.md](architecture.md).

```mermaid
flowchart LR
    H["хендлер Telegram"]
    TX["транзакция Postgres: строка + задача"]
    Q["очередь drive_upload"]
    W["воркер: upload, sync, trash"]
    C["облако"]
    N["Notifier: сообщение пользователю"]
    SW["sweep_uploads"]
    H --> TX --> Q --> W --> C
    W --> N
    SW -->|"зависшие"| Q
```

## Сохранение и выгрузка

```mermaid
sequenceDiagram
    participant U as Пользователь
    participant T as telegram
    participant S as Service
    participant DB as Postgres
    participant W as upload_document
    participant C as Облако
    U->>T: файл
    T->>S: Receive → документ pending
    U->>T: категория
    T->>S: ChooseCategory
    S->>DB: SaveChosen: saved + backup pending + задача (одна транзакция)
    DB-->>W: задача
    W->>S: Backup
    S->>DB: MarkUploading
    S->>T: FileSource.Download
    S->>C: Storage.Upload (с DocID)
    S->>DB: MarkBackedUp (+ sync, если meta_version сдвинулся)
    W->>T: Notifier.UploadOutcome
```

- Без активного облака `SaveChosen` сохраняет документ с `backup_status = none`, задача не ставится. При активном облаке и известном размере больше лимита скачивания ([product.md](product.md#лимиты)) — сразу `too_large`, тоже без задачи.
- `Backup` идемпотентен: удалённый документ или уже `backed_up` — тихий выход. Нет выбранного облака или оно отключено во время загрузки — документ возвращается в `none` молча.
- Файл больше лимита Bot API при скачивании — `too_large`, остаётся в Telegram.
- Документ удалили во время загрузки (`MarkBackedUp` → `ErrNotFound`) — загруженный файл отправляется в корзину облака; не вышло — файл остаётся сиротой, воркер пишет ошибку в лог.
- Повтор: «🔁 Повторить» в карточке или статусе — `RetryUpload` по документу; «🔁 Повторить загрузку» в /settings и «Да, загрузить» после подключения — `StartGroupedUpload` (статус-сообщение переноса). Документы переходят в `pending`, задачи ставятся в той же транзакции.

```mermaid
flowchart TD
    E{"ошибка Backup"}
    R["доступ отозван: failed, reason revoked"]
    Q["нет места: failed, reason quota"]
    T["прочее: ретрай River"]
    A{"попытка 5 из 5?"}
    F["failed, reason unavailable"]
    N["UploadOutcome пользователю"]
    RC["Reconnect: напоминание с паузой"]
    E --> R --> N
    R --> RC
    E --> Q --> N
    E --> T --> A
    A -->|"да"| F --> N
    A -->|"нет"| T
```

**Если процесс упал между шагами.**
- После `Storage.Upload`, до `MarkBackedUp`: River через 10 мин снимает зависшую задачу и повторяет её. Повторная загрузка находит уже загруженный файл по `DocID` (Google — `appProperties`, Яндекс — `custom_properties` или тот же контент) и не создаёт «name (1)».
- Повтор и перенос (`RetryUpload`, `StartGroupedUpload`) — одна транзакция: до commit документы остаются в прежнем статусе, после — задачи уже в очереди. Не выполнится только правка сообщения в Telegram: статус обновится при первом прогрессе загрузки.

## PDF из альбома

- Предложение собрать PDF хранит ID показанных оригиналов. После успешной доставки конвертер передаёт их в `DiscardAlbum`. Один запрос удаляет только перечисленные строки владельца из указанной группы со статусом `pending`. Повторная очистка возвращает ноль. Облачные задачи при очистке не создаются.
- При отмене, сбое сборки или доставки оригиналы остаются в боте. Если процесс остановился после доставки и до очистки, PDF уже в чате, а оставшиеся оригиналы без категории подберёт обычная [очистка](model.md#хранение-и-очистка).

## Синхронизация

Бот — источник правды: воркер `storage_sync` приводит файл в облаке к строке документа.

```mermaid
flowchart TD
    E["правка: название, категория, содержимое"]
    TX["строка + sync_status pending + задача storage_sync"]
    W["SyncRemote"]
    RP["Replace, если content_dirty"]
    PL["Place: папка категории и имя"]
    M{"MarkSynced: meta_version тот же?"}
    OK["sync ok"]
    AG["SetRemoteID и новая задача sync"]
    E --> TX --> W --> RP --> PL --> M
    M -->|"да"| OK
    M -->|"нет"| AG --> W
```

- `SetTitle`, `SetCategory`, `ReplaceContent` меняют строку и ставят задачу ([одна транзакция](architecture.md#инварианты)) — только для документа, загруженного в активное облако, если его файл не пропал. Документ в другом облаке меняется только в боте.
- Файл пропал в облаке → `missing`, пользователю — карточка. Доступ отозван → `failed` (reason `revoked`) и напоминание переподключиться. Облако отключено или документ в другом облаке → `failed` без ретраев. Прочие ошибки — ретраи River, после 5-й попытки `failed`.
- Повтор: `RetrySync` (`failed` → `pending` + задача, [одна транзакция](architecture.md#инварианты)).

**Если процесс упал между `Place` и записью в БД:** в строке остаётся старый путь. Для Google id файла не меняется. Яндекс Диск ищет файл документа по `DocID` в целевой папке и принимает его как уже перенесённый (`yadisk.Place`, комментарий к `Storage.Place`), так что повтор не превращается в `missing`.

## Корзина

```mermaid
flowchart TD
    D["Delete: удалить строку"]
    L{"файл жив в облаке?"}
    A{"это активное облако?"}
    J["задача storage_trash в той же транзакции"]
    K["RemoteKept: файл остался, сообщение"]
    T["TrashRemote: в корзину облака"]
    F{"нет доступа или 5 попыток?"}
    D --> L
    L -->|"нет"| X["готово"]
    L -->|"да"| A
    A -->|"да"| J --> T --> F
    A -->|"нет"| K
    F -->|"да"| K
```

Файл отправляется в корзину облака, не удаляется насовсем. Уже исчезнувший файл — успех. Задача несёт `remote_id` и провайдера: строки к этому моменту уже нет.

## Подметальщик и очистки

| Задача | Интервал | Что делает |
|---|---|---|
| `sweep_uploads` | 10 мин, и при старте | `pending`/`uploading` старше 30 мин → снова задача; старше 24 ч → `failed` (`unavailable`) и сообщение. То же для `sync_status = pending`: задача или `failed`. До 100 документов за проход. Только пользователи, у которых выбранное облако подключено. |
| `purge_pending` | 1 ч, и при старте | Удаляет документы без категории и закрытые статус-сообщения с истёкшим сроком. |
| `purge_users` | 24 ч | Удаляет насовсем мягко удалённых пользователей (данные бота — каскадом), старые события и связи обратной связи. |
| `purge_oauth_states` | 24 ч | Удаляет просроченные `oauth_states`. |

Сроки хранения — [model.md](model.md#хранение-и-очистка).

Повторная постановка не трогает `updated_at`: часы «завис с» продолжают идти, а живая задача выгрузки дедуплицируется. `MarkUploading` тоже не двигает `updated_at`, поэтому документ, роняющий каждую попытку, всё равно станет `failed` через 24 ч.

## Подключение облака (OAuth)

```mermaid
sequenceDiagram
    participant U as Пользователь
    participant T as telegram
    participant O as platform/oauth
    participant DB as Postgres
    participant P as Google или Яндекс
    participant S as Service
    U->>T: «☁️ Продолжить»
    T->>O: AuthURL: state + PKCE → oauth_states (10 мин)
    U->>P: согласие в браузере
    P->>O: callback: code + state
    O->>DB: TakeState (одноразово), проверка срока и провайдера
    O->>P: обмен code (с verifier)
    O->>DB: SaveIntegration: зашифрованный refresh token + выбор облака
    O->>S: OnConnected → OnStorageConnected
    S-->>T: «<облако> подключён ✅», экран /settings, предложение загрузить
    S-->>T: или отказ (ErrStorageBusy): сообщение, почему облако не подключено
    O-->>U: редирект на t.me/<бот>
```

- `SaveIntegration` в одной транзакции сохраняет интеграцию и выбор облака; переходы статусов и правило выбора — [model.md](model.md#integrationsstatus).
- `OnStorageConnected`: если выбрано другое облако — новое сразу отключается (`ErrStorageBusy`). `telegram.NotifyConnected` объясняет отказ: выбранное облако работает — «сначала отключи его в /settings»; потеряло доступ (между `SaveIntegration` и проверкой) — кнопки «🔌 Отключить» и под ней «☁️ Переподключить облако» (не собралась ссылка на согласие — только «🔌 Отключить», без совета подключить заново); выбор уже снят — только лог. Иначе сбрасывается кеш папок этого облака: аккаунт мог смениться.
- Любой сбой (отказ, чужой или протухший state, нет refresh token) — лог с причиной и тот же редирект в бота.

**Если процесс упал после `SaveIntegration`, до уведомления:** интеграция сохранена `active`, сообщения нет, кеш папок не сброшен. Если другое облако было активно, новое остаётся `active`, но не выбранным: бот им не пользуется.

## Отключение и удаление данных

```mermaid
flowchart TD
    D["Disconnect"]
    D1["провайдер: отзыв best-effort; локально disconnected, выбор облака снят"]
    D2["отмена задач upload_document"]
    D3["pending и uploading → none"]
    X["DeleteAllData"]
    X1["отзыв всех облаков: локально revoked"]
    X2["отмена всех задач пользователя"]
    X3["DeleteUserData: одна транзакция, мягкое удаление"]
    X4["purge_users: удаление насовсем"]
    D --> D1 --> D2 --> D3
    X --> X1 --> X2 --> X3 --> X4
```

- Задачи sync и trash при отключении остаются: их воркеры видят отключение и ставят `failed` или сообщают, что файл остался.
- Ошибка провайдера при отзыве не мешает удалению: оно проходит, ошибка возвращается как `ErrRevokeIncomplete`; адаптер считает это успехом и пишет предупреждение в лог.
- `DeleteUserData` удаляет документы, папки, интеграции, статус-сообщения, настройки, события и связи обратной связи, очищает `source` и `first_start_at`, ставит `deleted_at`.

**Если процесс упал посреди `Disconnect`:** интеграция уже `disconnected`, выбор снят — оставшиеся задачи выгрузки молча вернут документы в `none`.

**Если процесс упал посреди `DeleteAllData`, до `DeleteUserData`:** облака отозваны, данные на месте; повторное «Удалить мои данные» доводит удаление.

## Обратная связь

```mermaid
sequenceDiagram
    participant U as Пользователь
    participant T as telegram
    participant FC as Чат обратной связи
    participant DB as Postgres
    U->>T: /feedback или кнопка, затем сообщение
    T->>DB: CheckFeedback: лимит обращений
    T->>FC: шапка + копия сообщения
    T->>DB: RecordFeedback: id сообщений → пользователь
    FC->>T: реплай команды
    T->>DB: FeedbackAuthor
    T->>U: «Ответ от команды Most:» + копия
    T->>FC: «Доставлено» или причина
```

Текст и файлы не проходят через базу: бот копирует сообщения (`copyMessage`, альбом — `copyMessages`). Альбом — одно обращение.

**Если процесс упал после копирования, до `RecordFeedback`:** команда видит сообщение, но ответ на него не найдёт пользователя (`textFeedbackNotFound`).

## Очередь

- Один River-queue `drive_upload` с `MaxWorkers: 1` для `upload_document`, `storage_sync`, `storage_trash`. Один воркер — условие корректности безусловных обновлений статусов.
- Периодические задачи — в очереди по умолчанию (5 воркеров).
- `upload_document` уникальна по аргументам среди живых состояний: повторная вставка, пока выгрузка в очереди или идёт, пропускается.
- `storage_sync` намеренно не уникальна: уникальность покрывала бы и running, и правка во время синхронизации потерялась бы. Воркер идемпотентен, лишний запуск — no-op.
- До 5 попыток, таймаут задачи 5 мин, зависшую задачу River снимает через 10 мин.

## Где в коде

- Выгрузка: `docsbot/service_intake.go` (`ChooseCategory`), `service_backup.go` (`Backup`, `SweepStuckUploads`, `RetryBackup`, `TransferSaved`, `RetryFailed`), `jobs/upload.go`.
- Синхронизация и корзина: `docsbot/service_sync.go` (`SyncRemote`, `TrashRemote`, `sweepStuckSyncs`), `service_catalog.go` (`Rename`, `Recategorize`, `Delete`, `OpenCard`), `jobs/sync.go`, `jobs/trash.go`.
- Транзакции строка + задача: `docsbot/postgres/documents_sync.go`, `documents_upload.go`, `jobs/queue.go`.
- Очистки: `jobs/sweep.go`, `jobs/purge_pending.go`, `platform/jobs/purge.go`, `purge_oauth.go`.
- OAuth: `platform/oauth/oauth.go` (`AuthURL`), `callback.go`, `revoke.go`; `docsbot/postgres/oauth.go`; `docsbot/service_settings.go` (`OnStorageConnected`, `Disconnect`, `DeleteAllData`); `telegram/connect.go`.
- Обратная связь: `telegram/feedback.go`, `feedback_send.go`, `feedback_reply.go`; `docsbot/service_feedback.go`.

# Архитектура

Из чего состоит процесс `docsbot`, как в нём проходит апдейт Telegram и где живёт состояние.
Читать перед изменением пакетов, портов, проводки в `cmd/docsbot` или памяти адаптеров.
Фоновые потоки (выгрузка, синхронизация, очистки, OAuth) — в [flows.md](flows.md), таблицы и статусы — в [model.md](model.md).

```mermaid
flowchart LR
    TG["Telegram"]
    BR["Браузер"]
    subgraph P["процесс docsbot"]
        WH["приём апдейтов: webhook или polling"]
        CB["OAuth callback"]
        WEB["страницы: /, /privacy, /terms"]
        WK["воркеры River"]
    end
    PG[("Postgres: данные и очередь River")]
    GD["Google Диск"]
    YD["Яндекс Диск"]
    TG -->|"апдейты"| WH
    WH -->|"ответы через Bot API"| TG
    BR -->|"code + state"| CB
    BR --> WEB
    WH --> PG
    CB --> PG
    WK <--> PG
    WK -->|"скачать файл"| TG
    WK -->|"загрузить, перенести, в корзину"| GD
    WK --> YD
```

## Как работает

### Система

Один процесс: приём апдейтов Telegram (`TELEGRAM_MODE`: webhook или long polling), HTTP-сервер (OAuth callback каждого облака, публичные страницы `docsbot/web`, `GET /healthz`, `GET /readyz`) и воркеры River. Всё состояние, включая очередь задач, — в Postgres. Файлы хранятся в Telegram (`tg_file_id`); при подключённом облаке воркер скачивает файл из Telegram и загружает его на Google Диск или Яндекс Диск пользователя.

`platform/tg` управляет запуском обоих ботов и общей очередью апдейтов из webhook и long polling. В webhook-режиме платформа проверяет секрет, отвечает 401 при несовпадении и отправляет 200 после приёма апдейта в очередь в памяти (при падении процесса принятый апдейт может потеряться). Тело ограничено 1 МиБ, таймауты HTTP — 2 с на заголовки, 5 с на чтение запроса целиком, 45 с на запись ответа и 30 с простоя соединения. На callback OAuth выделено 30 с плюс до 10 с на очистку попытки. Для обоих режимов ожидание места в очереди ограничено 250 мс: webhook получает 503 при отказе, polling повторяет получение с паузой и не подтверждает отвергнутые апдейты. Для pre-checkout есть отдельная очередь и воркеры, при polling pre-checkout принимаются первыми. По SIGTERM платформа прекращает приём апдейтов (см. [проверки готовности](operations.md#проверки-готовности-railway)) и останавливает HTTP. Принятые апдейты продолжают обрабатываться, включая уже начатые обработчики. В Most Files после них останавливается River. На остановку отведено 10 секунд.

### Обработка файлов

`platform/admission` выделяет один слот на тяжёлую операцию до первого скачивания, от чтения входа до выдачи результата. В Most Files один экземпляр бюджета передаётся сервису (облачные upload и замена содержимого) и конвертеру Telegram (включая проверку PDF и метаданные). Конвертер резервирует пользователя до ожидания блокировки диалога, берёт слот перед началом обработки конкретного шага, а при отказе сохраняет исходный шаг. Скачать файл через конвертер без активного слота нельзя. River при нехватке ресурсов откладывает работу на 5 секунд без расходования попытки. В Most Stickers тот же механизм используется для чтения размера, стикера и мозаики. Допуск пользователя резервируется до ожидания блокировки его пака, а общий слот берётся только после получения блокировки. Для нового входа обработки, в том числе будущего Most Tools, нужно передать общий экземпляр бюджета процесса на весь путь от скачивания до отправки результата. Автономные вызовы библиотеки `convert` без внешнего допуска используют её собственный ограничитель; такие вызовы допустимы только вне этих путей.

Пользователь может иметь одну выполняемую или ожидающую тяжёлую операцию; лимит всплеска учитывает стоимость: одиночная стоит 1, пакетная или очистка метаданных — 3, а запас восполняется на 1 за 5 секунд до 24. Четыре места в очереди ждут не дольше 3 секунд. Карта пользователей хранит до 4096 записей и удаляет неактивные по истечении 10 минут при следующем запросе. В ней нет медиа. Если декодер продолжает работу после отмены, ссылка горутины удерживает слот до её фактического выхода; следующий шаг под той же заявкой не ждёт второй слот. При ожидании сообщения пользователя заявка уже освобождена. Перезапуск очищает только ограничители, данные каталога и оплаченный доступ сохраняются.

Операционные границы, измерения и откат — в [operations.md](operations.md#ресурсы-обработки-файлов).

### Стек

| Что | Чем |
|---|---|
| Telegram | `github.com/go-telegram/bot` |
| БД | PostgreSQL, `pgx`, запросы через `sqlc`, миграции `goose` |
| Очередь задач | River (на той же Postgres) |
| OAuth | `golang.org/x/oauth2` |
| PDF и изображения | `pdfcpu`, `go-pdf/fpdf`, `golang.org/x/image`, `bep/imagemeta` |
| Тесты | `testify`, `testcontainers-go` |

Google Диск и Яндекс Диск вызываются по HTTP своими клиентами (`internal/platform/gdrive`, `internal/platform/yadisk`), без SDK.

### Слои и пакеты

Полный граф импортов — [generated/packages.md](generated/packages.md).

| Слой | Пакеты | Что делает |
|---|---|---|
| Домен | `internal/docsbot` | Сущности, `Service` со сценариями, порты в `ports.go`, `Reply`-типы |
| Входящие адаптеры | `docsbot/telegram` (+ `telegram/converter` для конвертера файлов), `docsbot/jobs`, `docsbot/web` | Хендлеры и рендер, воркеры River, публичные страницы (нужны для верификации Google OAuth) |
| Исходящие адаптеры | `docsbot/postgres` | Реализация портов поверх `sqlc` (`Documents`, `StatusMessages`, `Users`, `OAuthStore`, `FolderCache`, `Events`, `Feedback`) |
| Платформа | `internal/platform/*` | Общее для всех ботов; `platform/stars` — протокол платежей Stars без I/O, фикстуры к нему — `platform/stars/starstest`; `platform/feedback` — поток обратной связи поверх `platform/tg` (маршрутизация, хранение ссылок, тексты и источники остаются у бота) |
| Проводка | `cmd/docsbot` | Ручная сборка зависимостей, адаптеры облаков к доменному `Storage` |
| Фейки | `docsbot/docsbottest` | Фейки портов, только для `_test.go` |

Кто кого импортирует (облегчённый гексагон: домен знает только себя и свои интерфейсы; Telegram, Postgres, облака — адаптеры). Проверяет `depguard` (`.golangci.yml`) в `make lint`:

| Пакет | Может импортировать | Не может |
|---|---|---|
| `internal/docsbot` (домен) | stdlib и пакеты без I/O | адаптеры бота, `platform/tg`, `platform/db`, `platform/gdrive`, `platform/yadisk`, `platform/oauth`, `platform/convert`, внешние SDK (`pgx`, River, `go-telegram/bot`) |
| `internal/docsbot/<adapter>` | домен, `platform/*`, SDK | другой бот |
| входящие адаптеры (`docsbot/telegram`, `docsbot/web`, `docsbot/jobs`) и `docsbot/postgres` | — | друг друга: связь через порты домена, у `jobs` и `postgres` — через `postgres.JobInserter` |
| `internal/docsbot/docsbottest` | домен | — ; импортируется только из `_test.go` |
| `internal/platform/*` | stdlib, SDK, другие `platform/*` | любой бот |
| `internal/platform/stars` | stdlib | SDK, другие `platform/*`: его импортирует домен бота |
| `internal/platform/stars/starstest` | `stars`, SDK | — ; импортируется только из `_test.go` |
| `cmd/<bot>` | свой бот, `platform/*`, SDK | другой бот |

Второй бот, `internal/stickerbot` (Most Stickers), устроен так же: домен с портами, адаптеры `telegram`, `postgres`, `imaging`, фейки `stickerbottest`, проводка `cmd/stickerbot`. Данные, включая своих пользователей (`stickerbot/postgres.Users` реализует `tg.Users`), — в своей схеме Postgres со своими миграциями ([model.md](model.md#таблицы)). Маршрутизация Most Stickers: команды → служебные сообщения об оплате и `pre_checkout_query` → режим обратной связи → реплаи команды в чате поддержки → кнопки `st:` → стикеры, прочие медиа, картинки, текст. Правила `stickerdomain`, `stickerinbound`, `stickerpostgres`, `stickerbottest`, `docsbotalone`, `stickerbotalone` в `.golangci.yml` держат те же границы и не дают ботам и их `cmd/<bot>` импортировать друг друга. Продукт и решения — [products/most-stickers.md](products/most-stickers.md).

Платежи Stars: домен бота проверяет заказ и читает факты платежа через `platform/stars` (правила `stickerdomain` и `stars`), транспорт — `tg.Stars` и `tg.PaymentCharge` в `platform/tg`, фикстуры — `starstest` (правило `starstest`). Протокол — [flows.md](flows.md#платежи-stars-общий-протокол).

Интерфейс объявляет потребитель: `docsbot.Repo`, `Storage`, `FileSource` — в домене; `tg.Users` — в `platform/tg`; `feedback.Store`, `feedback.Tracker` — в `platform/feedback`; `telegram.Authorizer` — в адаптере Telegram; `postgres.JobInserter` — в `postgres`.

### Путь апдейта

```mermaid
flowchart TD
    U["апдейт Telegram"]
    MW["middleware platform/tg"]
    R["telegram.Register: первый подходящий хендлер"]
    S["docsbot.Service: сценарий"]
    PT["порты: Repo, Storage, Uploads, Syncs"]
    RP["Reply или данные экрана"]
    RD["рендер: тексты и кнопки"]
    SN["tg.Sender"]
    U --> MW --> R --> S --> PT
    S --> RP --> RD --> SN
```

1. **Middleware** (`tg.New`, по порядку): `recoverPanic` → `withTimeout` (2 мин на апдейт; без срока только экспорт — `/export` и кнопка «Прислать все», `telegram.IsExport`) → `privateOnly` (группа — уведомление и выход; в чате обратной связи пропускаются только реплаи не-команды; inline-апдейты проходят; служебные сообщения об оплате и возврате (`successful_payment`, `refunded_payment`) проходят из любого чата, бот из него не выходит, а обработчик отвечает плательщику в личку) → `logUpdate` (только id и вид апдейта) → `ensureUser` (upsert пользователя, внутренний id в `ctx`; для inline — только поиск, незнакомец не создаётся; `pre_checkout_query` идёт без пользователя, чтобы уложиться в 10 с Telegram; `successful_payment` и `refunded_payment` создают отправителя даже из группы, а при ошибке хранилища всё равно доходят до обработчика без id — звёзды уже перешли, нужен charge id).
2. **Маршрутизация** (`telegram.Register`, выигрывает первый): команды ([меню](generated/commands.md) и `/export`) → режим обратной связи → реплаи команды в чате обратной связи → конвертер (`/convert`, `/cancel`, его кнопки и сообщения сессии) → inline-запросы и выбранные inline-результаты → кнопки `d:` → неподдерживаемые медиа → файлы → любой текст (поиск). Команда выводит пользователя из режима обратной связи (`leavingFeedback`).
3. **Сценарий**: хендлер вызывает метод `docsbot.Service` (`Receive`, `ChooseCategory`, `OpenCard`, …). Сервис ходит только в порты.
4. **Ответ**: сервис возвращает смысл (`NeedCategory`, `Saved`, `AlreadySaved`, `RateLimited`, `Card`, `Catalog`, …), адаптер выбирает текст из `texts.go` и клавиатуру (`render.go`, `card.go`, `keyboards.go`, `status_render.go`).

Фоновые воркеры (`docsbot/jobs`) зовут те же методы сервиса и сообщают итог пользователю через `telegram.Notifier`.

### Проводка `cmd/docsbot`

- `main.go`: конфиг → логгер → пул Postgres → миграции → `jobs.NewInserter` (только вставка задач) → `docjobs.NewQueue` → адаптеры `postgres` → `tg.New` → облака → `docsbot.NewService` → `telegram.Register` → `telegram.NewNotifier` → регистрация воркеров и периодических задач → `jobs.New` с очередью `drive_upload` ([очередь](flows.md#очередь)) → HTTP-маршруты → старт очереди, сервера и приёма апдейтов. Inserter создаётся до воркеров, чтобы репозиторий мог ставить задачи и отменять ожидающие выгрузки в своей транзакции без цикла зависимостей.
- `clouds.go`: `newClouds` собирает `oauth.Service` и `docsbot.Storage` для Google Диска и, если настроен, Яндекс Диска; `registerCallbacks` вешает callback каждого провайдера. `chosenAuth` реализует `telegram.Authorizer` для ссылок «Переподключить облако»: ведёт к согласию выбранного облака (`docs_settings.storage_provider`), при отсутствии выбора — к Google. Колбэк `OnConnected` и сервис ссылаются друг на друга, поэтому замыкание читает `svc` только при подключении облака, после старта.
- `storage.go`: `gdriveStorage` и `yadiskStorage` реализуют `docsbot.Storage` (общая часть подключения — `oauthConn`). Яндекс дополнительно реализует `IndependentStorage`: подготовка ссылки и отправка байтов разделены записью резервирования через `Repo` ([поток](flows.md#проверка-копии-на-яндекс-диске)). `storageErr` переводит ошибки `gdrive`, `yadisk`, `oauth` в доменные: `ErrStorageRevoked`, `ErrStorageDisconnected`, `ErrStorageFull`, `ErrRemoteMissing`.

### Отправка сообщений

Адаптер Telegram пишет в Bot API только через `tg.Sender`: он трассирует вызов, классифицирует ошибку и логирует её один раз. Обычные методы (`Send`, `Edit`, `Delete`, `Answer`, …) сами логируют сбой; `Try*` возвращают ошибку вызывающему. 403 — `tg.IsBlocked` (пользователь заблокировал бота, логируется на Info без содержимого); «message is not modified» — не ошибка. Транспортная ошибка теряет URL запроса, потому что в нём токен бота.

### Состояние в памяти

Всё, что не в Postgres, — память процесса; байты файлов в ней не хранятся ([security.md](security.md#что-храним-и-чего-не-храним)). Потеря при рестарте безвредна; это проверяют `telegram/restart_test.go`, `platform/feedback/restart_test.go` и тесты конвертера.

| Что | Где | TTL | Что теряется при рестарте |
|---|---|---|---|
| Ожидание нового названия | `telegram` `renames` | 5 мин | следующий текст обработается как поиск |
| Подтверждение «УДАЛИТЬ» | `confirms` | 2 мин | слово не удалит данные, нужно нажать кнопку снова |
| Последний поиск | `searches` | 10 мин | «Назад» из карточки не вернёт к результатам |
| Откуда открыта карточка | `origins` | 30 мин | «Назад» теряет путь |
| Сообщение /settings | `settingsMsgs` | 24 ч | после OAuth экран не перерисуется, придёт только сообщение |
| Режим обратной связи и альбом обращения | `platform/feedback` `Desk`: `pending`, `groups`, `albums` | 10 мин, 1 мин, 1,5 с после последней части | следующее сообщение обработается как обычно; несобранный альбом не уйдёт |
| Платежи, предложенные в `/paysupport` (Most Stickers) | `stickerbot/telegram` `receipts` | 10 мин | кнопка платежа ответит «Список платежей устарел…», `/paysupport` нужно отправить снова |
| Сборка альбома | `albumBuffer` | 1,5 с после последней части | вопрос о категории не придёт; документы уже в БД |
| Сессии конвертера, токены кнопок | `converter` `sessionStore`, `tokenMap` | 15 мин | `/convert` нужно начать заново |
| Access token облака | `platform/oauth` `tokenCache` | до истечения токена минус минута, 1000 записей | один лишний refresh |
| Проверка файла в облаке | `docsbot.Service` `checks` | 1 мин | лишняя проверка при открытии карточки |
| Последнее «Переподключить облако» | `telegram.Notifier` `revokedAt` | 10 мин | напоминание придёт ещё раз |
| Время последней правки статус-сообщения | `telegram.Notifier` `lastEdit` | 1 мин | одна правка без паузы в 1 с |
| Идущий экспорт пользователя | `telegram` `exports` | до конца экспорта | второй `/export` не будет отклонён |
| Последний результат экспорта и использованные кнопки запуска | `telegram` `exportProgress`, `exportStarts` | 24 ч | частичное продолжение потеряно, см. [Экспорт](products/most-files.md#экспорт) |

`tg.TTLMap` удаляет просроченное при каждой записи и держит не больше `tg.MaxStoreEntries` (10 000) записей, вытесняя самую старую. Сессий конвертера тоже не больше 10 000: сверх лимита новая не открывается.

## Инварианты

- Инварианты данных (фильтр по `user_id`, `meta_version`, CHECK и уникальные ключи) — [model.md](model.md#инварианты); `events.props` — [security.md](security.md#продуктовые-события).
- Одно облако за раз: выбор — `docs_settings.storage_provider`; попытка второго облака при активном первом отклоняется в транзакции финализации ([поток OAuth](flows.md#подключение-облака-oauth)).
- Изменение строки и постановка задачи — одна транзакция (`postgres.inTx` + `JobInserter`): `SaveChosen`, `RetryUpload`, `StartGroupedUpload`, `SetTitle`, `SetCategory`, `ReplaceContent`, `MarkBackedUp`, `RetrySync`, `DeleteDocument`.
- Безусловные обновления статусов (комментарии в `queries/documents.sql`) корректны только при одном воркере очереди облаков — [flows.md](flows.md#очередь).
- Байты файлов — [security.md](security.md#что-храним-и-чего-не-храним).

## Где в коде

- Проводка: `cmd/docsbot/main.go`, `clouds.go` (`newClouds`, `chosenAuth`), `storage.go` (`storageErr`).
- Middleware и отправка: `internal/platform/tg/middleware.go`, `sender.go`, `ttlmap.go`, `tg.go` (`New`, `Download`, `webhookHandler`).
- Маршрутизация и рендер: `internal/docsbot/telegram/telegram.go` (`Register`, `Commands`), `docs.go`, `render.go`, `stores.go`, `notifier.go`.
- Домен: `internal/docsbot/service.go` (константы и лимиты), `ports.go`, `reply.go`.
- Транзакции: `internal/docsbot/postgres/tx.go` (`inTx`), `jobs.go` (`JobInserter`), `documents_sync.go`.
- Очередь: `internal/platform/jobs/jobs.go`, `internal/docsbot/jobs/queue.go`.

Облачные вызовы Most Files передают ожидаемое поколение подключения через контекст в адаптеры OAuth и Postgres. Задания загрузки и корзины сохраняют провайдера и поколение. Контракт и восстановление — [flows.md](flows.md#аккаунт-облака).

# Code conventions — Most

Как пишется Go-код ботов Most. Читать перед первой задачей и при сомнении «куда это положить и как назвать».
Жёсткие правила и правила кода — в [CLAUDE.md](../CLAUDE.md) (Hard rules, Code rules): здесь только то, как их выполнять. Слои, пакеты и кто кого импортирует — [architecture.md](architecture.md#слои-и-пакеты).

## 1. Домен

Файлы домена: сущности (`document.go`, `category.go`, `status.go`), ошибки (`errors.go`), ответы (`reply.go`), порты (`ports.go`), юзкейсы (`service*.go` по темам).

- **Порт** — ровно те методы, что нужны домену (Hard rule 3). Несколько записей атомарно — один метод порта (Code rule 5):

  ```go
  // SaveChosen сохраняет документ и в той же транзакции ставит задачу загрузки.
  SaveChosen(ctx context.Context, c SaveChoice) (title string, saved bool, err error)
  ```

- **Юзкейс** — метод одного `Service`. Ветвящийся возвращает `Reply`: смысл ответа, не кнопки. Юзкейс с одним исходом возвращает свой конкретный тип:

  ```go
  func (s *Service) Receive(ctx context.Context, in IncomingFile) (Reply, error)
  func (s *Service) ChooseCategory(ctx context.Context, user UserID, id DocumentID, cat Category) (Saved, error)
  ```

- **`Reply`** — структура в `reply.go` с методом `isReply()`: `NeedCategory{Doc}`, `AlreadySaved{Doc}`, `QuotaExceeded{}`. Отказ по лимиту — `Reply`, а не ошибка.
- **Ошибка ввода** — sentinel-ошибка домена (`ErrUnknownCategory`, `ErrNotFound`), а не `Reply`.

## 2. Поток запроса

Образец формы — `Service.Receive` и `internal/docsbot/telegram/docs_intake.go`:

1. Хендлер собирает вход (`IncomingFile`) и зовёт один метод сервиса.
2. Сервис решает и ходит только в порты; проверка и запись, которые нельзя разделить, — один метод порта (`Repo.Admit`: дубликат, лимиты, вставка).
3. Хендлер выбирает экран по типу `Reply`.
4. Долгая работа (загрузка в облако) — задача River, вне запроса.

Весь путь апдейта — [architecture.md](architecture.md#путь-апдейта), сохранение и загрузка — [flows/files-saving.md](flows/files-saving.md#сохранение-и-выгрузка).

## 3. Сборка зависимостей

`cmd/<бот>/main.go` собирает всё конструкторами `New…`, `main` только вызывает `run` и печатает ошибку. Новая зависимость домена — поле в `docsbot.Ports` и строка в `main.go`. Порядок сборки — [architecture.md](architecture.md#проводка-cmddocsbot).

## 4. Именование

| Что | Как | Пример |
|---|---|---|
| Пакеты | коротко, единственное число, без `_` | `docsbot`, `gdrive`, `oauth` |
| Файлы | `snake_case.go`, по сущности или теме | `document.go`, `service_intake.go` |
| Конструкторы | `New` / `NewXxx` | `docsbot.NewService`, `postgres.NewDocuments` |
| Интерфейсы | по роли, без префикса `I` | `Storage`, `Repo`, `Uploads` |
| Ошибки | `ErrXxx` для sentinel, `XxxError` для типов | `ErrNotFound`, `RateLimitedError` |
| Без повторов | имя пакета — часть имени | `docsbot.Service`, не `docsbot.DocsService` |
| Сокращения | заглавными целиком | `UserID`, `DocumentID`, `URL` |
| Получатель | 1–2 буквы, одинаково везде | `func (s *Service)` |
| Фейки портов | `Fake` + порт | `docsbottest.FakeRepo`, `FakeStorage` |

## 5. Комментарии

Правило — Code rule 1. Как именно:
- Сначала понятное имя, потом комментарий.
- Doc-комментарий на каждом экспортируемом имени, начинается с имени, одно-два предложения (проверяет `revive`).
- В каждом пакете — `doc.go` с описанием пакета: отдельного списка пакетов в документации нет.
- Поясняй неочевидное: инварианты, обход багов библиотек, причину решения, исключение из правила.
- Закомментированный код не оставляем.

## 6. Ошибки

Правила — Hard rule 5, Code rule 8. Как именно:
- Возвращаем `error`, не паникуем; `panic` — только ошибка программиста.
- Контекст обёртки — что делали: `fmt.Errorf("load document: %w", err)`; проверяем `errors.Is` / `errors.As`.
- Доменные ошибки — в `errors.go`. Перевод в адаптере: `pgx.ErrNoRows` → `docsbot.ErrNotFound` (`notFoundOr` в `postgres/documents.go`).
- Что показать пользователю, решает адаптер канала по доменной ошибке; текст ошибки Go пользователю не показываем.

## 7. context и таймауты

Правила — Hard rule 4, Code rule 7. Как именно:
- Таймаут на внешний вызов ставит адаптер: `context.WithTimeout` вокруг запроса или `http.Client` с `Timeout`.
- Запись, которая должна пережить отмену запроса, — `context.WithoutCancel` плюс свой таймаут, с комментарием почему.
- Остановка: `signal.NotifyContext` в `main`, воркеры выходят по `ctx.Done()`. Горутина без способа остановки — баг.

## 8. Конфиг, логи, БД

- **Конфиг** — только env, читает его только `platform/config` и отдаёт типизированный struct; пакеты получают поля через конструктор. Список — [generated/env.md](generated/env.md).
- **Логи** — `log/slog`, JSON, ключ-значение: `log.InfoContext(ctx, "data deleted", "user_id", user)`. Что нельзя логировать — [security.md](security.md#логи).
- **Запросы** — Hard rule 6. Транзакцию открывает только `inTx` (`postgres/tx.go`), задачу в ней ставит `JobInserter` (`postgres/jobs.go`, реализует `docsbot/jobs.Queue`): адаптер передаёт ему `tx`.
- **`UPDATE` статуса** — с условием на состояние, из которого переход допустим, и с проверкой числа строк, если от него зависит следующий шаг. Воркеров и процессов может быть несколько ([очередь](flows/queue.md#очередь)), и запоздавшая задача не должна перетереть итог. Причину условия пишет комментарий у запроса.

## 9. Тесты

Команды — `make help`. Что под ними:

- **unit** (`make test`): домен с фейками `docsbottest`, `platform/*`, адаптеры без сети. Порядок случаен — тест не зависит от соседей, общее состояние пакета только для чтения.
- **integration** (`make test-int`): адаптеры и настоящий Postgres, файлы с `//go:build integration`. Образец — `internal/platform/db/dbtest/dbtest_integration_test.go`.
  - Пакет добавляет `main_integration_test.go` с `func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }`: один контейнер на пакет, миграции применяются один раз к шаблонной базе.
  - `dbtest.New(t)` создаёт отдельную базу на тест и удаляет её в `t.Cleanup`.
  - Фоновую работу ждём `require.Eventually` по состоянию в БД, не `time.Sleep`.
- **покрытие** (`make test-cover`): сводка по пакетам и `coverage.out`.
- **e2e**: локальные сценарии Most Files и Most Stickers с реальными Telegram и облаком — [tests/e2e/README.md](../tests/e2e/README.md).

Как писать:

- **Table-driven**: случай — строка таблицы, `t.Run`, свежий фейк на каждый случай. Образец — `TestService_Receive_limits` в `service_intake_test.go`.
- **Ассерты** — `testify/require`. `assert` — только в горутинах и в `EventuallyWithT`: `require` останавливает лишь горутину самого теста.
- **Фикстуры** — хелперы с `t.Helper()` и `t.Cleanup()`.
- Если в директории все `.go`-файлы под build-тегом, нужен нетеггированный `doc.go`, иначе `go test ./...` падает.

## Где в коде

- Образец юзкейса — `internal/docsbot/service_intake.go` (`Receive`, `ChooseCategory`), рендер — `internal/docsbot/telegram/docs_intake.go`.
- Порты и ответы — `internal/docsbot/ports.go`, `reply.go`; фейки — `internal/docsbot/docsbottest`.
- Транзакции — `internal/docsbot/postgres/tx.go`, `jobs.go`.
- Сборка — `cmd/docsbot/main.go`; правила линтеров — `.golangci.yml`.

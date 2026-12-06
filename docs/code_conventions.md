# Code conventions — Most

Как пишется Go-код ботов Most. Читать перед первой задачей и при сомнении «куда это положить и как назвать».
Жёсткие правила и правила кода — в [CLAUDE.md](../CLAUDE.md) (Hard rules, Code rules); здесь они не повторяются, только поясняются примерами. Слои и пакеты — [architecture.md](architecture.md).

```mermaid
flowchart LR
    TGH["docsbot/telegram, jobs, web"] -->|"вызывает"| SVC["docsbot.Service"]
    SVC --> PORTS["ports.go: интерфейсы"]
    SVC -->|"Reply"| TGH
    PG["docsbot/postgres"] -.->|"реализует"| PORTS
    CL["platform/gdrive, platform/yadisk"] -.->|"реализует"| PORTS
    MAIN["cmd/docsbot"] -->|"собирает"| SVC
```

## 1. Зависимости

Облегчённый гексагон: домен знает только себя и свои интерфейсы; Telegram, Postgres, облака — адаптеры.

| Пакет | Может импортировать | Не может |
|---|---|---|
| `internal/docsbot` (домен) | stdlib и пакеты без I/O | адаптеры бота, `platform/tg`, `platform/db`, `platform/gdrive`, внешние SDK |
| `internal/docsbot/<adapter>` | домен, `platform/*`, SDK | другой бот |
| `internal/docsbot/docsbottest` | домен | — ; импортируется только из `_test.go` |
| `internal/platform/*` | stdlib, SDK, другие `platform/*` | любой бот |
| `cmd/<bot>` | всё | — |

Проверяет `depguard` в `make lint`.

## 2. Домен

Файлы домена: сущности (`document.go`, `category.go`, `status.go`), ошибки (`errors.go`), ответы (`reply.go`), порты (`ports.go`), юзкейсы (`service*.go` по темам).

**Порты** объявляет домен — ровно те методы, что ему нужны. Несколько записей атомарно — один метод порта:

```go
// ports.go
type Storage interface {
	Connected(ctx context.Context, user UserID) (bool, error)
	Upload(ctx context.Context, user UserID, in StorageUpload) (RemoteFile, error)
	// ...
}

// Uploads writes a document's upload state together with its cloud upload job.
type Uploads interface {
	SaveChosen(ctx context.Context, c SaveChoice) (saved bool, err error)
	RequeueUpload(ctx context.Context, user UserID, id DocumentID) error
	RetryUpload(ctx context.Context, user UserID, id DocumentID) (queued bool, err error)
	StartGroupedUpload(ctx context.Context, g GroupedUpload) (id StatusMessageID, ok bool, err error)
}
```

**Юзкейсы** — методы одного `Service`. Ветвящийся юзкейс возвращает `Reply` — смысл ответа, не кнопки; юзкейс с одним исходом — свой конкретный тип:

```go
func (s *Service) Receive(ctx context.Context, in IncomingFile) (Reply, error)
func (s *Service) ChooseCategory(ctx context.Context, user UserID, id DocumentID, cat Category) (Saved, error)
```

```go
// reply.go — адаптер канала сам решает, как это нарисовать
type Reply interface{ isReply() }

type NeedCategory struct{ Doc Document }
type AlreadySaved struct{ Doc Document }
type Saved struct {
	Doc        Document
	OfferDrive bool
	Already    bool
	First      bool
}
type TooManyPending struct{}
type RateLimited struct{}
type QuotaExceeded struct{}
```

Ошибки ввода — sentinel-ошибки домена (`ErrUnknownCategory`, `ErrNotFound`), а не `Reply`.

## 3. Поток запроса

Образец формы — `Service.Receive` и `internal/docsbot/telegram/docs_intake.go`.

```mermaid
sequenceDiagram
    participant H as docsbot/telegram
    participant S as docsbot.Service
    participant R as postgres.Documents
    H->>S: Receive(ctx, IncomingFile)
    S->>R: DocumentByFileUniqueID: ErrNotFound
    S->>R: IntakeStats, затем CreateDocument
    S-->>H: NeedCategory{Doc}
    H->>H: сообщение с кнопками категорий
    H->>S: ChooseCategory(ctx, user, id, cat)
    S->>R: Uploads.SaveChosen: одна транзакция
    R->>R: документ saved + задача upload в River
    S-->>H: Saved{Doc}
```

- Тот же файл ещё раз — `Receive` отвечает `AlreadySaved` (или снова `NeedCategory`, если категория не выбрана).
- Лимиты — `QuotaExceeded`, `RateLimited`, `TooManyPending`, файл не сохраняется.
- Облако не подключено — `SaveChosen` с `BackupNone`, задачи нет.
- Загрузку в облако делает воркер `docsbot/jobs` вне запроса.

## 4. Сборка зависимостей

Без DI-фреймворков: `cmd/docsbot/main.go` собирает всё конструкторами `New…`.

```go
func run() error { // main вызывает run и печатает ошибку
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	// миграции, jobs.NewInserter, postgres.NewDocuments(pool, jobQueue), облака,
	// docsbot.NewService(docsbot.Ports{...}), telegram, воркеры River, HTTP-сервер
}
```

Новая зависимость домена — поле в `docsbot.Ports` и строка в `main.go`.

## 5. Именование

| Что | Как | Пример |
|---|---|---|
| Пакеты | коротко, единственное число, без `_` | `docsbot`, `gdrive`, `oauth` |
| Файлы | `snake_case.go`, по сущности или теме | `document.go`, `service_intake.go` |
| Конструкторы | `New` / `NewXxx` | `docsbot.NewService`, `postgres.NewDocuments` |
| Интерфейсы | по роли, без префикса `I` | `Storage`, `Repo`, `Uploads` |
| Ошибки | `ErrXxx` для sentinel, `XxxError` для типов | `ErrNotFound` |
| Без повторов | имя пакета — часть имени | `docsbot.Service`, не `docsbot.DocsService` |
| Сокращения | заглавными целиком | `UserID`, `DocumentID`, `URL` |
| Получатель | 1–2 буквы, одинаково везде | `func (s *Service)` |
| Фейки портов | `Fake` + порт | `docsbottest.FakeRepo`, `FakeStorage` |

## 6. Комментарии

- Сначала понятное имя; комментарий объясняет почему, не что (CLAUDE.md, Code rule 1).
- Doc-комментарий на каждом экспортируемом имени, начинается с имени, одно-два предложения (проверяет `revive`).
- В каждом пакете — `doc.go` с описанием пакета.
- Поясняй неочевидное: инварианты, обход багов библиотек, причину решения, исключение из правила.
- `TODO(#N)` — единственная форма ссылки на задачу. Закомментированный код не оставляем.

## 7. Ошибки

- Возвращаем `error`, не паникуем; `panic` — только ошибка программиста.
- Оборачиваем с контекстом (`fmt.Errorf("load document: %w", err)`), проверяем `errors.Is` / `errors.As`.
- Доменные ошибки — в `errors.go`. Адаптер переводит свои в доменные: `pgx.ErrNoRows` → `docsbot.ErrNotFound` (`notFoundOr` в `postgres/documents.go`).
- Что показать пользователю, решает адаптер канала по доменной ошибке; текст ошибки Go пользователю не показываем.
- Логируем один раз — в хендлере или воркере.

## 8. context и таймауты

- `ctx` — первый аргумент функции с I/O, в struct не храним.
- Таймаут на внешний вызов ставит адаптер: `context.WithTimeout` вокруг запроса или `http.Client` с `Timeout`.
- Запись, которая должна пережить отмену запроса, — `context.WithoutCancel` плюс свой таймаут, с комментарием почему.
- Остановка: `signal.NotifyContext` в `main`, воркеры выходят по `ctx.Done()`. Горутина без способа остановки — баг.

## 9. Конфиг, логи, БД

- Конфиг только из env в `platform/config` → типизированный struct; пакеты получают поля через конструктор, env сами не читают. Список — [generated/env.md](generated/env.md).
- Логи: `log/slog`, JSON, ключ-значение: `log.InfoContext(ctx, "data deleted", "user_id", user)`. Что нельзя логировать — [security.md](security.md#логи).
- Запросы — `.sql` для `sqlc` в `postgres/queries/`; транзакция — только `inTx` (`postgres/tx.go`). Задачу в той же транзакции ставит `JobInserter` (`postgres/jobs.go`, реализует `docsbot/jobs.Queue`): адаптер передаёт ему `tx`, замыканий в сигнатурах портов нет.
- Безусловный `UPDATE` статуса допустим, только если он корректен при одном воркере очереди (`MaxWorkers: 1`); это пишется комментарием у запроса.

## 10. Тесты

| Уровень | Команда | Что |
|---|---|---|
| unit | `make test` (`go test -race -shuffle=on -count=1 ./...`) | домен с фейками `docsbottest`, `platform/*`, адаптеры без сети; без Docker |
| integration | `make test-int` (`go test -tags=integration -count=1 ./...`) | адаптеры + настоящий Postgres; нужен Docker |
| покрытие | `make test-cover` | unit + integration вместе, сводка по пакетам и `coverage.out` |
| e2e | `make test-e2e` (`-tags=e2e ./tests/e2e/...`) | заготовка, тесты пропускаются |

- **unit**: порядок случаен (`-shuffle=on`) — тест не зависит от соседей, общее состояние пакета только для чтения.
- **integration**: файлы `//go:build integration`. Пакет добавляет `main_integration_test.go` с `func TestMain(m *testing.M) { os.Exit(dbtest.Run(m)) }`: на пакет один контейнер Postgres (testcontainers), шаблонная база мигрируется один раз (goose + River). `dbtest.New(t)` создаёт отдельную базу на тест (`CREATE DATABASE … TEMPLATE`) и удаляет её в `t.Cleanup`. Фоновую работу ждём `require.Eventually` по состоянию в БД, не `time.Sleep`. Образец — `internal/platform/db/dbtest/dbtest_integration_test.go`.
- Если в директории все `.go`-файлы под build-тегом, нужен нетеггированный `doc.go`, иначе `go test ./...` падает.
- Ассерты — только `testify/require`; фикстуры — хелперы с `t.Helper()` и `t.Cleanup()`.

Table-driven тест (сокращённо, `service_intake_test.go`):

```go
func TestService_Receive_limits(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*docsbottest.FakeRepo)
		want  docsbot.Reply
	}{
		{"20 pending", func(r *docsbottest.FakeRepo) { seedMany(r, 20, docsbot.StatusPending, old) }, docsbot.TooManyPending{}},
		{"5000 total", func(r *docsbottest.FakeRepo) { seedMany(r, 5000, docsbot.StatusSaved, old) }, docsbot.QuotaExceeded{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			tt.setup(repo)
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, /* ...фейки портов */)

			rep, err := svc.Receive(t.Context(), intakeFile("new"))

			require.NoError(t, err)
			require.IsType(t, tt.want, rep)
		})
	}
}
```

## 11. Python → Go

| Python | Go |
|---|---|
| FastAPI router | входящий адаптер `docsbot/telegram` |
| `Depends`, lifespan | ручная сборка в `cmd/docsbot/main.go` |
| Pydantic Settings | `platform/config` |
| `async` / `await` | горутины + `context.Context` |
| исключения | `error` как значение + `%w` |
| SQLAlchemy / Alembic | `sqlc` + `pgx` / `goose` |
| Celery | River (`platform/jobs`) |
| `pytest.mark.parametrize` | table-driven тест + `t.Run` |
| фикстуры | хелперы с `t.Helper()` и `t.Cleanup()` |
| маркеры | build tags (`//go:build integration`) |
| `unittest.mock` | ручные фейки в `docsbottest` |
| `ruff` / `mypy` | `golangci-lint` / компилятор |

## Где в коде

- Образец юзкейса — `internal/docsbot/service_intake.go` (`Receive`, `ChooseCategory`), рендер — `internal/docsbot/telegram/docs_intake.go`.
- Порты и ответы — `internal/docsbot/ports.go`, `reply.go`; фейки — `internal/docsbot/docsbottest`.
- Транзакции — `internal/docsbot/postgres/tx.go`, `jobs.go`.
- Сборка — `cmd/docsbot/main.go`; правила линтеров — `.golangci.yml`.

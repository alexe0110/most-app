# Шпаргалка: Python → Go

Чем в Most заменено привычное из Python-стека. Не конвенция: как писать код — [code_conventions.md](code_conventions.md).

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

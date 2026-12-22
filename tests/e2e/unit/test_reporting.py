"""One scenario per run with the right cloud, and a dump that says how it ended, without chat text."""

from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest

from config import ScenarioFailure
import conftest
from dump import Dump
import screens_files


E2E = Path(conftest.__file__).parent
RUN = "e2e-f1-1a2b3c4d"


def item(name: str, file: str = "test_files.py", config: Any = None) -> Any:
    return SimpleNamespace(path=E2E / file, name=name, config=config)


@pytest.mark.parametrize(("names", "provider", "error"), [
    (("test_f1",), "", None),
    (("test_f1",), "none", None),
    (("test_f4",), "google", None),
    (("test_f4",), "yandex", "нужен PROVIDER=google"),
    (("test_f1",), "google", "нужен PROVIDER=none"),
    (("test_f1", "test_f2"), "", "Запускай один сценарий"),
])
def test_one_scenario_with_its_cloud(
    monkeypatch: pytest.MonkeyPatch, names: tuple[str, ...], provider: str, error: str | None
) -> None:
    monkeypatch.setenv("E2E_PROVIDER", provider)
    items = [item(name) for name in names]
    if error:
        with pytest.raises(pytest.UsageError, match=error):
            conftest.pytest_collection_modifyitems(items)
    else:
        conftest.pytest_collection_modifyitems(items)


@pytest.fixture
def config(tmp_path: Path) -> Iterator[Any]:
    stash = pytest.Stash()
    stash[conftest.DUMP] = Dump(tmp_path, RUN, "files", "none", screens_files.WORDS)
    yield SimpleNamespace(stash=stash)


def report(config: Any, when: str, error: BaseException | None) -> Any:
    """Drives the report hook the way pytest does for one phase of the scenario."""
    call = SimpleNamespace(when=when, excinfo=SimpleNamespace(value=error) if error else None)
    hook = conftest.pytest_runtest_makereport(item("test_f1", config=config), call)
    next(hook)
    try:
        hook.send(SimpleNamespace(longrepr=None))
    except StopIteration as stop:
        return stop.value


@pytest.mark.parametrize(("when", "error", "reason"), [
    ("setup", ScenarioFailure("Вход в Telegram не завершён."), "Вход в Telegram не завершён."),
    ("call", RuntimeError("Паспорт Иванова"), "неожиданная ошибка RuntimeError."),
    ("teardown", ScenarioFailure("Закрытие локальной сессии: истекло время ожидания."),
     "Закрытие локальной сессии: истекло время ожидания."),
])
def test_a_failure_in_any_phase_is_dumped_without_chat_text(
    config: Any, when: str, error: BaseException, reason: str
) -> None:
    assert report(config, when, error).longrepr == f"Telegram FAIL: {reason}"
    summary = (config.stash[conftest.DUMP].path / "summary.md").read_text(encoding="utf-8")
    assert "FAIL" in summary and reason in summary and "Паспорт" not in summary


def test_an_interrupted_run_gets_a_summary(config: Any) -> None:
    assert report(config, "setup", None).longrepr is None
    conftest.pytest_sessionfinish(SimpleNamespace(config=config))
    assert "запуск прерван" in (config.stash[conftest.DUMP].path / "summary.md").read_text(encoding="utf-8")

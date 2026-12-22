"""Fixtures and reporting of the local E2E scenarios. The tests in unit/ need none of this."""

from collections.abc import AsyncIterator, Generator, Iterator
import logging
import os
from pathlib import Path
import secrets
import sys

import pytest
from telethon import TelegramClient

from config import PRIVATE_DIR, LocalConfig, ScenarioFailure, private_directory, read_config, require, run_lock
from dump import Dump
import screens_files
import screens_stickers
from telegram_local import BotChat, authorize, confirm, rpc, verified_peer


WORDS = {"files": screens_files.WORDS, "stickers": screens_stickers.WORDS}
# The cloud that must be connected in the dev bot before a scenario starts.
CLOUDS = {"f1": "none", "f2": "none", "f3": "none", "f4": "google", "f5": "yandex", "s1": "none", "s2": "none"}
DUMP = pytest.StashKey[Dump]()


def is_scenario(item: pytest.Item) -> bool:
    return item.path.parent == Path(__file__).parent


def scenario_of(item: pytest.Item) -> tuple[str, str]:
    """The bot and the scenario: ("files", "f1") for test_files.py::test_f1."""
    return item.path.stem.removeprefix("test_"), item.name.removeprefix("test_")


def pytest_collection_modifyitems(items: list[pytest.Item]) -> None:
    if not any(is_scenario(item) for item in items):
        return
    if len(items) != 1:
        raise pytest.UsageError("Запускай один сценарий: make test-e2e BOT=files|stickers SCENARIO=<id>")
    _, scenario = scenario_of(items[0])
    asked, needed = os.environ.get("E2E_PROVIDER", ""), CLOUDS[scenario]
    if asked not in ("", needed):
        raise pytest.UsageError(f"Сценарию {scenario} нужен PROVIDER={needed}, а указан {asked}.")


@pytest.hookimpl(wrapper=True)
def pytest_runtest_makereport(
    item: pytest.Item, call: pytest.CallInfo[None]
) -> Generator[None, pytest.TestReport, pytest.TestReport]:
    report = yield
    if not is_scenario(item):
        return report
    failure = ""
    if call.excinfo:
        error = call.excinfo.value
        # Unexpected exceptions may include account details, request objects or chat text.
        failure = str(error) if isinstance(error, ScenarioFailure) else f"неожиданная ошибка {type(error).__name__}."
        report.longrepr = f"Telegram FAIL: {failure}"
    dump = item.config.stash.get(DUMP, None)
    if dump and (failure or call.when == "call"):
        dump.finish(failure)
    return report


def pytest_sessionfinish(session: pytest.Session) -> None:
    dump = session.config.stash.get(DUMP, None)
    if dump and not dump.finished:
        dump.finish("запуск прерван.")


def pytest_terminal_summary(terminalreporter: pytest.TerminalReporter, config: pytest.Config) -> None:
    dump = config.stash.get(DUMP, None)
    if dump is None:
        return
    if not dump.failure:
        terminalreporter.write_line("Telegram PASS")
    terminalreporter.write_line(f"Дамп: {dump.path}")


@pytest.fixture
def run_name(request: pytest.FixtureRequest) -> str:
    """Unique start of every title in the run, e.g. e2e-f1-1a2b3c4d."""
    return f"e2e-{scenario_of(request.node)[1]}-{secrets.token_hex(4)}"


@pytest.fixture
def dump(request: pytest.FixtureRequest, run_name: str) -> Dump:
    """Asks the owner to start and opens the dump, so that it also gets the failures of the config and the login."""
    bot, scenario = scenario_of(request.node)
    require(sys.stdin.isatty() and sys.stderr.isatty(), "Запусти E2E в локальном интерактивном терминале.")
    confirm(f"{run_name}: бот {bot}, облако {CLOUDS[scenario]}. "
            "Dev-бот готов, других действий и открытых диалогов нет?")
    # Suppress the library's protocol logs as they can contain personal data.
    logging.disable(logging.CRITICAL)
    os.umask(0o077)
    runs = private_directory(private_directory(PRIVATE_DIR) / "runs")
    dump = request.config.stash[DUMP] = Dump(runs, run_name, bot, CLOUDS[scenario], WORDS[bot])
    dump.stage("Подготовка")
    return dump


@pytest.fixture
def local_config(request: pytest.FixtureRequest, dump: Dump) -> Iterator[LocalConfig]:
    """The credentials and the dev bot; holds the run lock."""
    with run_lock():
        config = read_config(scenario_of(request.node)[0])
        dump.hide(config.api_id, config.api_hash, config.bot.id)
        yield config


@pytest.fixture
async def chat(local_config: LocalConfig, dump: Dump) -> AsyncIterator[BotChat]:
    """Logged-in user session talking only to the verified dev bot."""
    client = TelegramClient(str(local_config.session), local_config.api_id, local_config.api_hash, request_retries=0,
                            connection_retries=0, auto_reconnect=False, flood_sleep_threshold=0,
                            raise_last_call_error=True, receive_updates=False)
    client.session.save_entities = False
    try:
        me = await authorize(client)
        dump.hide(me.id, me.phone, me.username, *(name.username for name in me.usernames or []))
        chat = BotChat(client, await verified_peer(client, local_config.bot), dump)
        await chat.start()
        yield chat
    finally:
        await rpc("Закрытие локальной сессии", client.disconnect())

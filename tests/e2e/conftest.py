"""Fixtures and reporting for the local Most Files Dev smoke tests."""

from collections.abc import AsyncIterator, Generator
import logging
import os
import secrets
import sys

import pytest
from telethon import TelegramClient

from telegram_local import BotChat, SmokeFailure, authorize, local_config, require, rpc, verified_peer


def pytest_collection_modifyitems(items: list[pytest.Item]) -> None:
    if len(items) != 1:
        raise pytest.UsageError("Запускай один сценарий: make test-e2e PROVIDER=google|yandex")


@pytest.hookimpl(wrapper=True)
def pytest_runtest_makereport(
    item: pytest.Item, call: pytest.CallInfo[None]
) -> Generator[None, pytest.TestReport, pytest.TestReport]:
    report = yield
    if report.failed and call.excinfo:
        error = call.excinfo.value
        # Unexpected exceptions may include account details, request objects or chat text.
        reason = str(error) if isinstance(error, SmokeFailure) else "локальная ошибка настройки или выполнения, см. README."
        report.longrepr = f"Telegram FAIL: {reason}"
    return report


def pytest_terminal_summary(terminalreporter: pytest.TerminalReporter, exitstatus: int) -> None:
    if exitstatus == pytest.ExitCode.OK:
        terminalreporter.write_line("Telegram PASS. Облако: ручная проверка ещё не выполнена.")


@pytest.fixture
async def chat() -> AsyncIterator[BotChat]:
    """Logged-in user session talking only to the verified dev bot."""
    require(sys.stdin.isatty() and sys.stderr.isatty(), "Запусти E2E в локальном интерактивном терминале.")
    require(input("Dev-бот готов, облако подключено, нет других действий и открытых диалогов? Введи RUN: ") == "RUN",
            "Запуск отменён владельцем.")
    # Suppress the library's protocol logs as they can contain personal data.
    logging.disable(logging.CRITICAL)
    os.umask(0o077)
    with local_config() as config:
        client = TelegramClient(str(config.session), config.api_id, config.api_hash, request_retries=0,
                                connection_retries=0, auto_reconnect=False, flood_sleep_threshold=0,
                                raise_last_call_error=True, receive_updates=False)
        client.session.save_entities = False
        try:
            await authorize(client)
            yield BotChat(client, await verified_peer(client, config.bot_id))
        finally:
            await rpc("Закрытие локальной сессии", client.disconnect())


@pytest.fixture
def run_name(request: pytest.FixtureRequest, chat: BotChat) -> str:
    """Unique synthetic document name, e.g. e2e-g-1a2b3c4d5e6f; printed for manual checks and cleanup."""
    provider = request.node.name.removeprefix("test_")
    name = f"e2e-{provider[0]}-{secrets.token_hex(6)}"
    print(f"Синтетические документы: {name}", flush=True)
    return name

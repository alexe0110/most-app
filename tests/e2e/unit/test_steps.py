"""Steps that touch a chat other than the one with the dev bot."""

from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest
from telethon import types

from config import ScenarioFailure
from dump import Dump
import screens_files
from steps_files import send_inline_result
from telegram_local import BotChat


RUN = "e2e-f1-1a2b3c4d"
BOT = 1234567890
SAVED = 777


class FakeClient:
    """Saved Messages: gives the bytes of a file or fails, and remembers what was deleted."""

    def __init__(self, data: bytes | None) -> None:
        self.data = data
        self.deleted: list[tuple[str, list[int]]] = []

    async def download_media(self, message: Any, file: Any) -> bytes:
        if self.data is None:
            raise ConnectionError
        return self.data

    async def delete_messages(self, chat: str, ids: list[int]) -> None:
        self.deleted.append((chat, ids))


def inline_result(via_bot_id: int | None = BOT, lost: bool = False) -> Any:
    async def click(chat: str) -> types.Message:
        assert chat == "me"
        if lost:
            raise TimeoutError
        document = types.Document(1, 1, b"", None, "image/png", 5, 1, [types.DocumentAttributeFilename(f"{RUN}.png")])
        return types.Message(SAVED, types.PeerUser(1), message="", out=True, via_bot_id=via_bot_id,
                             media=types.MessageMediaDocument(document=document))

    return SimpleNamespace(title=RUN, click=click)


@pytest.mark.parametrize(("data", "result", "deleted", "failure"), [
    (b"12345", inline_result(), True, ""),
    # The file is there, so it is removed even if the check of it fails.
    (None, inline_result(), True, "Получение файла"),
    (b"12345", inline_result(via_bot_id=1), True, "не через dev-бота"),
    # The message is not known, so nothing is deleted by a guess: the owner is told to look.
    (b"12345", inline_result(lost=True), False, "Отправка в «Избранное»"),
])
async def test_saved_messages_lose_only_the_sent_file(
    tmp_path: Path, data: bytes | None, result: Any, deleted: bool, failure: str
) -> None:
    client = FakeClient(data)
    dump = Dump(tmp_path, RUN, "files", "none", screens_files.WORDS)
    chat = BotChat(client, types.InputPeerUser(BOT, 1), dump)
    if failure:
        with pytest.raises(ScenarioFailure, match=failure):
            await send_inline_result(chat, result)
    else:
        assert await send_inline_result(chat, result) == data
    assert client.deleted == ([("me", [SAVED])] if deleted else [])
    dump.finish(failure)
    assert "Telegram: в «Избранном»" in (dump.path / "summary.md").read_text(encoding="utf-8")

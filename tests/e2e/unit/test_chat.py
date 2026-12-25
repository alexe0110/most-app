"""Guards of BotChat against pressing the wrong button and against a person in the same chat."""

import asyncio
from io import BytesIO
import json
from pathlib import Path
import re
from types import SimpleNamespace
from typing import Any

import pytest
from telethon import functions, types
from telethon.errors import BotResponseTimeoutError, FloodPremiumWaitError, FloodWaitError, RPCError
from telethon.sessions import MemorySession
from telethon.tl.custom import Message

from config import ScenarioFailure
from dump import FOREIGN, Dump
import screens_files
import screens_stickers
import telegram_local
from telegram_local import FLOOD_LIMIT, BotChat, PatientClient, button_link


RUN = "e2e-f1-1a2b3c4d"
BOT = 1234567890
OLD = 10  # the last message before the run


def make_message(
    message_id: int, text: str = "", *, out: bool = False, buttons: tuple[str, ...] = (), link: str = "",
    media: Any = None,
) -> Message:
    rows = [types.KeyboardInlineButtonRow([types.KeyboardInlineButton(
        label, types.InlineButtonTypeUrl(link) if link else types.InlineButtonTypeCallback(f"{label}:{i}".encode()))])
        for i, label in enumerate(buttons)]
    return types.Message(message_id, types.PeerUser(BOT), message=text, out=out, media=media,
                         reply_markup=types.ReplyInlineMarkup(rows) if rows else None)


def document(name: str) -> types.Document:
    return types.Document(1, 1, b"", None, "image/png", 5, 1, [types.DocumentAttributeFilename(name)])


class FakeClient:
    """The dev chat in memory; replies are the screens the bot shows one after another, one per read."""

    def __init__(self) -> None:
        self.chat = {OLD: make_message(OLD, "Мой старый вопрос", out=True)}
        self.replies: list[Message] = []
        self.pressed: list[bytes] = []
        self.inline_answers: list[list[Any]] = []
        self.toast: str | None = None
        self.error: Exception | None = None

    def request(self) -> None:
        if self.error:
            raise self.error

    def put(self, *messages: Message) -> Message:
        self.chat |= {message.id: message for message in messages}
        return messages[-1]

    async def send_message(self, peer: Any, text: str, **_: Any) -> Message:
        self.request()
        return self.put(make_message(max(self.chat) + 1, text, out=True))

    async def send_file(self, peer: Any, file: Any, **_: Any) -> Message | list[Message]:
        self.request()
        files = file if isinstance(file, list) else [file]
        sent = [make_message(max(self.chat) + i, out=True, media=types.MessageMediaDocument(document=document("a.png")))
                for i, _ in enumerate(files, 1)]
        for message in sent:
            message.grouped_id = 1 if len(files) > 1 else None
        self.put(*sent)
        return sent if len(files) > 1 else sent[0]

    async def get_messages(self, peer: Any, limit: int = 0, min_id: int = 0, ids: int = 0) -> Any:
        if ids:
            return self.chat.get(ids)
        if min_id and self.replies:
            self.put(self.replies.pop(0))
        return sorted((m for m in self.chat.values() if m.id > min_id), key=lambda m: -m.id)[:limit]

    async def inline_query(self, bot: Any, query: str) -> list[Any]:
        return self.inline_answers.pop(0)

    async def __call__(self, request: Any) -> Any:
        self.pressed.append(request.data)
        self.request()
        return types.messages.BotCallbackAnswer(0, message=self.toast)


@pytest.fixture
def client(monkeypatch: pytest.MonkeyPatch) -> FakeClient:
    monkeypatch.setattr(telegram_local, "POLL_INTERVAL", 0)
    return FakeClient()


async def open_chat(client: FakeClient, directory: Path, words: Any = screens_files.WORDS) -> BotChat:
    chat = BotChat(client, types.InputPeerUser(BOT, 1), Dump(directory, RUN, "files", "none", words))
    await chat.start()
    return chat


@pytest.fixture
async def chat(client: FakeClient, tmp_path: Path) -> BotChat:
    return await open_chat(client, tmp_path)


def steps(chat: BotChat) -> list[dict[str, Any]]:
    return [json.loads(line) for line in (chat.dump.path / "steps.jsonl").read_text(encoding="utf-8").splitlines()]


@pytest.mark.parametrize(("text", "buttons", "label", "reason"), [
    ("Куда сохранить документ?", ("Другое", "Работа"), "Другое", None),
    ("🔍 Нашёл 2 документа", (RUN, "Паспорт Иванова"), RUN, None),
    ("🔍 Нашёл 2 документа", (RUN, "Паспорт Иванова"), "Паспорт Иванова", "разрешённых"),
    ("🔍 Нашёл 1 документ", ("e2e-f1-99999999",), "e2e-f1-99999999", "разрешённых"),
    ("Карточка", ("Прислать файл",), "Другое", "отсутствует"),
    ("Карточка", ("Другое", "Другое"), "Другое", "неоднозначна"),
    (f"📁 {RUN}", ("Удалить документ",), "Удалить документ", None),
    ("📁 Паспорт Иванова", ("Удалить документ",), "Удалить документ", "создано"),
    ("🗑 Удалить «Паспорт Иванова»?", ("Да, удалить", "Отмена"), "Да, удалить", "создано"),
    (f"📁 Мои данные {RUN}", ("Удалить мои данные",), "Удалить мои данные", "разрешённых"),
    (f"📁 Мои данные {RUN}", ("🗑 Удалить мои данные",), "🗑 Удалить мои данные", "разрешённых"),
    ("☁ Google Диск подключён", ("Отключить Google Диск",), "Отключить Google Диск", "разрешённых"),
])
async def test_click_guards(
    chat: BotChat, client: FakeClient, text: str, buttons: tuple[str, ...], label: str, reason: str | None
) -> None:
    screen = client.put(make_message(20, text, buttons=buttons))
    if reason:
        with pytest.raises(ScenarioFailure, match=reason):
            await chat.click(screen, label)
    else:
        await chat.click(screen, label)
    assert client.pressed == ([] if reason else [f"{label}:{buttons.index(label)}".encode()])


@pytest.mark.parametrize("shown", ["Прислать файл", "📤 Прислать файл"])
async def test_a_label_is_the_same_with_and_without_custom_emoji(
    chat: BotChat, client: FakeClient, shown: str
) -> None:
    screen = client.put(make_message(20, "Карточка", buttons=(shown,)))
    assert telegram_local.has_button(screen, "Прислать файл")
    await chat.click(screen, "Прислать файл")
    assert client.pressed == [f"{shown}:0".encode()]


@pytest.mark.parametrize("words", [screens_files.WORDS, screens_stickers.WORDS])
def test_no_known_label_begins_with_an_icon_that_is_left_out(words: Any) -> None:
    assert not [label for label in words.labels if telegram_local.BUTTON_ICONS.match(label)]


@pytest.mark.parametrize(("text", "buttons", "label", "first"), [
    # In this bot the button confirms wiping all the data, so naming the run does not allow it.
    (f"Удалить все данные? {RUN}", ("🗑 Да, удалить данные", "Отмена"), "🗑 Да, удалить данные", False),
    # Which of two equal buttons deletes the own object cannot be told.
    (f"📦 «{RUN}-a»", ("🗑 Удалить пак", "🗑 Удалить пак"), "🗑 Удалить пак", True),
])
async def test_destructive_clicks_that_are_never_made(
    client: FakeClient, tmp_path: Path, text: str, buttons: tuple[str, ...], label: str, first: bool
) -> None:
    chat = await open_chat(client, tmp_path, screens_stickers.WORDS)
    screen = client.put(make_message(20, text, buttons=buttons))
    with pytest.raises(ScenarioFailure):
        await chat.click(screen, label, first=first)
    assert client.pressed == []


async def test_an_interrupted_wait_keeps_the_screen(
    chat: BotChat, client: FakeClient, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Ctrl-C cancels the running test; what the bot showed last must already be in the dump."""
    async def interrupt(_: float) -> None:
        raise asyncio.CancelledError

    sent = await chat.send("/list")
    client.put(make_message(21, "📁 Мои документы · 3"))
    monkeypatch.setattr(telegram_local.asyncio, "sleep", interrupt)
    with pytest.raises(asyncio.CancelledError):
        await chat.wait(sent, lambda m: False, "Каталог")
    assert steps(chat)[0]["answer"]["messages"] == [{"text": "📁 Мои документы · 3"}]


async def test_click_reads_the_screen_again(chat: BotChat, client: FakeClient) -> None:
    screen = client.put(make_message(20, "Карточка", buttons=("Прислать файл",)))
    client.put(make_message(20, "Загружаю", buttons=("Отмена",)))
    with pytest.raises(ScenarioFailure, match="отсутствует"):
        await chat.click(screen, "Прислать файл")
    del client.chat[20]
    with pytest.raises(ScenarioFailure, match="исчезло"):
        await chat.click(screen, "Прислать файл")


@pytest.mark.parametrize(("words", "label", "allowed"), [
    (screens_stickers.WORDS, "🧩 Мозаика @most_dev_bot", True),
    (screens_stickers.WORDS, "🧩 Мозаика @most_stickers…", True),
    (screens_stickers.WORDS, "🧩 Мозаика из Рима", False),
    (screens_stickers.WORDS, "🧩 Свадьба @most_dev_bot", False),
    (screens_files.WORDS, "Другое @most_dev_bot", False),
])
async def test_a_button_may_end_with_the_name_of_the_bot(
    client: FakeClient, tmp_path: Path, words: Any, label: str, allowed: bool
) -> None:
    chat = await open_chat(client, tmp_path, words)
    screen = client.put(make_message(20, "Твои мозаики.", buttons=(label,)))
    if allowed:
        await chat.click(screen, label)
    else:
        with pytest.raises(ScenarioFailure, match="разрешённых"):
            await chat.click(screen, label)
    assert len(client.pressed) == allowed


async def test_click_can_take_the_first_of_equal_buttons(client: FakeClient, tmp_path: Path) -> None:
    chat = await open_chat(client, tmp_path, screens_stickers.WORDS)
    screen = client.put(make_message(20, "Твои мозаики.", buttons=("🧩 Мозаика", "🧩 Мозаика")))
    await chat.click(screen, "🧩 Мозаика", first=True)
    assert client.pressed == ["🧩 Мозаика:0".encode()]


async def test_vouching_is_for_the_very_screen(client: FakeClient, tmp_path: Path) -> None:
    chat = await open_chat(client, tmp_path, screens_stickers.WORDS)
    screen = client.put(make_message(20, "📦 «Мозаика»", buttons=("🗑 Удалить пак",)))
    await chat.click(screen, "🗑 Удалить пак", vouched=True)
    client.put(make_message(20, "📦 «Мозаика»", buttons=("✅ Сделать текущим", "🗑 Удалить пак")))
    with pytest.raises(ScenarioFailure, match="создано"):
        await chat.click(screen, "🗑 Удалить пак", vouched=True)
    assert len(client.pressed) == 1


@pytest.mark.parametrize("words", [screens_files.WORDS, screens_stickers.WORDS])
def test_wiping_all_data_is_never_allowed(words: Any) -> None:
    assert "🗑 Удалить мои данные" in words.labels - words.clickable


@pytest.mark.parametrize("label", ["🗑 Да, удалить данные", "Сделать за N купленную", "⭐ Pro за N звёзд"])
def test_most_stickers_never_wipes_or_spends(label: str) -> None:
    assert label in screens_stickers.WORDS.labels - screens_stickers.WORDS.clickable


async def test_wait_sees_new_and_edited_messages(chat: BotChat, client: FakeClient) -> None:
    sent = await chat.send("/settings")
    client.replies = [make_message(21, "⏳"), make_message(22, "Совет"), make_message(21, "Готово ✅")]
    assert (await chat.wait(sent, lambda m: "✅" in m.raw_text, "Готово")).id == 21


async def test_wait_returns_the_newest_match_since_the_message(chat: BotChat, client: FakeClient) -> None:
    client.put(make_message(15, "Готово"))
    sent = await chat.send("/settings")
    client.put(make_message(21, "Готово"), make_message(22, "Готово"), make_message(23, "Совет"))
    assert (await chat.wait(sent, lambda m: m.raw_text == "Готово", "Готово")).id == 22
    del client.chat[21], client.chat[22]
    with pytest.raises(ScenarioFailure):
        await chat.wait(sent, lambda m: m.raw_text == "Готово", "Готово", timeout=0.01)


async def test_timeout_keeps_the_last_screens(chat: BotChat, client: FakeClient) -> None:
    sent = await chat.send("/list")
    client.put(make_message(21, "Удалить «Паспорт Иванова»?", buttons=("Отмена", "Паспорт Иванова")))
    with pytest.raises(ScenarioFailure, match="Каталог: истекло время ожидания"):
        await chat.wait(sent, lambda m: False, "Каталог", timeout=0.01)
    (step,) = steps(chat)
    assert step["action"] == {"type": "send", "text": "/list"} and step["result"] == "timeout"
    assert step["answer"]["messages"] == [{"text": f"Удалить «{FOREIGN}»?", "buttons": ["Отмена", FOREIGN]}]


async def test_broken_check_keeps_the_screen(chat: BotChat, client: FakeClient) -> None:
    sent = await chat.send("/list")
    client.put(make_message(21, "📁 Мои документы · 3"))
    with pytest.raises(IndexError):
        await chat.wait(sent, lambda m: m.raw_text.splitlines()[5], "Каталог")
    assert steps(chat)[0]["answer"]["messages"] == [{"text": "📁 Мои документы · 3"}] and steps(chat)[0]["result"] == "fail"


async def test_a_person_in_the_chat_stops_the_run(chat: BotChat, client: FakeClient) -> None:
    sent = await chat.send("/list")
    screen = client.put(make_message(21, "📁 Мои документы · 3", buttons=("Другое",)))
    client.put(make_message(22, "Где мой паспорт?", out=True))
    with pytest.raises(ScenarioFailure, match="кто-то ещё"):
        await chat.wait(sent, lambda m: True, "Каталог")
    with pytest.raises(ScenarioFailure, match="кто-то ещё"):
        await chat.click(screen, "Другое")
    assert client.pressed == []


async def test_a_person_between_two_steps_is_noticed(chat: BotChat, client: FakeClient) -> None:
    client.put(make_message(15, "Где мой паспорт?", out=True))
    sent = await chat.send("/list")
    client.put(make_message(21, "📁 Мои документы · 3"))
    with pytest.raises(ScenarioFailure, match="кто-то ещё"):
        await chat.wait(sent, lambda m: True, "Каталог")


async def test_sending_files(chat: BotChat, client: FakeClient) -> None:
    images = [BytesIO(b"12345") for _ in range(3)]
    for i, image in enumerate(images):
        image.name = f"{RUN}-{i}.png"
    last = await chat.upload(images, RUN)
    again = await chat.resend(last)
    sticker = await chat.resend(document("sticker.webp"))
    client.put(make_message(40, "Готово"))
    await chat.wait(sticker, lambda m: m.raw_text == "Готово", "Готово")
    assert (last.id, again.id, sticker.id) == (OLD + 3, OLD + 4, OLD + 5)
    upload, resend, by_document = steps(chat)
    assert upload["action"]["files"][0] == {"name": f"{RUN}-0.png", "type": "image/png", "size": 5}
    assert resend["action"] == by_document["action"] == {
        "type": "resend", "files": [{"name": FOREIGN, "type": "image/png", "size": 5}]}


@pytest.mark.parametrize(("error", "waits", "sent"), [
    (FloodWaitError, [3], 2),
    (FloodWaitError, [20, 20], 3),
    (FloodWaitError, [40, 40], 2),
    (FloodWaitError, [FLOOD_LIMIT + 1], 1),
    (FloodPremiumWaitError, [20, 20], 3),
    (FloodPremiumWaitError, [FLOOD_LIMIT + 1], 1),
    (RPCError, [0], 1),
])
async def test_client_waits_only_when_telegram_asks_to(
    error: Any, waits: list[int], sent: int, chat: BotChat, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Goes through the real library: it has its own rules for repeating a request after a wait."""
    clock = 1000.0

    async def sleep(seconds: float) -> None:
        nonlocal clock
        clock += seconds

    class Sender:
        sent = 0

        def send(self, request: Any, ordered: bool) -> asyncio.Future[bool]:
            answer = asyncio.get_running_loop().create_future()
            if self.sent < len(waits):
                answer.set_exception(error(request, waits[self.sent]))
            else:
                answer.set_result(True)
            self.sent += 1
            return answer

    monkeypatch.setattr("telethon.client.users.time.time", lambda: clock)
    monkeypatch.setattr(telegram_local.asyncio, "sleep", sleep)
    client = PatientClient(chat.dump, MemorySession(), 1, "hash", request_retries=0, flood_sleep_threshold=0,
                           raise_last_call_error=True)
    client._sender = Sender()
    request = client(functions.upload.SaveBigFilePartRequest(1, 0, 1, b""))
    if sent > len(waits):
        assert await request is True
        chat.stage("Дальше")
        assert steps(chat)[0]["flood_wait_s"] == sum(waits)
    else:
        with pytest.raises(error):
            await request
    assert client._sender.sent == sent


@pytest.mark.parametrize(("error", "shown"), [
    (FloodWaitError(None, 40), "FloodWaitError FLOOD, ждать 40 с"),
    (RPCError(None, "SOMETHING_NEW"), "RPCError SOMETHING_NEW"),
    (RPCError(None, "Иванов +7 900 000 00 00"), "RPCError"),
    (ConnectionError("Иванов, 10.0.0.1"), "ConnectionError"),
])
async def test_a_failed_request_names_the_kind_of_the_error_only(
    error: Exception, shown: str, chat: BotChat, client: FakeClient
) -> None:
    client.error = error
    with pytest.raises(ScenarioFailure, match=re.escape(f"ошибка Telegram или соединения ({shown}).")):
        await chat.send("/list")


async def test_wait_deleted(chat: BotChat, client: FakeClient) -> None:
    sent = await chat.send(f"{RUN}-new")
    with pytest.raises(ScenarioFailure, match="истекло"):
        await chat.wait_deleted(sent, "Сообщение с названием исчезло", timeout=0.01)
    del client.chat[sent.id]
    await chat.wait_deleted(sent, "Сообщение с названием исчезло")


async def test_inline_repeats_until_the_results_match(chat: BotChat, client: FakeClient) -> None:
    client.inline_answers = [[SimpleNamespace(title=RUN)], [SimpleNamespace(title="Паспорт Иванова")]]
    results = await chat.inline(RUN, lambda found: all(r.title != RUN for r in found), "Документа больше нет")
    assert len(results) == 1
    assert steps(chat)[0]["answer"]["messages"] == [{"results": [FOREIGN]}]


async def test_toast_gets_into_the_dump(chat: BotChat, client: FakeClient) -> None:
    client.toast = "Отправляю…"
    screen = client.put(make_message(20, "Карточка", buttons=("Прислать файл",)))
    await chat.click(screen, "Прислать файл")
    await chat.wait(screen, lambda m: True, "Файл")
    assert steps(chat)[0]["answer"]["toast"] == "Отправляю…"


async def test_a_late_answer_to_a_click_is_not_a_failure(chat: BotChat, client: FakeClient) -> None:
    screen = client.put(make_message(20, "Карточка", buttons=("Прислать файл",)))
    client.error = BotResponseTimeoutError(None)
    await chat.click(screen, "Прислать файл")
    client.put(make_message(21, "Готово"))
    await chat.wait(screen, lambda m: m.raw_text == "Готово", "Файл")
    (step,) = steps(chat)
    assert step["answer"] == {"toast_late": True, "messages": [{"text": "Готово"}]} and len(client.pressed) == 1
    client.error = RuntimeError()
    with pytest.raises(ScenarioFailure, match="Нажатие кнопки"):
        await chat.click(screen, "Прислать файл")


async def test_check_never_said(chat: BotChat, client: FakeClient) -> None:
    client.put(make_message(OLD, "Файл остался"))
    since = client.put(make_message(20, "Карточка"))
    client.put(make_message(21, "🗑 Документ удалён из каталога."))
    await chat.check_never_said(since, lambda m: "остался" in m.raw_text, "Файлы удалены")
    client.put(make_message(22, "Файл остался"))
    with pytest.raises(ScenarioFailure, match="Файлы удалены: бот сообщил обратное"):
        await chat.check_never_said(since, lambda m: "остался" in m.raw_text, "Файлы удалены")
    fine, failed = steps(chat)
    assert (fine["result"], fine["answer"]["messages"]) == ("ok", [])
    assert (failed["result"], failed["answer"]["messages"]) == ("fail", [{"text": "Файл остался"}])


def test_button_link() -> None:
    message = make_message(20, buttons=("📦 Открыть пак",), link="https://t.me/addstickers/example")
    assert button_link(message, "📦 Открыть пак") == "https://t.me/addstickers/example"
    with pytest.raises(ScenarioFailure):
        button_link(message, "🧩 Открыть пак")

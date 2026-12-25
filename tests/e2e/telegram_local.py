"""Local user session and bounded interactions with the verified dev bot."""

import asyncio
from collections.abc import Awaitable, Callable
import getpass
from io import BytesIO
import mimetypes
import re
import time
from typing import Any

from telethon import TelegramClient, functions, types
from telethon.errors import (BotResponseTimeoutError, FloodPremiumWaitError, FloodWaitError, NetworkMigrateError,
                             PhoneMigrateError, SessionPasswordNeededError)
from telethon.tl.custom import Message
from telethon.tl.custom.file import File

from config import BotConfig, ScenarioFailure, require
from dump import Attachment, Dump, Screen, button_title, numberless


RPC_TIMEOUT = 20
REPLY_TIMEOUT = 30
UPLOAD_TIMEOUT = 120
# How long one request may wait in all when Telegram asks to slow down. It does so after several clicks in a
# row and, without Premium, between the parts of a large file, so clicks and uploads have longer timeouts.
FLOOD_LIMIT = 60
CLICK_TIMEOUT = FLOOD_LIMIT + RPC_TIMEOUT
POLL_INTERVAL = 1
HISTORY_LIMIT = 100
LAST_SCREENS = 10

# Most Files puts these icons on its buttons. With custom emoji they are not a part of the label, without them they
# begin it. No label of Most Stickers begins with one of them.
BUTTON_ICONS = re.compile("[📤📁📥📅⚠💬] ")

Matcher = Callable[[Message], object]


def error_kind(error: Exception) -> str:
    """The type of a library error with the code of Telegram; its full text may hold private data."""
    code, seconds = getattr(error, "message", None), getattr(error, "seconds", None)
    kind = type(error).__name__
    if isinstance(code, str) and re.fullmatch(r"[A-Z][A-Z0-9_]+", code):
        kind += f" {code}"
    return f"{kind}, ждать {seconds} с" if seconds else kind


async def rpc(phase: str, operation: Awaitable[Any], timeout: float = RPC_TIMEOUT) -> Any:
    """Runs one Telegram request; of a library error only the kind gets out."""
    try:
        return await asyncio.wait_for(operation, timeout)
    except TimeoutError:
        raise ScenarioFailure(f"{phase}: истекло время ожидания.") from None
    except Exception as error:
        raise ScenarioFailure(f"{phase}: ошибка Telegram или соединения ({error_kind(error)}).") from None


class PatientClient(TelegramClient):
    """Waits when Telegram asks to slow down. A refused request was not carried out, so nothing is done twice."""

    def __init__(self, dump: Dump, *args: Any, **kwargs: Any) -> None:
        super().__init__(*args, **kwargs)
        self._dump = dump

    async def __call__(self, request: Any, ordered: bool = False, flood_sleep_threshold: int | None = None) -> Any:
        waited = 0
        while True:
            try:
                return await super().__call__(request, ordered, flood_sleep_threshold)
            except (FloodWaitError, FloodPremiumWaitError) as error:
                seconds = max(error.seconds, 1)
                waited += seconds
                if waited > FLOOD_LIMIT:
                    raise
                self._dump.flood_wait(seconds)
                await asyncio.sleep(seconds)


def confirm(question: str) -> None:
    require(input(f"{question} Введи RUN: ") == "RUN", "Запуск отменён владельцем.")


async def request_login_code(client: TelegramClient, phone: str) -> Any:
    try:
        return await client.send_code_request(phone)
    except (PhoneMigrateError, NetworkMigrateError):
        # Telethon has switched to the indicated DC, but with zero retries it
        # surfaces the migration instead of issuing the code request there.
        return await client.send_code_request(phone)


async def authorize(client: TelegramClient) -> types.User:
    """Connects and, on the first run, logs in; returns the account of the owner."""
    await rpc("Подключение к Telegram", client.connect())
    if not await rpc("Проверка сессии", client.is_user_authorized()):
        phone = getpass.getpass("Телефон Telegram (скрыт): ")
        await rpc("Запрос кода", request_login_code(client, phone))
        code = getpass.getpass("Код Telegram (скрыт): ")
        try:
            await asyncio.wait_for(client.sign_in(phone, code), RPC_TIMEOUT)
        except SessionPasswordNeededError:
            password = getpass.getpass("Пароль двухэтапной проверки (скрыт): ")
            await rpc("Вход с паролем", client.sign_in(password=password))
        except Exception:
            raise ScenarioFailure("Вход в Telegram не завершён.") from None
    me = await rpc("Проверка аккаунта", client.get_me())
    require(me is not None and not me.bot, "Нужен обычный аккаунт Telegram.")
    return me


async def verified_peer(client: TelegramClient, bot: BotConfig) -> types.InputPeerUser:
    """Asks Telegram whose username it is: the ID and the username in the config must be of one bot."""
    # ResolveUsernameRequest bypasses the session's cached username mapping.
    result = await rpc("Проверка dev-бота", client(functions.contacts.ResolveUsernameRequest(bot.username)))
    require(isinstance(result.peer, types.PeerUser) and result.peer.user_id == bot.id,
            "ID dev-бота не совпал. Сообщения не отправлены.")
    users = [user for user in result.users if isinstance(user, types.User) and user.id == bot.id]
    require(len(users) == 1, "Не удалось подтвердить dev-бота.")
    user = users[0]
    require(user.bot and (user.username or "").lower() == bot.username and user.access_hash is not None,
            "Username или тип dev-бота не совпал. Сообщения не отправлены.")
    return types.InputPeerUser(user.id, user.access_hash)


def plain(text: str | None) -> str:
    """Drops what is invisible in anchors: the emoji variation selector and non-breaking spaces."""
    return (text or "").replace("\ufe0f", "").replace("\xa0", " ")


def text_of(message: Message) -> str:
    return plain(message.raw_text)


def button_label(button: Any) -> str:
    """The label without the icon, so it is the same with custom emoji on and off."""
    label = plain(button.text)
    icon = BUTTON_ICONS.match(label)
    return label[icon.end():] if icon else label


def inline_buttons(message: Message) -> list[Any]:
    markup = message.reply_markup
    if not isinstance(markup, types.ReplyInlineMarkup):
        return []
    return [button for row in markup.rows for button in row.buttons]


def callback_buttons(message: Message) -> list[types.KeyboardInlineButton]:
    return [button for button in inline_buttons(message)
            if isinstance(button, types.KeyboardInlineButton)
            and isinstance(button.type, types.InlineButtonTypeCallback) and not button.type.requires_password]


def starts(message: Message, *anchors: str) -> bool:
    return text_of(message).startswith(anchors)


def has_button(message: Message, label: str) -> bool:
    return any(button_label(button) == label for button in callback_buttons(message))


def button_link(message: Message, label: str) -> str:
    """The address behind a link button, e.g. of «📦 Открыть пак»."""
    links = [button.type.url for button in inline_buttons(message)
             if isinstance(button, types.KeyboardInlineButton) and isinstance(button.type, types.InlineButtonTypeUrl)
             and button_label(button) == label]
    require(len(links) == 1, "Ожидаемая кнопка-ссылка отсутствует или неоднозначна.")
    return links[0]


def attachment_of(file: File) -> Attachment:
    if file.sticker_set:
        return Attachment(f"sticker {file.mime_type}", file.size or 0)
    return Attachment(file.mime_type or "", file.size or 0, file.name or "")


def screen_of(message: Message) -> Screen:
    # The preview of a link has a file too, but the text above it is not a caption.
    attached = isinstance(message.media, (types.MessageMediaPhoto, types.MessageMediaDocument)) and message.file
    return Screen(text_of(message), tuple(button_label(button) for button in inline_buttons(message)),
                  attachment_of(message.file) if attached else None)


class BotChat:
    """The chat with the dev bot: sends, presses and waits, and puts every step into the dump."""

    def __init__(self, client: TelegramClient, peer: types.InputPeerUser, dump: Dump) -> None:
        self.client = client
        self.peer = peer
        self.dump = dump
        self._sent: set[int] = set()
        self._start = 0
        self._seen = 0

    async def start(self) -> None:
        """Remembers where the chat ends before the run: what is above it belongs to the owner."""
        messages = await rpc("Проверка границы сообщений", self.client.get_messages(self.peer, limit=1))
        self._start = self._seen = messages[0].id if messages else 0

    def stage(self, name: str) -> None:
        self.dump.stage(name)

    async def send(self, text: str) -> Message:
        self.dump.action("send", text=text)
        return self._own([await rpc("Отправка сообщения", self.client.send_message(self.peer, text, parse_mode=None))])

    async def upload(self, files: list[BytesIO], caption: str = "", timeout: float = UPLOAD_TIMEOUT) -> Message:
        """Sends new files as documents, several ones as an album; returns the last message."""
        info = [Attachment(mimetypes.guess_type(file.name)[0] or "", len(file.getbuffer()), file.name)
                for file in files]
        self.dump.action("upload", text=caption, files=info)
        result = await rpc("Отправка синтетического файла", self.client.send_file(
            self.peer, files if len(files) > 1 else files[0], caption=caption, force_document=True, parse_mode=None),
            timeout)
        messages = result if isinstance(result, list) else [result]
        require(len(messages) == len(files), "Не подтверждена отправка всех файлов в dev-чат.")
        if len(messages) > 1:
            groups = {m.grouped_id for m in messages}
            require(len(groups) == 1 and None not in groups, "Telegram не подтвердил единый альбом.")
        return self._own(messages)

    async def resend(self, source: Message | types.Document) -> Message:
        """Sends a file that Telegram already has: for the bot it is the same file, not a new upload."""
        file = source.file if isinstance(source, Message) else File(source)
        require(file is not None, "В сообщении нет файла, который можно отправить снова.")
        self.dump.action("resend", files=[attachment_of(file)])
        media = source.media if isinstance(source, Message) else source
        return self._own([await rpc("Повторная отправка файла",
                                    self.client.send_file(self.peer, media, parse_mode=None))])

    async def click(self, message: Message, label: str, *, vouched: bool = False, first: bool = False) -> None:
        """Presses a button of the message as it is now.

        Args:
            message: The screen with the button; also the since of the next wait.
            label: The exact label. It must be allowed for this bot or name what this run made.
            vouched: The scenario has checked that this very screen is about its own object, though the
                run name is not in the text. Needed only to delete such an object.
            first: Press the top one of several buttons with this label.
        """
        self.dump.action("click", button=label)
        fresh = next((m for m in await self._history(message.id) if m.id == message.id and self._from_bot(m)), None)
        require(fresh is not None, "Сообщение с кнопкой исчезло.")
        buttons = [button for button in callback_buttons(fresh) if button_label(button) == label]
        require(len(buttons) == 1 or first and buttons, "Ожидаемая кнопка отсутствует или неоднозначна.")
        words = self.dump.words
        require(numberless(words.unsigned(label)) in words.clickable
                or button_title(label).startswith(self.dump.run_name), "Этой кнопки нет в списке разрешённых.")
        if "удалить" in label.casefold():
            same = text_of(fresh) == text_of(message) and fresh.reply_markup == message.reply_markup
            require(len(buttons) == 1 and (vouched and same or self.dump.run_name in text_of(fresh)),
                    "Удалять можно только то, что создано этим запуском.")
        await rpc("Нажатие кнопки", self._press(fresh.id, buttons[0].type.data), CLICK_TIMEOUT)

    async def wait(
        self, since: Message, matches: Matcher, expected: str, timeout: float = REPLY_TIMEOUT
    ) -> Message:
        """Waits for a message of the bot, new or edited: the docs do not say which one it will be.

        Args:
            since: The sent message or the pressed screen. Older messages are not looked at, but a pressed
                screen is, so matches must tell its new state from the old one.
            matches: True for the expected screen. The newest match wins.
            expected: A fixed phrase for the dump and the failure.
            timeout: Seconds to wait.
        """
        seen: list[Message] = []

        async def read() -> Message | None:
            seen[:] = [m for m in await self._history(since.id) if self._from_bot(m)]
            found = next((m for m in seen if matches(m)), None)
            seen[:] = [found] if found else seen
            return found

        return await self._poll(read, lambda: [screen_of(m) for m in seen[:LAST_SCREENS]], expected, timeout)

    async def check_never_said(self, since: Message, matches: Matcher, expected: str) -> None:
        """Fails if the bot has sent such a message since then: background jobs report their errors on their own."""
        said = [m for m in await self._history(since.id) if self._from_bot(m) and matches(m)]
        self.dump.answer([screen_of(m) for m in said], expected, 0, "fail" if said else "ok")
        require(not said, f"{expected}: бот сообщил обратное.")

    async def wait_deleted(self, message: Message, expected: str, timeout: float = REPLY_TIMEOUT) -> None:
        """Waits until the bot removes a message, e.g. the new title the user has typed."""
        async def read() -> bool | None:
            left = await rpc("Чтение сообщения", self.client.get_messages(self.peer, ids=message.id))
            return True if left is None else None

        await self._poll(read, lambda: [], expected, timeout)

    async def inline(
        self, query: str, matches: Callable[[list[Any]], object], expected: str, timeout: float = REPLY_TIMEOUT
    ) -> list[Any]:
        """Repeats an inline query until its results match: Telegram caches the answer for some seconds."""
        self.dump.action("inline", text=query)
        results: list[Any] = []

        async def read() -> list[Any] | None:
            results[:] = await rpc("Inline-запрос", self.client.inline_query(self.peer, query))
            return results if matches(results) else None

        return await self._poll(read, lambda: [Screen(results=tuple(plain(r.title) for r in results))],
                                expected, timeout)

    async def download(self, message: Message) -> bytes:
        require(message.file is not None, "В сообщении нет файла.")
        self.dump.action("download", files=[attachment_of(message.file)])
        return await rpc("Получение файла", self.client.download_media(message, file=bytes), UPLOAD_TIMEOUT)

    async def _press(self, message_id: int, data: bytes) -> None:
        try:
            answer = await self.client(functions.messages.GetBotCallbackAnswerRequest(
                peer=self.peer, msg_id=message_id, data=data))
        except BotResponseTimeoutError:
            # The bot has the press and may still act on it, so it is the next wait that decides.
            self.dump.late_toast()
        else:
            if answer.message:
                self.dump.toast(plain(answer.message))

    def _own(self, messages: list[Message]) -> Message:
        require(all(m.out and m.chat_id == self.peer.user_id for m in messages), "Не подтверждена отправка в dev-чат.")
        self._sent |= {m.id for m in messages}
        return max(messages, key=lambda m: m.id)

    def _from_bot(self, message: Message) -> bool:
        return not message.out and message.chat_id == self.peer.user_id and message.sender_id == self.peer.user_id

    async def _history(self, since: int) -> list[Message]:
        """Reads the messages from since on as they are now, newest first.

        Also reads everything it has not seen yet: an outgoing message that the run did not send
        means that a person is using the chat, and the next click could hit their screen.
        """
        messages = await rpc("Чтение ответов", self.client.get_messages(
            self.peer, min_id=min(since - 1, self._seen), limit=HISTORY_LIMIT))
        require(len(messages) < HISTORY_LIMIT, "Слишком много новых сообщений в dev-чате.")
        require(all(m.id in self._sent for m in messages if m.out and m.id > self._start),
                "В dev-чате пишет кто-то ещё: во время запуска бота не трогай.")
        self._seen = max([self._seen, *(m.id for m in messages)])
        return sorted((m for m in messages if m.id >= since), key=lambda m: m.id, reverse=True)

    async def _poll(
        self, read: Callable[[], Awaitable[Any]], screens: Callable[[], list[Screen]], expected: str, timeout: float
    ) -> Any:
        """Repeats read until it returns a value. The last screens get into the dump however it ends."""
        started = time.monotonic()
        result = "fail"
        try:
            async with asyncio.timeout(timeout):
                while (value := await read()) is None:
                    await asyncio.sleep(POLL_INTERVAL)
            result = "ok"
            return value
        except TimeoutError:
            result = "timeout"
            raise ScenarioFailure(f"{expected}: истекло время ожидания.") from None
        finally:
            self.dump.answer(screens(), expected, time.monotonic() - started, result)

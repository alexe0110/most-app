"""Local user session and bounded interactions with the verified dev bot."""

import asyncio
from collections.abc import Awaitable, Callable, Iterator
from contextlib import contextmanager
import fcntl
import getpass
import json
import os
from pathlib import Path
import re
import stat
from typing import Any, NamedTuple

from telethon import TelegramClient, functions, types
from telethon.tl.custom import Message
from telethon.errors import NetworkMigrateError, PhoneMigrateError, SessionPasswordNeededError


DEV_USERNAME = "most_files_dev_bot"
RPC_TIMEOUT = 20
REPLY_TIMEOUT = 30
UPLOAD_TIMEOUT = 120

Matcher = Callable[[Message], object]


class SmokeFailure(Exception):
    """Contains only a fixed, non-sensitive diagnostic."""


def require(condition: object, reason: str) -> None:
    if not condition:
        raise SmokeFailure(reason)


def private_file(path: Path) -> None:
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid()
            and not info.st_mode & 0o077, "Локальный файл должен быть обычным файлом с правами 600.")
    require(info.st_nlink == 1, "Локальный файл не должен иметь жёстких ссылок.")


class LocalConfig(NamedTuple):
    session: Path
    api_id: int
    api_hash: str
    bot_id: int


@contextmanager
def local_config() -> Iterator[LocalConfig]:
    # The fixed private directory keeps credentials and sessions out of the worktree.
    directory = Path.home() / ".most-files-e2e"
    directory.mkdir(mode=0o700, exist_ok=True)
    info = directory.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid()
            and not info.st_mode & 0o077, "Каталог ~/.most-files-e2e должен иметь права 700 и не быть ссылкой.")
    require(not directory.resolve().is_relative_to(Path(__file__).resolve().parents[2]),
            "Локальные данные должны находиться за пределами репозитория.")
    config_path = directory / "config.json"
    require(config_path.exists(), "Создай ~/.most-files-e2e/config.json по инструкции.")
    private_file(config_path)
    with config_path.open() as stream:
        config = json.load(stream)
    require(isinstance(config, dict), "Неверный формат локального конфига.")
    api_id = config.get("api_id")
    api_hash = config.get("api_hash")
    bot_id = config.get("dev_bot_id")
    username = config.get("dev_bot_username")
    require(type(api_id) is int and api_id > 0 and isinstance(api_hash, str)
            and re.fullmatch(r"[0-9a-fA-F]{32}", api_hash), "Проверь api_id и api_hash в локальном конфиге.")
    require(type(bot_id) is int and bot_id > 0 and isinstance(username, str)
            and username.removeprefix("@").lower() == DEV_USERNAME,
            "Укажи проверенный ID и username Most Files Dev в локальном конфиге.")
    lock_path = directory / "run.lock"
    fd = os.open(lock_path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "rb") as lock:
        private_file(lock_path)
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SmokeFailure("Другой локальный E2E уже запущен.") from None
        for path in directory.glob("telegram.session*"):
            private_file(path)
        yield LocalConfig(directory / "telegram.session", api_id, api_hash, bot_id)


async def rpc(phase: str, operation: Awaitable[Any], timeout: float = RPC_TIMEOUT) -> Any:
    try:
        return await asyncio.wait_for(operation, timeout)
    except TimeoutError:
        raise SmokeFailure(f"{phase}: истекло время ожидания.") from None
    except Exception:
        raise SmokeFailure(f"{phase}: ошибка Telegram или соединения.") from None


async def request_login_code(client: TelegramClient, phone: str) -> Any:
    try:
        return await client.send_code_request(phone)
    except (PhoneMigrateError, NetworkMigrateError):
        # Telethon has switched to the indicated DC, but with zero retries it
        # surfaces the migration instead of issuing the code request there.
        return await client.send_code_request(phone)


async def authorize(client: TelegramClient) -> None:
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
            raise SmokeFailure("Вход в Telegram не завершён.") from None
    me = await rpc("Проверка аккаунта", client.get_me())
    require(me is not None and not me.bot, "Нужен обычный аккаунт Telegram.")


async def verified_peer(client: TelegramClient, bot_id: int) -> types.InputPeerUser:
    # ResolveUsernameRequest bypasses the session's cached username mapping.
    result = await rpc("Проверка dev-бота", client(functions.contacts.ResolveUsernameRequest(DEV_USERNAME)))
    require(isinstance(result.peer, types.PeerUser) and result.peer.user_id == bot_id,
            "ID dev-бота не совпал. Сообщения не отправлены.")
    users = [user for user in result.users if isinstance(user, types.User) and user.id == bot_id]
    require(len(users) == 1, "Не удалось подтвердить dev-бота.")
    user = users[0]
    require(user.bot and (user.username or "").lower() == DEV_USERNAME and user.access_hash is not None,
            "Username или тип dev-бота не совпал. Сообщения не отправлены.")
    return types.InputPeerUser(user.id, user.access_hash)


def text_of(message: Message) -> str:
    return message.raw_text.replace("\ufe0f", "")


def inline_buttons(message: Message) -> list[Any]:
    markup = message.reply_markup
    if not isinstance(markup, types.ReplyInlineMarkup):
        return []
    return [button for row in markup.rows for button in row.buttons]


def callback_buttons(message: Message) -> list[types.KeyboardInlineButton]:
    return [button for button in inline_buttons(message)
            if isinstance(button, types.KeyboardInlineButton)
            and isinstance(button.type, types.InlineButtonTypeCallback) and not button.type.requires_password]


def button_label(button: Any) -> str:
    return button.text.replace("\ufe0f", "")


def callback_document(
    message: Message, label: str, action: str, doc_id: str | None = None
) -> tuple[str, types.KeyboardInlineButton]:
    # This is the mutation allowlist, independent of labels supplied by the bot.
    arguments = {"cat": [b"other"], "ga": [b"other"], "gpk": [], "oc": [b"s"], "snd": []}
    require(action in arguments, "Недопустимое действие E2E.")
    selected = [b for b in callback_buttons(message) if button_label(b) == label]
    require(len(selected) == 1, "Ожидаемая кнопка отсутствует или неоднозначна.")
    parts = selected[0].type.data.split(b":")
    require(len(parts) == 3 + len(arguments[action]) and parts[:2] == [b"d", action.encode()]
            and parts[3:] == arguments[action]
            and re.fullmatch(rb"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", parts[2]),
            "Данные кнопки не соответствуют разрешённому действию E2E.")
    selected_id = parts[2].decode("ascii")
    require(doc_id is None or selected_id == doc_id, "Кнопка относится к другому документу.")
    return selected_id, selected[0]


class BotChat:
    def __init__(self, client: TelegramClient, peer: types.InputPeerUser) -> None:
        self.client = client
        self.peer = peer

    def from_bot(self, message: Message | None) -> bool:
        return (message is not None and not message.out
                and message.chat_id == self.peer.user_id and message.sender_id == self.peer.user_id)

    async def send(self, text: str) -> int:
        message = await rpc("Отправка сообщения", self.client.send_message(self.peer, text, parse_mode=None))
        require(message.out and message.chat_id == self.peer.user_id, "Не подтверждена отправка в dev-чат.")
        return message.id

    async def upload(self, files: Any, caption: str) -> int:
        before = await self.latest_id()
        result = await rpc("Отправка синтетического файла", self.client.send_file(
            self.peer, files, caption=caption, force_document=True, parse_mode=None), UPLOAD_TIMEOUT)
        messages = result if isinstance(result, list) else [result]
        expected = len(files) if isinstance(files, list) else 1
        require(len(messages) == expected and all(m.out and m.chat_id == self.peer.user_id for m in messages),
                "Не подтверждена отправка всех файлов в dev-чат.")
        if expected > 1:
            groups = {m.grouped_id for m in messages}
            require(len(groups) == 1 and None not in groups, "Telegram не подтвердил единый альбом.")
        last = max(m.id for m in messages)
        # Detect any competing activity while Telegram was sending the album.
        expected_ids = {m.id for m in messages}
        history = await self.history(before)
        require({m.id for m in history if m.out} == expected_ids
                and all(m.id > last or m.id in expected_ids for m in history),
                "В dev-чате обнаружены другие действия во время отправки.")
        return last

    async def latest_id(self) -> int:
        messages = await rpc("Проверка границы сообщений", self.client.get_messages(self.peer, limit=1))
        return messages[0].id if messages else 0

    async def history(self, after: int) -> list[Message]:
        messages = await rpc("Чтение новых ответов", self.client.get_messages(self.peer, min_id=after, limit=50))
        require(len(messages) < 50, "Слишком много новых сообщений в dev-чате.")
        return [m for m in messages if m.id > after]

    async def recent(self, after: int) -> list[Message]:
        return [m for m in await self.history(after) if self.from_bot(m)]

    async def single_screen(self, after: int) -> Message | None:
        messages = await self.history(after)
        if not messages:
            return None
        require(len(messages) == 1 and self.from_bot(messages[0]),
                "В dev-чате есть другие сообщения после действия, выбор кнопки небезопасен.")
        return messages[0]

    async def wait_screen(self, after: int, matches: Matcher, phase: str) -> Message:
        async def compare():
            message = await self.single_screen(after)
            if message is not None:
                require(matches(message), f"{phase}: неожиданный экран dev-бота.")
            return message

        return await poll(compare, phase, REPLY_TIMEOUT)

    async def current(self, message_id: int) -> Message:
        message = await rpc("Чтение обновлённого ответа", self.client.get_messages(self.peer, ids=message_id))
        require(self.from_bot(message) and message.id == message_id, "Ответ dev-бота исчез или изменился.")
        return message

    async def wait_new(self, after: int, matches: Matcher, phase: str, timeout: float = REPLY_TIMEOUT) -> Message:
        async def compare():
            selected = [m for m in await self.recent(after) if matches(m)]
            require(len(selected) <= 1, f"{phase}: неоднозначный ответ.")
            return selected[0] if selected else None

        return await poll(compare, phase, timeout)

    async def wait_edit(
        self, message_id: int, matches: Matcher, phase: str, timeout: float = REPLY_TIMEOUT
    ) -> Message:
        async def compare():
            message = await self.current(message_id)
            return message if matches(message) else None

        return await poll(compare, phase, timeout)

    async def click(
        self, message: Message, after: int, label: str, action: str, doc_id: str | None = None
    ) -> str:
        fresh = await self.single_screen(after)
        require(fresh is not None and fresh.id == message.id and text_of(fresh) == text_of(message)
                and fresh.reply_markup == message.reply_markup, "Ожидаемый экран исчез или изменился.")
        selected_id, button = callback_document(fresh, label, action, doc_id)
        await rpc("Нажатие кнопки", self.client(functions.messages.GetBotCallbackAnswerRequest(
            peer=self.peer, msg_id=fresh.id, data=button.type.data)))
        return selected_id

    async def download(self, message: Message) -> bytes:
        return await rpc("Получение PDF", self.client.download_media(message, file=bytes))


async def poll(read: Callable[[], Awaitable[Any]], phase: str, timeout: float) -> Any:
    try:
        async with asyncio.timeout(timeout):
            while True:
                value = await read()
                if value is not None:
                    return value
                await asyncio.sleep(1)
    except TimeoutError:
        raise SmokeFailure(f"{phase}: истекло время ожидания.") from None

"""Local config of the E2E runs: permission checks, credentials, the dev bot and the run lock."""

from collections.abc import Iterator
from contextlib import contextmanager
from dataclasses import dataclass
import fcntl
import json
import os
from pathlib import Path
import re
import stat
from typing import Any


# A fixed private directory keeps credentials, sessions and dumps out of the worktree.
PRIVATE_DIR = Path.home() / ".most-e2e"
REPO = Path(__file__).resolve().parents[2]


class ScenarioFailure(Exception):
    """A failed check. Its message is a fixed text without chat content, so it may be printed."""


def require(condition: object, reason: str) -> None:
    if not condition:
        raise ScenarioFailure(reason)


@dataclass(frozen=True)
class BotConfig:
    """The dev bot of one scenario. public_sticker_set is a set of somebody else, for Most Stickers only."""

    id: int
    username: str
    public_sticker_set: str | None


@dataclass(frozen=True)
class LocalConfig:
    session: Path
    api_id: int
    api_hash: str
    bot: BotConfig


def private_directory(path: Path) -> Path:
    """Creates the directory if needed and checks that only its owner can open it."""
    require(not path.resolve().is_relative_to(REPO), "Локальные данные должны находиться за пределами репозитория.")
    path.mkdir(mode=0o700, exist_ok=True)
    info = path.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid() and not info.st_mode & 0o077,
            f"Каталог {path.name} должен иметь права 700 и не быть ссылкой.")
    return path


def private_file(path: Path) -> None:
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and not info.st_mode & 0o077,
            f"{path.name} должен быть обычным файлом с правами 600.")
    require(info.st_nlink == 1, f"{path.name} не должен иметь жёстких ссылок.")


@contextmanager
def run_lock(directory: Path = PRIVATE_DIR) -> Iterator[None]:
    """Lets only one run at a time use the session and the dev chats."""
    path = private_directory(directory) / "run.lock"
    fd = os.open(path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "rb") as lock:
        private_file(path)
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ScenarioFailure("Другой локальный E2E уже запущен.") from None
        yield


def read_config(bot: str, directory: Path = PRIVATE_DIR) -> LocalConfig:
    """Reads the credentials and the section of the given bot; the other bot may be absent."""
    path = private_directory(directory) / "config.json"
    require(path.exists(), "Создай ~/.most-e2e/config.json по инструкции из README.")
    private_file(path)
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except ValueError:
        raise ScenarioFailure("config.json: это не JSON.") from None
    require(isinstance(data, dict), "config.json: нужен объект с api_id, api_hash и bots.")
    api_id, api_hash = data.get("api_id"), data.get("api_hash")
    require(type(api_id) is int and api_id > 0, "config.json: проверь api_id.")
    require(isinstance(api_hash, str) and re.fullmatch(r"[0-9a-fA-F]{32}", api_hash), "config.json: проверь api_hash.")
    for session in directory.glob("telegram.session*"):
        private_file(session)
    return LocalConfig(directory / "telegram.session", api_id, api_hash, bot_config(data.get("bots"), bot))


def bot_config(bots: Any, bot: str) -> BotConfig:
    section = bots.get(bot) if isinstance(bots, dict) else None
    require(isinstance(section, dict), f"config.json: добавь раздел bots.{bot}.")
    bot_id, username = section.get("dev_bot_id"), section.get("dev_bot_username")
    sticker_set = section.get("public_sticker_set")
    require(type(bot_id) is int and bot_id > 0, f"config.json: проверь bots.{bot}.dev_bot_id.")
    require(isinstance(username, str), f"config.json: проверь bots.{bot}.dev_bot_username.")
    username = username.removeprefix("@").lower()
    # The name is the guard against a run in the production bot.
    require(re.fullmatch(r"[a-z0-9_]{4,32}", username) and "dev" in username.split("_"),
            f"config.json: bots.{bot}.dev_bot_username — не dev-бот: нужна отдельная часть dev, как в most_dev_bot.")
    require(sticker_set is None or isinstance(sticker_set, str) and re.fullmatch(r"[A-Za-z0-9_]{1,64}", sticker_set),
            f"config.json: bots.{bot}.public_sticker_set — это имя набора без ссылки.")
    return BotConfig(bot_id, username, sticker_set)

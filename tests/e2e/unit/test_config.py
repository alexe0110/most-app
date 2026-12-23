"""Checks of the local config that keep credentials private and production bots out of reach."""

import json
import os
from pathlib import Path
from typing import Any

import pytest

from config import REPO, ScenarioFailure, private_directory, read_config, run_lock


FILES = {"dev_bot_id": 1234567890, "dev_bot_username": "@Most_Files_dev_bot"}
STICKERS = {"dev_bot_id": 1234567891, "dev_bot_username": "example_dev_bot", "public_sticker_set": "ExampleSet"}


@pytest.fixture
def directory(tmp_path: Path) -> Path:
    return private_directory(tmp_path / "e2e")


def write_config(directory: Path, **changes: Any) -> Path:
    config = {"api_id": 123456, "api_hash": "0123456789abcdef" * 2, "bots": {"files": FILES, "stickers": STICKERS}}
    path = directory / "config.json"
    path.write_text(json.dumps(config | changes), encoding="utf-8")
    path.chmod(0o600)
    return path


def test_reads_the_section_of_the_bot(directory: Path) -> None:
    write_config(directory)
    files, stickers = read_config("files", directory), read_config("stickers", directory)
    assert (files.bot.id, files.bot.username, files.bot.public_sticker_set) == (1234567890, "most_files_dev_bot", None)
    assert stickers.bot.public_sticker_set == "ExampleSet"
    assert files.session == directory / "telegram.session"


def test_other_bot_may_be_absent(directory: Path) -> None:
    write_config(directory, bots={"files": FILES})
    assert read_config("files", directory).bot.id == FILES["dev_bot_id"]
    with pytest.raises(ScenarioFailure, match="bots.stickers"):
        read_config("stickers", directory)


@pytest.mark.parametrize(("changes", "reason"), [
    ({"api_id": "123456"}, "api_id"),
    ({"api_id": True}, "api_id"),
    ({"api_hash": "short"}, "api_hash"),
    ({"bots": None}, "bots.files"),
    ({"bots": {"files": FILES | {"dev_bot_id": 0}}}, "dev_bot_id"),
    ({"bots": {"files": FILES | {"dev_bot_username": None}}}, "dev_bot_username"),
    ({"bots": {"files": FILES | {"dev_bot_username": "most_files_bot"}}}, "dev"),
    ({"bots": {"files": FILES | {"dev_bot_username": "mostdevbot"}}}, "dev"),
    ({"bots": {"files": FILES | {"dev_bot_username": "device_files_bot"}}}, "dev"),
    ({"bots": {"files": FILES | {"public_sticker_set": "https://t.me/addstickers/X"}}}, "public_sticker_set"),
])
def test_rejects_a_wrong_config(directory: Path, changes: dict[str, Any], reason: str) -> None:
    write_config(directory, **changes)
    with pytest.raises(ScenarioFailure, match=reason):
        read_config("files", directory)


def test_rejects_a_missing_or_broken_file(directory: Path) -> None:
    with pytest.raises(ScenarioFailure, match="Создай"):
        read_config("files", directory)
    write_config(directory).write_text("{", encoding="utf-8")
    with pytest.raises(ScenarioFailure, match="не JSON"):
        read_config("files", directory)


@pytest.mark.parametrize("name", ["config.json", "telegram.session", "telegram.session-journal"])
def test_rejects_files_open_to_others(directory: Path, name: str) -> None:
    write_config(directory)
    path = directory / name
    path.touch()
    path.chmod(0o640)
    with pytest.raises(ScenarioFailure, match="правами 600"):
        read_config("files", directory)


def test_rejects_links_to_files(directory: Path, tmp_path: Path) -> None:
    config = write_config(directory)
    os.link(config, tmp_path / "copy.json")
    with pytest.raises(ScenarioFailure, match="жёстких ссылок"):
        read_config("files", directory)
    config.unlink()
    config.symlink_to(tmp_path / "copy.json")
    with pytest.raises(ScenarioFailure, match="обычным файлом"):
        read_config("files", directory)


def test_rejects_an_unsafe_directory(tmp_path: Path) -> None:
    shared = tmp_path / "shared"
    shared.mkdir()
    shared.chmod(0o750)
    link = tmp_path / "link"
    link.symlink_to(private_directory(tmp_path / "private"))
    inside = REPO / "tests" / "e2e" / "local-data"
    for path, reason in ((shared, "права 700"), (link, "не быть ссылкой"), (inside, "за пределами репозитория")):
        with pytest.raises(ScenarioFailure, match=reason):
            private_directory(path)
    assert not inside.exists()


def test_lock_lets_one_run_in(directory: Path) -> None:
    with run_lock(directory):
        with pytest.raises(ScenarioFailure, match="уже запущен"), run_lock(directory):
            pass
    with run_lock(directory):
        pass


def test_lock_does_not_follow_a_link(directory: Path, tmp_path: Path) -> None:
    (directory / "run.lock").symlink_to(tmp_path / "elsewhere")
    with pytest.raises(OSError), run_lock(directory):
        pass
    assert not (tmp_path / "elsewhere").exists()

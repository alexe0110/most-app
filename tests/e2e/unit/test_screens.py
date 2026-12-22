"""Readers of the bots' screens and the shape of their vocabularies."""

import pytest
from telethon import types

from config import ScenarioFailure
from dump import BotWords, numberless
import screens_files
import screens_stickers


SETTINGS = "Облако: не подключено\nДокументов: 12\n📥 Только в Telegram: 7"


def test_count() -> None:
    assert screens_files.count(SETTINGS, "Документов") == 12
    assert screens_files.count(SETTINGS, "⚠ Не загрузились", optional=True) == 0
    with pytest.raises(ScenarioFailure):
        screens_files.count(SETTINGS, "⚠ Не загрузились")


def test_category_count() -> None:
    labels = ("Работа (3)", "Другое (15)", "⏰ Сроки (2)")
    rows = [types.KeyboardInlineButtonRow([types.KeyboardInlineButton(label, types.InlineButtonTypeCallback(b""))])
            for label in labels]
    catalog = types.Message(1, types.PeerUser(1), message="Твои документы:", reply_markup=types.ReplyInlineMarkup(rows))
    assert screens_files.category_count(catalog, "Другое") == 15
    assert screens_files.category_count(catalog, "Авто") == 0


@pytest.mark.parametrize("words", [screens_files.WORDS, screens_stickers.WORDS])
def test_vocabulary_is_written_the_way_it_is_compared(words: BotWords) -> None:
    for word in words.titles | words.labels | words.reasons:
        assert word == numberless(word) and "\ufe0f" not in word and "\xa0" not in word

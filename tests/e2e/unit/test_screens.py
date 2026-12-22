"""Readers of the bots' screens and the shape of their vocabularies. The screens are written after docs/products."""

from types import SimpleNamespace

import pytest
from telethon import types
from telethon.tl.custom import Message

from config import ScenarioFailure
from dump import BotWords, numberless
import screens_files
from screens_files import GOOGLE, YANDEX, Cloud, Counts
import screens_stickers


RUN = "e2e-f4-1a2b3c4d"
SETTINGS = "Облако: не подключено\n\nДокументов: 12"
CLOUD_SETTINGS = "Google Диск: подключён ✅\n\nДокументов: 12\n☁️ В облаке: 5\n📥 Только в Telegram: 7"
CARD = f"🖼 {RUN}\n🗂 Другое · PNG · 1\u00a0КБ\n📅 Сохранён 22.12.2026\n"
YANDEX_COPY = f"☁️ Загружен на Яндекс Диск · копия в Telegram\nФайл «{RUN}.png» в папке «Другое»."


def screen(text: str, *labels: str) -> Message:
    rows = [types.KeyboardInlineButtonRow([types.KeyboardInlineButton(label, types.InlineButtonTypeCallback(b""))])
            for label in labels]
    return types.Message(1, types.PeerUser(1), message=text, reply_markup=types.ReplyInlineMarkup(rows))


def test_count() -> None:
    assert screens_files.count(SETTINGS, "Документов") == 12
    assert screens_files.count(SETTINGS, "⚠ Не загрузились", optional=True) == 0
    with pytest.raises(ScenarioFailure):
        screens_files.count(SETTINGS, "⚠ Не загрузились")


@pytest.mark.parametrize(("text", "expected"), [
    (SETTINGS, Counts(12, 0, 0)),
    (CLOUD_SETTINGS, Counts(12, 5, 7)),
])
def test_counts(text: str, expected: Counts) -> None:
    assert screens_files.counts(screen(text)) == expected


def test_category_count() -> None:
    catalog = screen("Твои документы:", "📨 Входящие (4)", "Работа (3)", "Другое (15)", "⏰ Сроки (2)")
    assert screens_files.category_count(catalog, "Другое") == 15
    assert screens_files.category_count(catalog, "📨 Входящие") == 4
    assert screens_files.category_count(catalog, "Авто") == 0


@pytest.mark.parametrize(("text", "category", "expected"), [
    (CARD, "", True),
    (CARD, "Другое", True),
    (CARD.replace("🖼", "📄"), "Другое", True),
    (f"Этот документ у тебя уже есть:\n{CARD}", "Другое", True),
    # The card before the change of the category has the same title.
    (CARD, "Работа", False),
    (CARD.replace(RUN, f"{RUN}-new"), "", False),
    (CARD.replace(RUN, f"старый {RUN}"), "", False),
    (f"{RUN} · Другое", "", False),
    (f"Удалить «{RUN}»? Вернуть его будет нельзя.", "", False),
    (f"✅ Загрузил 1 из 1\n📁 Другое · 1\n• ✅ {RUN}", "", False),
])
def test_is_card(text: str, category: str, expected: bool) -> None:
    assert screens_files.is_card(screen(text), RUN, category) is expected


@pytest.mark.parametrize(("place", "cloud", "expected"), [
    ("☁️ Google Диск · копия в Telegram", GOOGLE, True),
    ("⏳ Загружаю на Google Диск…", GOOGLE, False),
    ("⏳ Обновляю на Google Диске…", GOOGLE, False),
    ("⚠️ Не удалось обновить на Google Диске", GOOGLE, False),
    ("☁️ Google Диск · копия в Telegram", YANDEX, False),
    (YANDEX_COPY, YANDEX, True),
    # Yandex Disk keeps the name and the folder of the copy, so another name is another copy.
    (YANDEX_COPY.replace(RUN, f"{RUN}-new"), YANDEX, False),
    ("⏳ Загружаю на Яндекс Диск…", YANDEX, False),
])
def test_is_stored(place: str, cloud: Cloud, expected: bool) -> None:
    assert screens_files.is_stored(screen(CARD + place), cloud, f"{RUN}.png", "Другое") is expected


def test_every_cloud_describes_the_copy_after_an_edit() -> None:
    names = [cloud.edited_file.format(old="old", new="new") for cloud in (GOOGLE, YANDEX)]
    assert names == ["new.png", "old.png"]
    for cloud in (GOOGLE, YANDEX):
        assert "a.pdf" in cloud.check_large.format(file="a.pdf")
        assert all(part in cloud.check.format(file="a.png", folder="Работа") for part in ("a.png", "Работа"))


@pytest.mark.parametrize(("text", "expected"), [
    (f"✅ Загрузил на Google Диск 2 документа\n📁 Другое · 2\n• ✅ {RUN} (1)\n• ✅ {RUN} (2)", True),
    (f"✅ Загрузил 3 из 3\n📁 Другое · 3\n• ✅ {RUN}\n• ✅ {RUN} (1)\n• ✅ {RUN} (2)", True),
    (f"⏳ Загружаю на Google Диск · 1 из 2\n📁 Другое · 2\n• ✅ {RUN} (1)\n• ⏳ {RUN} (2)", False),
    (f"⚠️ Загрузил 1 из 2\n📁 Другое · 2\n• ✅ {RUN} (1)\n• ⚠️ {RUN} (2) — доступ отозван", False),
    (f"✅ Загрузил на Google Диск 1 документ\n📁 Другое · 1\n• ✅ {RUN} (1)", False),
])
def test_is_all_loaded(text: str, expected: bool) -> None:
    assert screens_files.is_all_loaded(screen(text), [f"{RUN} (1)", f"{RUN} (2)"]) is expected


@pytest.mark.parametrize(("text", "expected"), [
    (CARD, True),
    (f"⚠️ Загрузил 3 из 4\n📁 Другое · 4\n• ✅ {RUN} (1)\n• ⚠️ {RUN} — больше 20\u00a0МБ", True),
    (f"✅ Загрузил 1 из 1\n📁 Другое · 1\n• ✅ {RUN} (1)", False),
    ("В какую категорию сохранить?", False),
])
def test_is_saved(text: str, expected: bool) -> None:
    assert screens_files.is_saved(screen(text), RUN) is expected


@pytest.mark.parametrize(("label", "expected"), [
    (f"☁️ 🖼 {RUN}", f"☁ 🖼 {RUN}"),
    (f"📄 {RUN}", f"📄 {RUN}"),
    (f"📄 {RUN} (1)", ""),
    ("📄 Паспорт", ""),
])
def test_document_label(label: str, expected: str) -> None:
    assert screens_files.document_label(screen("Нашёл 2 документа:", "📄 Другой", label), RUN) == expected


@pytest.mark.parametrize(("text", "labels", "expected"), [
    ("Нашёл 1 документ:", (f"📄 {RUN}-2",), True),
    (f"Ничего не нашёл по «{RUN}».", (), True),
    ("Документ удалён 🗑", ("📂 Мои документы",), True),
    ("Нашёл 1 документ:", (f"📄 {RUN}",), False),
    (f"Удалить «{RUN}»? Вернуть его будет нельзя.", ("Да, удалить", "Отмена"), False),
    ("Что-то пошло не так. Попробуй ещё раз через минуту — твои документы на месте.", (), False),
])
def test_is_deleted(text: str, labels: tuple[str, ...], expected: bool) -> None:
    assert screens_files.is_deleted(screen(text, *labels), RUN) is expected


def test_inline_result() -> None:
    similar, exact = SimpleNamespace(title=f"{RUN}-new"), SimpleNamespace(title=RUN)
    assert screens_files.inline_result([similar, exact], RUN) is exact
    assert screens_files.inline_result([similar], RUN) is None


@pytest.mark.parametrize("words", [screens_files.WORDS, screens_stickers.WORDS])
def test_vocabulary_is_written_the_way_it_is_compared(words: BotWords) -> None:
    for word in words.titles | words.labels | words.reasons:
        assert word == numberless(word) and "\ufe0f" not in word and "\xa0" not in word

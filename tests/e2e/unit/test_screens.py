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


UNCONFIRMED = "Документ удалён. Не удалось подтвердить удаление файла на Google Диске. Проверь облако."
LEFT_IN_CLOUD = "Документ удалён. Файл остался на Google Диске — удали его вручную."
ADDED = f"✅ Добавил в пак «{RUN}-a» (2 из 120)."
SIZES = ("3×3 · 9", "4×4 · 16", "6×6 · 36", "7×7 · 49")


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


@pytest.mark.parametrize(("place", "cloud", "expected"), [
    ("⏳ Обновляю на Google Диске…", GOOGLE, True),
    ("☁️ Google Диск · копия в Telegram", GOOGLE, True),
    ("⚠️ Не удалось обновить на Google Диске", GOOGLE, False),
    ("⚠️ Не удалось обновить на Google Диске: нет доступа", GOOGLE, False),
    ("📥 Файла нет на Google Диске, копия осталась в Telegram", GOOGLE, False),
    (YANDEX_COPY, YANDEX, False),
    (f"{YANDEX_COPY}\nЕсли копия есть на Яндекс Диске, проверь её вручную.", YANDEX, True),
])
def test_is_edited(place: str, cloud: Cloud, expected: bool) -> None:
    assert screens_files.is_edited(screen(CARD + place), cloud) is expected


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
    ("Документ удалил в Telegram. Файл на Яндекс Диске не менял. Если нужно, проверь копию.", (), True),
    (UNCONFIRMED, (), False),
    (LEFT_IN_CLOUD, (), False),
    ("Нашёл 1 документ:", (f"📄 {RUN}",), False),
    (f"Удалить «{RUN}»? Вернуть его будет нельзя.", ("Да, удалить", "Отмена"), False),
    ("Что-то пошло не так. Попробуй ещё раз через минуту — твои документы на месте.", (), False),
])
def test_is_deleted(text: str, labels: tuple[str, ...], expected: bool) -> None:
    assert screens_files.is_deleted(screen(text, *labels), RUN) is expected


@pytest.mark.parametrize(("text", "expected"), [
    (UNCONFIRMED, True),
    (LEFT_IN_CLOUD, True),
    ("Документ удалён 🗑", False),
    ("Документ удалил в Telegram. Файл на Яндекс Диске не менял. Если нужно, проверь копию.", False),
    (f"Удалить «{RUN}»? Файл на Google Диске попадёт в корзину.", False),
])
def test_is_file_left(text: str, expected: bool) -> None:
    assert screens_files.is_file_left(screen(text)) is expected


def test_inline_result() -> None:
    similar, exact = SimpleNamespace(title=f"{RUN}-new"), SimpleNamespace(title=RUN)
    assert screens_files.inline_result([similar, exact], RUN) is exact
    assert screens_files.inline_result([similar], RUN) is None


@pytest.mark.parametrize(("text", "expected"), [
    (ADDED, True),
    (f"Удалить пак «{RUN}-a @most_dev_bot»? Он пропадёт из Telegram у всех, кто его добавил.", True),
    (ADDED.replace("-a»", "-b»"), False),
    (ADDED.replace("-a»", "-a 2»"), False),
    (ADDED.replace("«e2e", "«старый e2e"), False),
    ("✅ Добавил в пак «Мои стикеры» (2 из 120).", False),
])
def test_names_pack(text: str, expected: bool) -> None:
    assert screens_stickers.names_pack(screen(text), f"{RUN}-a") is expected


@pytest.mark.parametrize(("labels", "expected"), [
    ((f"✅ {RUN}-b", f"📦 {RUN}-a"), f"📦 {RUN}-a"),
    ((f"✅ {RUN}-a", "📦 Мои стикеры"), f"✅ {RUN}-a"),
    ((f"📦 {RUN}-a @mo…",), f"📦 {RUN}-a @mo…"),
    ((f"📦 {RUN}-a 2", f"📦 {RUN}-b", "📦 Мои стикеры"), ""),
    ((), ""),
])
def test_pack_label(labels: tuple[str, ...], expected: str) -> None:
    assert screens_stickers.pack_label(screen("Твои стикер-паки.", *labels, "🧩 Мозаики"), f"{RUN}-a") == expected


@pytest.mark.parametrize(("text", "expected"), [
    ("Твои стикер-паки. Новые стикеры попадают в текущий — он первый в списке и отмечен ✅.", True),
    ("Твои стикер-паки. Текущего нет: следующий стикер начнёт новый пак.", True),
    ("Стикер-паков пока нет. Пришли картинку — сделаю первый стикер.", True),
    ("Паков пока нет. Пришли картинку — сделаю первый стикер.", True),
    ("Твои мозаики. Каждая — отдельный пак эмодзи.", False),
])
def test_is_pack_list(text: str, expected: bool) -> None:
    assert screens_stickers.is_pack_list(screen(text)) is expected


PREVIEW = "Сделать мозаику 4×4 из 16 эмодзи?\nЛинии — только на превью, в самих эмодзи их нет."


@pytest.mark.parametrize(("text", "labels", "grid", "used_up"), [
    (PREVIEW, (*SIZES, "Сделать мозаику", "⬅️ Назад"), "3×3 · 9", False),
    (PREVIEW + "\n\nБесплатных мозаик осталось: 1 из 3 за 30 дней, на эту уйдёт одна.", SIZES[::-1], "3×3 · 9", False),
    (PREVIEW + "\n\nБесплатные мозаики закончились, на эту уйдёт одна купленная. Купленных осталось: 4.",
     (*SIZES, "Сделать за 1 купленную"), "3×3 · 9", True),
    ("Мозаика 4×4 из 16 эмодзи.\n\nБесплатные мозаики закончились: 3 за 30 дней. С Pro — без ограничений.",
     ("⭐ Pro за 99 звёзд", "⬅️ Назад"), "", True),
    ("Какой эмодзи у стикера?", ("😎", "🧩 Мозаика из эмодзи"), "", False),
])
def test_mosaic_sizes(text: str, labels: tuple[str, ...], grid: str, used_up: bool) -> None:
    sizes = screen(text, *labels)
    assert (screens_stickers.smallest_grid(sizes), screens_stickers.no_free_mosaics(sizes)) == (grid, used_up)


@pytest.mark.parametrize(("text", "labels", "photo", "grid", "expected"), [
    (PREVIEW, ("3×3 · 9", "Сделать мозаику"), True, "", True),
    (PREVIEW, ("3×3 · 9", "Сделать мозаику"), True, "4×4 · 16", True),
    # The preview from before the press on another grid.
    (PREVIEW, ("3×3 · 9", "Сделать мозаику"), True, "3×3 · 9", False),
    ("⏳ Готовлю превью мозаики…", (), True, "", False),
    # Telegram did not take the photo: there is no preview, only an offer to go on without it.
    ("⚠️ Telegram не принял превью. Мозаику я ещё не делал: " + PREVIEW, ("Сделать мозаику",), False, "", False),
    # A purchased mosaic is never spent.
    (PREVIEW, ("3×3 · 9", "Сделать за 1 купленную"), True, "", False),
])
def test_is_mosaic_preview(text: str, labels: tuple[str, ...], photo: bool, grid: str, expected: bool) -> None:
    message = screen(text, *labels)
    if photo:
        message.media = types.MessageMediaPhoto(photo=types.Photo(1, 1, b"", None, [], 1))
    assert screens_stickers.is_mosaic_preview(message, grid) is expected


@pytest.mark.parametrize(("attribute", "label", "expected"), [
    (types.DocumentAttributeSticker("😎", types.InputStickerSetID(1, 1)), "↩️ Отменить добавление", True),
    (types.DocumentAttributeSticker("😎", types.InputStickerSetID(1, 1)), "🗑 Удалить из пака", False),
    (types.DocumentAttributeFilename("a.png"), "↩️ Отменить добавление", False),
])
def test_is_new_sticker(attribute: object, label: str, expected: bool) -> None:
    message = screen("", label)
    message.media = types.MessageMediaDocument(
        document=types.Document(1, 1, b"", None, "image/webp", 1, 1, [attribute]))
    assert screens_stickers.is_new_sticker(message) is expected


def test_is_same_mosaic() -> None:
    link = "https://t.me/addemoji/e1_by_most_dev_bot"
    card = screen("📦 «Мозаика»\nМозаика 3×3, эмодзи: 9.", "🗑 Удалить пак")
    card.reply_markup.rows[0].buttons.append(
        types.KeyboardInlineButton("🧩 Открыть пак", types.InlineButtonTypeUrl(link)))
    assert screens_stickers.is_same_mosaic(card, link)
    assert not screens_stickers.is_same_mosaic(card, link.replace("e1", "e2"))
    assert not screens_stickers.is_same_mosaic(None, link)


@pytest.mark.parametrize("words", [screens_files.WORDS, screens_stickers.WORDS])
def test_vocabulary_is_written_the_way_it_is_compared(words: BotWords) -> None:
    for word in words.titles | words.labels | words.reasons | words.between_titles:
        assert word == numberless(word) and "\ufe0f" not in word and "\xa0" not in word

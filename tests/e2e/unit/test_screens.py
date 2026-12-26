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
SETTINGS = "⚙️ Настройки\n\n☁️ Облако не подключено\nОтправка в другие чаты включена\n\n12 документов"
CLOUD_SETTINGS = ("⚙️ Настройки\n\n☁️ Google Диск подключён\nОтправка в другие чаты выключена\n\n"
                  "12 документов\n• На Google Диске — 5\n• На Google Диске, в другом аккаунте — 1\n"
                  "• На Яндекс Диске — 2\n• Только в Telegram — 4\n\nВ очереди на загрузку — 1")
HEAD = f"📁 {RUN}\nДругое · PNG · 64×64 · 1\u00a0КБ"
CARD = f"{HEAD}\n\n☁️ Telegram"
SCREEN_MORE = f"{HEAD}\nСохранён 22.12.2026"
ON_GOOGLE = "☁️ Telegram · Google Диск"
ON_YANDEX = "☁️ Telegram · Яндекс Диск"
COPY = (f"☁️ Копия на Яндекс Диске\n\nПапка «Другое»\nИмя файла\n{RUN}.png\n\n"
        "Если изменишь или удалишь документ в боте, файл на Яндекс Диске останется без изменений.")
SYNC_FAILED = "⚠️ Не удалось обновить файл на Google Диске. Изменения сохранены в Telegram."


UNCONFIRMED = "⚠️ Документ удалён. Не удалось подтвердить удаление файла на Google Диске. Проверь облако."
LEFT_IN_CLOUD = "🗑️ Документ удалён. Файл остался на Google Диске — удали его вручную."
DELETED_YANDEX = ("🗑️ Документ удалён из каталога. Файл на Яндекс Диске не менял. "
                  "Если нужно, проверь копию в папке приложения.")
QUESTION = f"🗑️ Удалить «{RUN}»?\n\nДокумент исчезнет из каталога."
ADDED = f"✅ Добавил в пак «{RUN}-a» (2 из 120)."
SIZES = ("3×3 · 9", "4×4 · 16", "6×6 · 36", "7×7 · 49")


def screen(text: str, *labels: str) -> Message:
    rows = [types.KeyboardInlineButtonRow([types.KeyboardInlineButton(label, types.InlineButtonTypeCallback(b""))])
            for label in labels]
    return types.Message(1, types.PeerUser(1), message=text, reply_markup=types.ReplyInlineMarkup(rows))


def test_count() -> None:
    text = screens_files.text_of(screen(CLOUD_SETTINGS))
    assert screens_files.count(text, "На Google Диске") == 5
    assert screens_files.count(text, "Результат загрузки неизвестен") == 0
    with pytest.raises(ScenarioFailure):
        screens_files.count(f"{text}\n{text}", "На Google Диске")


@pytest.mark.parametrize(("text", "cloud", "expected"), [
    (SETTINGS, None, Counts(12, 0, 0)),
    (SETTINGS.replace("12 документов", "Документов пока нет"), None, Counts(0, 0, 0)),
    (SETTINGS.replace("12 документов", "1 документ"), None, Counts(1, 0, 0)),
    (CLOUD_SETTINGS, GOOGLE, Counts(12, 5, 4)),
    # A copy in the cloud that is not connected is not one of the connected cloud.
    (CLOUD_SETTINGS, YANDEX, Counts(12, 2, 4)),
])
def test_counts(text: str, cloud: Cloud | None, expected: Counts) -> None:
    assert screens_files.is_settings(screen(text))
    assert screens_files.counts(screen(text), cloud) == expected


def test_a_screen_without_the_total_is_not_settings() -> None:
    cloud_section = screen("☁️ Google Диск подключён\n\nВ очереди на загрузку — 1")
    assert not screens_files.is_settings(cloud_section)
    with pytest.raises(ScenarioFailure):
        screens_files.counts(cloud_section, GOOGLE)


@pytest.mark.parametrize("labels", [
    ("Входящие · 4", "Работа · 3", "Другое · 15", "Сроки · 2"),
    # The same buttons without custom emoji.
    ("📥 Входящие · 4", "Работа · 3", "Другое · 15", "📅 Сроки · 2"),
])
def test_category_count(labels: tuple[str, ...]) -> None:
    catalog = screen("📁 Мои документы · 22", *labels)
    assert screens_files.category_count(catalog, "Другое") == 15
    assert screens_files.category_count(catalog, "Входящие") == 4
    assert screens_files.category_count(catalog, "Авто") == 0


@pytest.mark.parametrize(("text", "category", "expected"), [
    (CARD, "", True),
    (CARD, "Другое", True),
    (CARD.replace("📁", "💼").replace("Другое", "Работа"), "Работа", True),
    (f"Уже есть в твоих документах.\n\n{CARD}", "Другое", True),
    (f"{HEAD}\n\n📅 Действует до 31.12.2027\n\n{SYNC_FAILED}", "Другое", True),
    # The card before the change of the category has the same title.
    (CARD, "Работа", False),
    # The icon and the facts must be of one category.
    (CARD.replace("📁", "💼"), "", False),
    (CARD.replace(RUN, f"{RUN}-new"), "", False),
    (CARD.replace(RUN, f"старый {RUN}"), "", False),
    (SCREEN_MORE, "", False),
    (f"🖼️ {RUN}\nPNG · 1\u00a0КБ\n\nКуда сохранить документ?", "", False),
    (f"📁 {RUN}\n\nВ какую категорию перенести?", "", False),
    (f"📁 {RUN}\n\n📅 Действует до 31.12.2027", "", False),
    (f"{RUN} · Другое", "", False),
    (QUESTION, "", False),
    (f"☁️ Загружаю на Google Диск\n\nЗагрузил 1 из 2\n\n📁 Другое · 1\n• {RUN}", "", False),
])
def test_is_card(text: str, category: str, expected: bool) -> None:
    assert screens_files.is_card(screen(text), RUN, category) is expected


@pytest.mark.parametrize(("text", "expected"), [
    (SCREEN_MORE, True),
    (CARD, False),
    (SCREEN_MORE.replace(RUN, f"{RUN}-new"), False),
])
def test_is_more(text: str, expected: bool) -> None:
    assert screens_files.is_more(screen(text), RUN) is expected


@pytest.mark.parametrize(("place", "cloud", "expected"), [
    (ON_GOOGLE, GOOGLE, True),
    ("☁️ Telegram", GOOGLE, False),
    ("☁️ Загружаю на Google Диск…", GOOGLE, False),
    ("☁️ Обновляю на Google Диске…", GOOGLE, False),
    (SYNC_FAILED, GOOGLE, False),
    (ON_GOOGLE, YANDEX, False),
    (ON_YANDEX, YANDEX, True),
    (f"{ON_YANDEX}\n\nИзменение сохранено в Telegram. Если копия есть на Яндекс Диске, измени её вручную.", YANDEX, True),
    ("⚠️ Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку на Яндекс Диске.", YANDEX, False),
    ("☁️ Загружаю на Яндекс Диск…", YANDEX, False),
])
def test_is_stored(place: str, cloud: Cloud, expected: bool) -> None:
    assert screens_files.is_stored(screen(f"{HEAD}\n\n{place}"), cloud) is expected


@pytest.mark.parametrize(("text", "cloud", "expected"), [
    (COPY, YANDEX, True),
    # The copy keeps its name and folder, so another name is another copy.
    (COPY.replace(RUN, f"{RUN}-new"), YANDEX, False),
    (COPY.replace(".png", " (2).png"), YANDEX, False),
    (COPY.replace("Другое", "Работа"), YANDEX, False),
    (COPY.replace("\n\nПапка", "\n\nКопия в другом аккаунте, не в подключённом.\n\nПапка"), YANDEX, False),
    (f"{HEAD}\n\n{ON_YANDEX}", YANDEX, False),
    # Google Drive has no such screen.
    (COPY, GOOGLE, False),
])
def test_is_copy(text: str, cloud: Cloud, expected: bool) -> None:
    assert screens_files.is_copy(screen(text), cloud, f"{RUN}.png", "Другое") is expected


@pytest.mark.parametrize(("place", "cloud", "expected"), [
    ("☁️ Обновляю на Google Диске…", GOOGLE, True),
    (ON_GOOGLE, GOOGLE, True),
    (SYNC_FAILED, GOOGLE, False),
    ("⚠️ Нет доступа к Google Диску. Файл можно получить в Telegram.", GOOGLE, False),
    ("⚠️ Файла нет на Google Диске. Документ остался в Telegram.", GOOGLE, False),
    (ON_YANDEX, YANDEX, False),
    (f"{ON_YANDEX}\n\nИзменение сохранено в Telegram. Если копия есть на Яндекс Диске, измени её вручную.", YANDEX, True),
    # The bot does not know what is with the copy.
    ("⚠️ Файл на Яндекс Диске не менял. Проверь копию вручную. Документ в Telegram на месте.", YANDEX, False),
])
def test_is_edited(place: str, cloud: Cloud, expected: bool) -> None:
    assert screens_files.is_edited(screen(f"{HEAD}\n\n{place}"), cloud) is expected


def test_every_cloud_describes_the_copy_after_an_edit() -> None:
    names = [cloud.edited_file.format(old="old", new="new") for cloud in (GOOGLE, YANDEX)]
    assert names == ["new.png", "old.png"]
    for cloud in (GOOGLE, YANDEX):
        assert "a.pdf" in cloud.check_large.format(file="a.pdf")
        assert all(part in cloud.check.format(file="a.png", folder="Работа") for part in ("a.png", "Работа"))


@pytest.mark.parametrize(("text", "cloud", "expected"), [
    ("☁️ Загрузил 2 документа на Google Диск\n\n📁 Другое · 2", GOOGLE, True),
    # A document saved just before the batch may join it.
    ("☁️ Загрузил 5 документов на Google Диск\n\n📁 Работа · 1\n📁 Другое · 4", GOOGLE, True),
    ("☁️ Загрузил 2 фото на Google Диск\n\n📁 Другое · 2", GOOGLE, True),
    ("☁️ Загрузил 2 документа на Яндекс Диск\n\n📁 Другое · 2", YANDEX, True),
    ("☁️ Загрузил 2 документа на Яндекс Диск\n\n📁 Другое · 2", GOOGLE, False),
    ("☁️ Загрузил 1 документ на Google Диск\n\n📁 Другое · 1", GOOGLE, False),
    ("☁️ Загрузил 2 документа на Google Диск\n\n📁 Работа · 1\n📁 Другое · 1", GOOGLE, False),
    (f"☁️ Загружаю на Google Диск\n\nЗагрузил 2 из 3\n▰▰▰▰▱▱▱\n\n📁 Другое · 2\n• {RUN} (1)\n• {RUN} (2)",
     GOOGLE, False),
    (f"☁️ На Google Диске — 2 из 3\nВсе 3 документа есть в Telegram.\n\nНе загрузил «{RUN}»\n"
     "Загрузка не завершилась. Попробуй повторить её.\n\n📁 Другое · 2", GOOGLE, False),
])
def test_is_all_loaded(text: str, cloud: Cloud, expected: bool) -> None:
    assert screens_files.is_all_loaded(screen(text), cloud, "Другое", 2) is expected


@pytest.mark.parametrize(("text", "expected"), [
    (CARD, True),
    (f"☁️ На Google Диске — 3 из 4\nВсе 4 документа есть в Telegram.\n\nТолько в Telegram: «{RUN}»\n"
     "Файлы больше 20\u00a0МБ в облако не загружаю.\n\n📁 Другое · 3", True),
    (f"☁️ На Google Диске — 1 из 2\n\n📁 Другое · 1\n• {RUN}", True),
    (f"☁️ На Google Диске — 1 из 2\n\nНе загрузил «{RUN}»", False),
    (f"☁️ На Google Диске — 1 из 2\n\n📁 Другое · 1\n• {RUN} (1)", False),
    ("☁️ Загрузил 1 документ на Google Диск\n\n📁 Другое · 1", False),
    (f"🖼️ {RUN}\nPNG · 1\u00a0КБ\n\nКуда сохранить документ?", False),
])
def test_is_saved(text: str, expected: bool) -> None:
    assert screens_files.is_saved(screen(text), RUN) is expected


@pytest.mark.parametrize(("label", "expected"), [
    (RUN, RUN),
    # The document needs the user; without custom emoji the icon is in the text.
    (f"⚠️ {RUN}", RUN),
    (f"31.12.2027 · {RUN}", f"31.12.2027 · {RUN}"),
    (f"{RUN} (1)", ""),
    (f"{RUN} · PDF", ""),
    ("Паспорт", ""),
])
def test_document_label(label: str, expected: str) -> None:
    assert screens_files.document_label(screen("🔍 Нашёл 2 документа", "Другой", label), RUN) == expected


@pytest.mark.parametrize(("text", "labels", "expected"), [
    ("🔍 Нашёл 1 документ", (f"{RUN}-2", "К категориям"), True),
    (f"🔍 Ничего не нашёл по запросу «{RUN}»", ("К категориям",), True),
    ("🗑️ Документ удалён из каталога.", ("Мои документы",), True),
    (DELETED_YANDEX, ("Мои документы",), True),
    (UNCONFIRMED, (), False),
    (LEFT_IN_CLOUD, (), False),
    ("🔍 Нашёл 1 документ", (RUN,), False),
    (QUESTION, ("Да, удалить", "Отмена"), False),
    ("Что-то пошло не так. Попробуй ещё раз через минуту — твои документы на месте.", (), False),
])
def test_is_deleted(text: str, labels: tuple[str, ...], expected: bool) -> None:
    assert screens_files.is_deleted(screen(text, *labels), RUN) is expected


@pytest.mark.parametrize(("text", "expected"), [
    (UNCONFIRMED, True),
    (LEFT_IN_CLOUD, True),
    ("🗑️ Документ удалён из каталога.", False),
    (DELETED_YANDEX, False),
    (f"{QUESTION} {GOOGLE.delete_note}", False),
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
    for word in words.titles | words.labels | words.list_lines | words.between_titles:
        assert word == numberless(word) and "\ufe0f" not in word and "\xa0" not in word

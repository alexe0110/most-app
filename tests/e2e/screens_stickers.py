"""Most Stickers: its own words and readers of its screens. Expectations come from docs/products/most-stickers.md."""

import re

from telethon.tl.custom import Message

from dump import BotWords, button_title
from telegram_local import button_label, button_link, callback_buttons, has_button, starts, text_of


EMOJI = "😎"
ADD = "➕ Добавить"
ADD_TO_MINE = "➕ В мой пак"
UNDO = "↩ Отменить добавление"
DELETE_STICKER = "🗑 Удалить из пака"
MAKE_CURRENT = "✅ Сделать текущим"
DELETE_PACK = "🗑 Удалить пак"
CONFIRM_DELETE = "🗑 Да, удалить"
OPEN_PACK = "📦 Открыть пак"
MAKE_MOSAIC = "🧩 Мозаика из эмодзи"
MOSAICS = "🧩 Мозаики"
MOSAIC_TITLE = "Мозаика"
OPEN_MOSAIC = "🧩 Открыть набор"

# Only what the scenarios press. «🗑 Удалить» must never be here: in this bot it confirms wiping all the data.
CLICKABLE = frozenset({
    EMOJI, ADD, ADD_TO_MINE, DELETE_STICKER, MAKE_CURRENT, DELETE_PACK, CONFIRM_DELETE,
    MAKE_MOSAIC, "N×N · N", MOSAICS, f"🧩 {MOSAIC_TITLE}",
})

WORDS = BotWords(
    titles=frozenset({"Мои стикеры", "Мои стикеры N", MOSAIC_TITLE, "Повторить"}),
    labels=CLICKABLE | {
        "😀", "😂", "😍", "👍", "❤", "🔥", "😢", "⬅ К списку",
        "✏ Изменить эмодзи", UNDO, OPEN_PACK, OPEN_MOSAIC, "📦 Стикер-паки",
        "✏ Переименовать", "Сохранить", "🖼 Обложка", "🖼 Сделать обложкой", "Сбросить обложку",
        "Повторить", "Отмена", "⏹ Остановить", "⬅ Назад", "Дальше ➡", "⬅ К паку",
        "⭐ Pro за N звёзд", "⭐ Продлить за N", "🗑 Удалить мои данные", "🗑 Удалить",
    },
    clickable=CLICKABLE,
    captions=("Добавить этот стикер в пак?", "Эмодзи: ", "Прозрачные места здесь белые"),
    # The preview of a new title, the result with the card of the pack under it, the packs of an album.
    between_titles=frozenset({".\n\nСейчас: ", ".\n\n📦 ", " — N\n• "}),
    signs_titles=True,
)


def names_pack(message: Message, title: str) -> bool:
    """True if the text names the pack; without Pro its title may be shown with the name of the bot at the end."""
    return title in map(WORDS.unsigned, re.findall("«([^«»]*)»", text_of(message)))


def pack_label(page: Message, title: str) -> str:
    """The label of the top button of a pack with this title in /packs; "" if there is none."""
    labels = [button_label(button) for button in callback_buttons(page)]
    return next((label for label in labels if WORDS.unsigned(button_title(label)) == title), "")


def is_pack_list(message: Message) -> bool:
    return starts(message, "Твои стикер-паки", "Стикер-паков пока нет", "Паков пока нет")


def is_new_sticker(message: Message) -> bool:
    """True for the sticker that the bot sends after it has put it into a pack."""
    return message.sticker is not None and has_button(message, UNDO)


def smallest_grid(message: Message) -> str:
    """The label of the mosaic size with the fewest tiles, e.g. «3×3 · 9»; "" if no sizes are offered."""
    sizes = [label for label in map(button_label, callback_buttons(message)) if re.fullmatch(r"\d+×\d+ · \d+", label)]
    return min(sizes, key=lambda label: int(label.rpartition(" ")[2]), default="")


def no_free_mosaics(message: Message) -> bool:
    return bool(re.search(r"мозаики закончились|мозаик осталось: 0\b", text_of(message)))


def is_same_mosaic(card: Message | None, link: str) -> bool:
    """All mosaics have one title, only the link tells them apart."""
    return card is not None and button_link(card, OPEN_MOSAIC) == link

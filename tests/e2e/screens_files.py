"""Most Files: its own words and readers of its screens. Expectations come from docs/products/most-files.md."""

from collections.abc import Iterable
from dataclasses import dataclass
import re
from typing import Any

from telethon.tl.custom import Message

from config import require
from dump import BotWords, button_title
from telegram_local import button_label, callback_buttons, plain, starts, text_of


OTHER = "Другое"
WORK = "Работа"
CATEGORIES = frozenset({
    "Паспорт и ID", "Справки", "Страховки", "Недвижимость", "Чеки и гарантии", "Авто", "Медицина", "Путешествия",
    "Учёба", WORK, OTHER,
})

INBOX = "📨 Входящие"
TO_INBOX = "📨 Во входящие"
ONE_BY_ONE = "💾 Сохранить по одному"
SEND = "📤 Прислать"
RENAME = "✏ Название"
CHANGE_CATEGORY = "🗂 Категория"
SORT = "🗂 Разложить"
SET_EXPIRY = "⏰ Срок"
CHANGE_DATE = "⏰ Изменить дату"
DELETE_REMINDER = "🗑 Удалить напоминание"
DELETE = "🗑 Удалить"
CONFIRM_DELETE = "Да, удалить"
BACK = "⬅ Назад"
INLINE_ON = "🔗 Из любого чата: вкл"

# Only what the scenarios press: a wrong step then stops at the guard, not at a document of the owner.
CLICKABLE = frozenset({
    OTHER, WORK, f"{WORK} (N)", f"{INBOX} (N)", TO_INBOX, ONE_BY_ONE, SEND, RENAME, CHANGE_CATEGORY,
    SET_EXPIRY, "⏰ до N.N.N", "За N дней · N.N.N", CHANGE_DATE, DELETE_REMINDER, DELETE, CONFIRM_DELETE, BACK,
})

WORDS = BotWords(
    # Besides the categories: words the texts put in quotes and the folder of old Yandex Disk copies.
    titles=CATEGORIES | {"Входящие", "Повторить", "Название", "полис", "паспорт", "Копии Most"},
    labels=CLICKABLE | CATEGORIES | {f"{category} (N)" for category in CATEGORIES} | {
        SORT, "⬅ Категории",
        "Отмена", "📂 Мои документы", "Открыть документ", "Сообщить о проблеме", "💬 Написать разработчикам",
        "🛠 Преобразовать", "🛠 Сжать или в PDF", "🛠 Действия с PDF", "ℹ О файле", "📄 Собрать в один PDF",
        "За N день · N.N.N", "В день срока · N.N.N", "⏰ Когда напомнить", "⏰ Сроки (N)", "N", "N/N",
        "☁ Подключить Google Диск", "☁ Подключить Яндекс Диск", "☁ Продолжить", "☁ Переподключить облако",
        "🔌 Отключить Google Диск", "🔌 Отключить Яндекс Диск", "Да, отключить", "Да, загрузить", "Не сейчас",
        "☁ Открыть", "☁ Открыть папку", "📁 Папка на Google Диске", "📁 Папка категории",
        "☁ Загрузить заново", "☁ Загрузить в облако",
        "🔁 Повторить", "🔁 Повторить (N)", "🔁 Повторить загрузку (N)", "🔎 Проверить копии",
        INLINE_ON, "🔗 Из любого чата: выкл", "📤 Прислать все документы", "🗑 Удалить мои данные",
    },
    clickable=CLICKABLE,
    reasons=frozenset({
        "нет места на Google Диске", "нет места на Яндекс Диске", "доступ отозван", "Google Диск не отвечает",
        "Яндекс Диск не отвечает", "больше N МБ", "аккаунт копии не проверен", "копия в другом аккаунте",
        "копия в другом облаке", "только в Telegram", "копию нужно проверить вручную",
    }),
    between_titles=frozenset({
        " в папке ", " и файл ", ". Ищу по названию и категории: попробуй часть названия, например ",
    }),
)


ON_GOOGLE = "☁ Google Диск · копия в Telegram"
NO_CLOUD = "Облако: не подключено"
ALREADY_SAVED = "Этот документ у тебя уже есть:"
TOO_LARGE = "📥 Только в Telegram: больше 20 МБ"


@dataclass(frozen=True)
class Cloud:
    """What differs between the clouds for the user. {file} and {folder} are the copy, {old} and {new} are titles.

    Attributes:
        connected: The start of /settings.
        stored: What the card of a loaded document says.
        edited: What the bot may say about the copy right after an edit, one of these. Errors are not here.
        edited_file: The name of the copy after the document got a new title.
        edited_folder: Its folder after the document moved from «Другое» to «Работа».
        delete_note: What the confirmation says about the copy.
        check: What the owner checks for every copy after the run, whether the document was deleted or not.
        check_large: The same for the file over the limit.
    """

    connected: str
    stored: tuple[str, ...]
    edited: tuple[str, ...]
    edited_file: str
    edited_folder: str
    delete_note: str
    check: str
    check_large: str


GOOGLE = Cloud(
    connected="Google Диск: подключён ✅",
    stored=(ON_GOOGLE,),
    edited=("⏳ Обновляю на Google Диске", ON_GOOGLE),
    edited_file="{new}.png",
    edited_folder=WORK,
    delete_note="Файл на Google Диске попадёт в корзину",
    check="Google Диск: «{file}» лежит в папке «{folder}», а если документ уже удалён через бота, то в корзине.",
    check_large="Google Диск: файла «{file}» нет ни в папках, ни в корзине, он больше 20 МБ.",
)
YANDEX = Cloud(
    connected="Яндекс Диск: подключён ✅",
    stored=("☁ Загружен на Яндекс Диск · копия в Telegram", "{file}", "{folder}"),
    edited=("вручную",),
    edited_file="{old}.png",
    edited_folder=OTHER,
    delete_note="Файл на Яндекс Диске я не меняю",
    check="Яндекс Диск: «{file}» лежит в папке «{folder}», бот его не удаляет: удали вручную.",
    check_large="Яндекс Диск: файла «{file}» нет ни в одной папке, он больше 20 МБ.",
)


@dataclass(frozen=True)
class Counts:
    """Counters of /settings; without a cloud only the total is shown."""

    total: int
    in_cloud: int
    telegram_only: int


def count(text: str, label: str, optional: bool = False) -> int:
    """Reads the counter «label: 12» of /settings; an optional one is absent when it is zero."""
    values = re.findall(rf"(?m)^{re.escape(label)}: (\d+)$", text)
    require(len(values) == 1 or (optional and not values), "Не удалось прочитать счётчик /settings.")
    return int(values[0]) if values else 0


def counts(settings: Message) -> Counts:
    text = text_of(settings)
    return Counts(count(text, "Документов"), count(text, "☁ В облаке", optional=True),
                  count(text, "📥 Только в Telegram", optional=True))


def category_count(catalog: Message, category: str) -> int:
    """Reads «category (12)» on the /list screen; an empty category has no button."""
    matches = [re.fullmatch(rf"{re.escape(category)} \((\d+)\)", button_label(b)) for b in callback_buttons(catalog)]
    values = [int(match[1]) for match in matches if match]
    require(len(values) <= 1, "Неоднозначный счётчик категории в /list.")
    return values[0] if values else 0


def document_label(page: Message, title: str) -> str:
    """The label of the button of this very document in a list or a search; "" if it is not there."""
    labels = [button_label(button) for button in callback_buttons(page)]
    return next((label for label in labels if button_title(label) == title), "")


def is_card(message: Message, title: str, category: str = "") -> bool:
    """True for the card of this very document, also when a line like «Этот документ у тебя уже есть:» precedes it."""
    text = text_of(message)
    return bool(re.search(rf"(?m)^[📄🖼] {re.escape(title)}$", text)
                and re.search(rf"(?m)^🗂 {re.escape(category) or '.'}", text))


def is_stored(card: Message, cloud: Cloud, file: str, folder: str) -> bool:
    """True once the card says that the copy is in the cloud; Yandex Disk also names the file and its folder."""
    return all(part.format(file=file, folder=folder) in text_of(card) for part in cloud.stored)


def is_edited(card: Message, cloud: Cloud) -> bool:
    """True if the card says what is with the copy after an edit, and it is not an error."""
    return any(part in text_of(card) for part in cloud.edited)


def is_all_loaded(message: Message, titles: Iterable[str]) -> bool:
    """True for the final status of a batch with all these documents; it may have others too."""
    lines = text_of(message).splitlines()
    return starts(message, "✅ Загрузил") and all(f"• ✅ {title}" in lines for title in titles)


def is_saved(message: Message, title: str) -> bool:
    """True once the document has a card or a line in a common status: the docs allow both."""
    return is_card(message, title) or bool(re.search(rf"(?m)^• \S+ {re.escape(title)}(?: — |$)", text_of(message)))


def is_deleted(message: Message, title: str) -> bool:
    """True once a search page without the document or a note about the deletion has replaced the question.

    A note that the file is still in the cloud also begins with «Документ удалён», but it is not a success.
    """
    done = (starts(message, "Нашёл", "Ничего не нашёл", "Документ удалён 🗑")
            or "Файл на Яндекс Диске не менял" in text_of(message))
    return done and not document_label(message, title)


def is_file_left(message: Message) -> bool:
    """True if the bot says that it has not removed the file from the cloud or does not know that."""
    return any(note in text_of(message) for note in ("Не удалось подтвердить удаление файла", "Файл остался"))


def inline_result(results: Iterable[Any], title: str) -> Any | None:
    return next((result for result in results if plain(result.title) == title), None)

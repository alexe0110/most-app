"""Most Files: its own words and readers of its screens. Expectations come from docs/products/most-files/."""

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
INBOX = "Входящие"
CATEGORY_ICONS = {
    "Паспорт и ID": "🪪", "Справки": "📄", "Страховки": "🛡", "Недвижимость": "🏠", "Чеки и гарантии": "🧾", "Авто": "🚗",
    "Медицина": "🩺", "Путешествия": "✈", "Учёба": "🎓", WORK: "💼", OTHER: "📁", INBOX: "📥",
}
CATEGORIES = frozenset(CATEGORY_ICONS) - {INBOX}

TO_INBOX = "Во входящие"
ONE_BY_ONE = "Сохранить по отдельности"
SEND = "Прислать файл"
MORE = "Ещё"
RENAME = "Переименовать"
CHANGE_CATEGORY = "Категория"
SORT = "Выбрать категорию"
SET_EXPIRY = "Указать срок"
EXPIRY = "Срок и напоминание"
CHANGE_DATE = "Изменить дату"
DELETE_REMINDER = "Удалить напоминание"
COPY = "Копия в облаке"
TO_CARD = "К документу"
DELETE = "Удалить документ"
CONFIRM_DELETE = "Да, удалить"
BACK = "К списку"

# Only what the scenarios press: a wrong step then stops at the guard, not at a document of the owner.
CLICKABLE = frozenset({
    OTHER, WORK, f"{WORK} · N", f"{INBOX} · N", TO_INBOX, ONE_BY_ONE, SEND, MORE, RENAME, CHANGE_CATEGORY,
    SET_EXPIRY, EXPIRY, "За N дней · N.N.N", CHANGE_DATE, DELETE_REMINDER, COPY, TO_CARD, DELETE, CONFIRM_DELETE,
    BACK,
})

WORDS = BotWords(
    # Besides the categories: headings under the same icons, words the texts put in quotes and the folder of old
    # Yandex Disk copies.
    titles=frozenset(CATEGORY_ICONS) | {f"{category} · N" for category in CATEGORY_ICONS} | {
        "Мои документы · N", "Пока нет документов. Пришли фото или файл.", "Мои данные", "Most Files",
        "N файла", "N файлов", "N фотография", "N фотографии", "N фотографий", "Куда сохранить фотографии?",
        "Облако", "Отмена", "билет", "Копии Most",
    },
    labels=CLICKABLE | CATEGORIES | {f"{category} · N" for category in CATEGORIES} | {
        SORT, "К категориям", "Как найти копию", "Назад", "К настройкам", "К облаку", "К справке",
        "Отмена", "Мои документы", "Открыть документ", "Сообщить о проблеме", "Написать разработчикам",
        "Преобразовать", "Сжать или в PDF", "Действия с PDF", "О файле", "Собрать в один PDF",
        "За N день · N.N.N", "В день срока · N.N.N", "Когда напомнить", "Сроки · N", "N", "N/N",
        "Подключить Google Диск", "Подключить Яндекс Диск", "Продолжить", "Переподключить облако",
        "Отключить Google Диск", "Отключить Яндекс Диск", "Да, отключить", "Да, загрузить", "Не сейчас",
        "Google Диск", "Открыть папку", "Папка на Google Диске",
        "Загрузить заново", "Загрузить в облако (N)",
        "Повторить загрузку", "Повторить загрузку (N)", "Повторить обновление", "Проверить копии",
        "Облако", "Мои данные", "Отправка в другие чаты", "Включить отправку", "Выключить отправку",
        "Как это работает", "Прислать все документы", "Удалить мои данные", "🗑 Удалить мои данные",
    },
    clickable=CLICKABLE,
    lists_titles=True,
    list_lines=frozenset({
        "На Google Диске — N", "На Яндекс Диске — N", "На Google Диске, в другом аккаунте — N",
        "На Яндекс Диске, в другом аккаунте — N", "Результат загрузки неизвестен — N", "Только в Telegram — N",
    }),
)


NO_CLOUD = "☁ Облако не подключено"
INLINE_ON = "Отправка в другие чаты включена"
ALREADY_SAVED = "Уже есть в твоих документах."
TOO_LARGE = "☁ Telegram. Файлы больше 20 МБ в облако не загружаю."


@dataclass(frozen=True)
class Cloud:
    """What differs between the clouds for the user. {file} and {folder} are the copy, {old} and {new} are titles.

    Attributes:
        name: The cloud in the final status of a batch.
        connected: What /settings says about it.
        place: Its counter in /settings.
        stored: What the card of a loaded document says.
        copy: The screen «Копия в облаке»; empty if the cloud has none.
        edited: What the bot may say about the copy right after an edit, one of these. Errors are not here.
        edited_file: The name of the copy after the document got a new title.
        edited_folder: Its folder after the document moved from «Другое» to «Работа».
        delete_note: What the confirmation says about the copy.
        check: What the owner checks for every copy after the run, whether the document was deleted or not.
        check_large: The same for the file over the limit.
    """

    name: str
    connected: str
    place: str
    stored: str
    copy: str
    edited: tuple[str, ...]
    edited_file: str
    edited_folder: str
    delete_note: str
    check: str
    check_large: str


GOOGLE = Cloud(
    name="Google Диск",
    connected="☁ Google Диск подключён",
    place="На Google Диске",
    stored="☁ Telegram · Google Диск",
    copy="",
    edited=("☁ Обновляю на Google Диске…", "☁ Telegram · Google Диск"),
    edited_file="{new}.png",
    edited_folder=WORK,
    delete_note="Попробую отправить файл в корзину Google Диска. Там он хранится 30 дней.",
    check="Google Диск: «{file}» лежит в папке «{folder}», а если документ уже удалён через бота, то в корзине.",
    check_large="Google Диск: файла «{file}» нет ни в папках, ни в корзине, он больше 20 МБ.",
)
YANDEX = Cloud(
    name="Яндекс Диск",
    connected="☁ Яндекс Диск подключён",
    place="На Яндекс Диске",
    stored="☁ Telegram · Яндекс Диск",
    copy="☁ Копия на Яндекс Диске\n\nПапка «{folder}»\nИмя файла\n{file}\n\n"
         "Если изменишь или удалишь документ в боте, файл на Яндекс Диске останется без изменений.",
    edited=("Изменение сохранено в Telegram. Если копия есть на Яндекс Диске, измени её вручную.",),
    edited_file="{old}.png",
    edited_folder=OTHER,
    delete_note="Файл на Яндекс Диске я не меняю.",
    check="Яндекс Диск: «{file}» лежит в папке «{folder}», бот его не удаляет: удали вручную.",
    check_large="Яндекс Диск: файла «{file}» нет ни в одной папке, он больше 20 МБ.",
)


@dataclass(frozen=True)
class Counts:
    """Counters of /settings; without a cloud in_cloud is always zero."""

    total: int
    in_cloud: int
    telegram_only: int


def count(text: str, label: str) -> int:
    """Reads the counter «• label — 12» of /settings; it is absent when it is zero."""
    values = re.findall(rf"(?m)^• {re.escape(label)} — (\d+)$", text)
    require(len(values) <= 1, "Не удалось прочитать счётчик /settings.")
    return int(values[0]) if values else 0


def total_count(text: str) -> int | None:
    """Reads «12 документов» of /settings; None on any other screen."""
    lines = text.splitlines()
    totals = [int(match[1]) for line in lines if (match := re.fullmatch(r"(\d+) документ(?:|а|ов)", line))]
    totals += [0] * lines.count("Документов пока нет")
    return totals[0] if len(totals) == 1 else None


def is_settings(message: Message) -> bool:
    return starts(message, "⚙ Настройки") and total_count(text_of(message)) is not None


def counts(settings: Message, cloud: Cloud | None) -> Counts:
    text = text_of(settings)
    total = total_count(text)
    require(total is not None, "Не удалось прочитать счётчик /settings.")
    return Counts(total, count(text, cloud.place) if cloud else 0, count(text, "Только в Telegram"))


def category_count(catalog: Message, category: str) -> int:
    """Reads «category · 12» on the /list screen; an empty category has no button."""
    matches = [re.fullmatch(rf"{re.escape(category)} · (\d+)", button_label(b)) for b in callback_buttons(catalog)]
    values = [int(match[1]) for match in matches if match]
    require(len(values) <= 1, "Неоднозначный счётчик категории в /list.")
    return values[0] if values else 0


def document_label(page: Message, title: str) -> str:
    """The label of the button of this very document in a list or a search; "" if it is not there."""
    labels = [button_label(button) for button in callback_buttons(page)]
    return next((label for label in labels if button_title(label) == title), "")


def _is_about(text: str, title: str, category: str) -> bool:
    """True if the text has the title under the icon of its category and the facts, which begin with it, below."""
    return any(re.search(rf"(?m)^{icon} {re.escape(title)}\n{re.escape(name)}(?: · |$)", text)
               for name, icon in CATEGORY_ICONS.items() if category in ("", name))


def is_card(message: Message, title: str, category: str = "") -> bool:
    """True for the card of this very document, also when a line like «Уже есть в твоих документах.» precedes it.

    Only the card says where the document is: «Ещё» begins with the same two lines.
    """
    text = text_of(message)
    return _is_about(text, title, category) and bool(re.search(r"(?m)^[☁⚠] ", text))


def is_more(message: Message, title: str) -> bool:
    """True for the other actions with this very document."""
    text = text_of(message)
    return _is_about(text, title, "") and bool(re.search(r"(?m)^Сохранён \d\d\.\d\d\.\d{4}$", text))


def is_stored(card: Message, cloud: Cloud) -> bool:
    """True once the card says that the copy is in the cloud."""
    return cloud.stored in text_of(card).splitlines()


def is_copy(message: Message, cloud: Cloud, file: str, folder: str) -> bool:
    """True for the screen that names exactly this file and folder and warns about nothing."""
    return bool(cloud.copy) and text_of(message) == cloud.copy.format(file=file, folder=folder)


def is_edited(card: Message, cloud: Cloud) -> bool:
    """True if the card says what is with the copy after an edit, and it is not an error."""
    return any(part in text_of(card) for part in cloud.edited)


def is_all_loaded(message: Message, cloud: Cloud, category: str, at_least: int) -> bool:
    """True for the final status of a batch without a single failure; it may have others too.

    It names no documents, only how many there are, so their cards are to be checked as well.
    """
    text = text_of(message)
    head = re.match(rf"☁ Загрузил (\d+) (?:документ(?:|а|ов)|фото) на {re.escape(cloud.name)}$", text, re.MULTILINE)
    loaded = re.findall(rf"(?m)^📁 {re.escape(category)} · (\d+)$", text)
    return bool(head) and int(head[1]) >= at_least and len(loaded) == 1 and int(loaded[0]) >= at_least


def is_saved(message: Message, title: str) -> bool:
    """True once the document has a card or a line in a common status: the docs allow both."""
    text = text_of(message)
    return is_card(message, title) or starts(message, "☁ ") and (
        f"• {title}" in text.splitlines() or f"Только в Telegram: «{title}»" in text.splitlines())


def is_deleted(message: Message, title: str) -> bool:
    """True once a search page without the document or a note about the deletion has replaced the question.

    A note that the file is still in the cloud also begins with «Документ удалён», but it is not a success.
    """
    done = starts(message, "🔍 Нашёл", "🔍 Ничего не нашёл", "🗑 Документ удалён из каталога.")
    return done and not document_label(message, title)


def is_file_left(message: Message) -> bool:
    """True if the bot says that it has not removed the file from the cloud or does not know that."""
    return any(note in text_of(message) for note in ("Не удалось подтвердить удаление файла", "Файл остался"))


def inline_result(results: Iterable[Any], title: str) -> Any | None:
    return next((result for result in results if plain(result.title) == title), None)

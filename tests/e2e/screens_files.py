"""Most Files: its own words and readers of its screens. Expectations come from docs/products/most-files.md."""

import re

from telethon.tl.custom import Message

from config import require
from dump import BotWords
from telegram_local import button_label, callback_buttons


CATEGORIES = frozenset({
    "Паспорт и ID", "Справки", "Страховки", "Недвижимость", "Чеки и гарантии", "Авто", "Медицина", "Путешествия",
    "Учёба", "Работа", "Другое",
})

CLICKABLE = CATEGORIES | {f"{category} (N)" for category in CATEGORIES} | {
    "📨 Во входящие", "📨 Входящие (N)", "💾 Сохранить по одному",
    "📤 Прислать", "✏ Название", "🗂 Категория", "🗂 Разложить", "⬅ Назад", "⬅ Категории",
    "⏰ Срок", "⏰ до N.N.N", "За N дней · N.N.N", "⏰ Изменить дату", "🗑 Удалить напоминание",
    "🗑 Удалить", "Да, удалить",
}

WORDS = BotWords(
    # Besides the categories: words the texts put in quotes and the folder of old Yandex Disk copies.
    titles=CATEGORIES | {"Входящие", "Повторить", "Название", "полис", "паспорт", "Копии Most"},
    labels=CLICKABLE | {
        "Отмена", "📂 Мои документы", "Открыть документ", "Сообщить о проблеме", "💬 Написать разработчикам",
        "🛠 Преобразовать", "🛠 Сжать или в PDF", "🛠 Действия с PDF", "ℹ О файле", "📄 Собрать в один PDF",
        "За N день · N.N.N", "В день срока · N.N.N", "⏰ Когда напомнить", "⏰ Сроки (N)", "N", "N/N",
        "☁ Подключить Google Диск", "☁ Подключить Яндекс Диск", "☁ Продолжить", "☁ Переподключить облако",
        "🔌 Отключить Google Диск", "🔌 Отключить Яндекс Диск", "Да, отключить", "Да, загрузить", "Не сейчас",
        "☁ Открыть", "☁ Открыть папку", "📁 Папка на Google Диске", "📁 Папка категории",
        "☁ Загрузить заново", "☁ Загрузить в облако",
        "🔁 Повторить", "🔁 Повторить (N)", "🔁 Повторить загрузку (N)", "🔎 Проверить копии",
        "🔗 Из любого чата: вкл", "🔗 Из любого чата: выкл", "📤 Прислать все документы", "🗑 Удалить мои данные",
    },
    clickable=CLICKABLE,
    reasons=frozenset({
        "нет места на Google Диске", "нет места на Яндекс Диске", "доступ отозван", "Google Диск не отвечает",
        "Яндекс Диск не отвечает", "больше N МБ", "аккаунт копии не проверен", "копия в другом аккаунте",
        "копия в другом облаке", "только в Telegram",
    }),
)


def count(text: str, label: str, optional: bool = False) -> int:
    """Reads the counter «label: 12» of /settings; an optional one is absent when it is zero."""
    values = re.findall(rf"(?m)^{re.escape(label)}: (\d+)$", text)
    require(len(values) == 1 or (optional and not values), "Не удалось прочитать счётчик /settings.")
    return int(values[0]) if values else 0


def category_count(catalog: Message, category: str) -> int:
    """Reads «category (12)» on the /list screen; an empty category has no button."""
    matches = [re.fullmatch(rf"{re.escape(category)} \((\d+)\)", button_label(b)) for b in callback_buttons(catalog)]
    values = [int(match[1]) for match in matches if match]
    require(len(values) <= 1, "Неоднозначный счётчик категории в /list.")
    return values[0] if values else 0

"""Readers and checks for Most Files Dev screens used by the smoke tests."""

from dataclasses import dataclass
import re

from telethon.tl.custom import Message

from telegram_local import BotChat, button_label, callback_buttons, callback_document, inline_buttons, require, text_of


CATEGORY = "Другое"
CATEGORY_SLUGS = {
    "Паспорт и ID": "passport", "Справки": "certificates", "Страховки": "insurance",
    "Недвижимость": "realty", "Чеки и гарантии": "receipts", "Авто": "auto",
    "Медицина": "medical", "Путешествия": "travel", "Учёба": "education",
    "Работа": "work", CATEGORY: "other",
}
PROVIDERS = {"google": "Google Диск", "yandex": "Яндекс Диск"}


@dataclass(frozen=True)
class Counts:
    """Counters from /settings and /list that a smoke run may change."""

    total: int
    cloud: int
    telegram: int
    failed: int
    unknown: int
    unverified: int
    retry: int
    category: int


def count(text: str, label: str, optional: bool = False) -> int:
    values = re.findall(rf"(?m)^{re.escape(label)}:\s*(\d+)\s*$", text)
    require(len(values) == 1 or (optional and not values), "Не удалось прочитать счётчик /settings.")
    return int(values[0]) if values else 0


def single_counter(message: Message, pattern: str, reason: str) -> int:
    matches = [re.fullmatch(pattern, button_label(b)) for b in callback_buttons(message)]
    values = [int(m.group(1)) for m in matches if m]
    require(len(values) <= 1, reason)
    return values[0] if values else 0


async def settings_screen(chat: BotChat, provider: str) -> Message:
    after = await chat.send("/settings")
    message = await chat.wait_new(after, lambda m: re.search(r"(?m)^Документов:\s*\d+", text_of(m)), "Экран /settings")
    text = text_of(message)
    require(text.startswith(PROVIDERS[provider] + ": подключён ✅") and "Аккаунт не проверен" not in text,
            "Нужное облако не подключено или аккаунт не проверен. Проверь /settings вручную.")
    return message


async def category_count(chat: BotChat) -> int:
    after = await chat.send("/list")
    message = await chat.wait_new(after, lambda m: text_of(m).startswith(("Твои документы:", "Пока пусто")),
                                  "Экран /list")
    if text_of(message).startswith("Пока пусто"):
        return 0
    return single_counter(message, rf"{CATEGORY} \((\d+)\)", "Неоднозначный счётчик категории.")


async def baseline(chat: BotChat, provider: str) -> Counts:
    """Reads the counters, checking first that the expected cloud is connected."""
    settings = await settings_screen(chat, provider)
    text = text_of(settings)
    return Counts(
        total=count(text, "Документов"),
        cloud=count(text, "☁ В облаке"),
        telegram=count(text, "📥 Только в Telegram"),
        failed=count(text, "⚠ Не загрузились", optional=True),
        unknown=count(text, "⚠ Результат загрузки неизвестен", optional=True),
        unverified=count(text, "⚠ Копии с неизвестным аккаунтом", optional=True),
        retry=single_counter(settings, r"🔁 Повторить загрузку \((\d+)\)", "Неоднозначный счётчик повторов /settings."),
        category=await category_count(chat),
    )


def check_deltas(before: Counts, after: Counts, added: int) -> None:
    require(after.total - before.total == added, "Не совпал прирост числа документов.")
    require(after.cloud - before.cloud == added, "Не совпал прирост числа облачных копий.")
    require(after.category - before.category == added, "Не совпал прирост числа документов категории.")
    require(after.telegram == before.telegram, "Изменилось число документов только в Telegram.")
    require(after.failed == before.failed and after.unknown == before.unknown
            and after.unverified == before.unverified and after.retry == before.retry,
            "Изменились счётчики ошибок, неизвестных результатов или повторов.")


def no_error(message: Message) -> bool:
    text = text_of(message)
    return (not any(marker in text for marker in ("⚠", "Не удалось", "не удалось", "Повторить"))
            and not any("🔁" in button_label(b) for b in callback_buttons(message)))


def picker_buttons(message: Message) -> dict[str, bytes]:
    buttons = callback_buttons(message)
    by_label = {button_label(b): b.type.data for b in buttons}
    require(len(by_label) == len(buttons) == len(inline_buttons(message)),
            "Неожиданные или повторяющиеся кнопки выбора.")
    return by_label


def category_picker_anchor(message: Message, action: str, doc_id: str | None = None) -> str:
    """Checks the category picker buttons and returns the document ID they point to."""
    anchor, _ = callback_document(message, CATEGORY, action, doc_id)
    expected = {label: f"d:{action}:{anchor}:{slug}".encode() for label, slug in CATEGORY_SLUGS.items()}
    if action == "cat":
        expected["🛠 Действия с PDF"] = f"conv:doc:{anchor}".encode()
        expected["ℹ О файле"] = f"conv:i:{anchor}".encode()
    require(picker_buttons(message) == expected, "Неверный набор категорий или действий выбора.")
    return anchor


def album_choice_anchor(message: Message) -> str:
    anchor, _ = callback_document(message, "💾 Сохранить по одному", "gpk")
    buttons = picker_buttons(message)
    require(set(buttons) == {"💾 Сохранить по одному", "📄 Собрать в один PDF"}
            and re.fullmatch(rb"conv:alb:[0-9a-f]{16}", buttons["📄 Собрать в один PDF"]),
            "Неверный набор действий для альбома.")
    return anchor


def google_card(message: Message, name: str, doc_id: str) -> bool:
    """True once the PDF card shows the Google Drive copy."""
    text = text_of(message)
    if not text.startswith("📄 " + name + "\n"):
        return False
    callback_document(message, "📤 Прислать", "snd", doc_id)
    require(no_error(message), "Карточка синтетического PDF показывает ошибку или повтор.")
    require(f"\n🗂 {CATEGORY} · PDF" in text, "В карточке PDF неверная категория или тип.")
    return "☁ Google Диск · копия в Telegram" in text


def album_complete(message: Message, name: str) -> bool:
    """True once the album status reports four distinct saved documents."""
    require(no_error(message), "Статус синтетического альбома показывает ошибку или повтор.")
    lines = text_of(message).splitlines()
    if not lines or not re.fullmatch(r"✅ Загрузил (?:4 из 4|на Яндекс Диск 4 документа)", lines[0]):
        return False
    require(f"📁 {CATEGORY} · 4" in lines, "В статусе альбома неверная категория или количество.")
    titles = [line.removeprefix("• ✅ ") for line in lines if line.startswith("• ✅ ")]
    expected = {f"{name} ({i})" for i in range(1, 5)}
    require(len(titles) == 4 and set(titles) == expected, "В статусе альбома нет четырёх разных ожидаемых документов.")
    return True

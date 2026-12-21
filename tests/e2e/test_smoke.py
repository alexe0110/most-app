"""The two local Most Files Dev smoke scenarios."""

import asyncio
from dataclasses import dataclass
import re
import secrets

import pytest

from synthetic import pdf, png
from telegram_local import (SmokeFailure, UPLOAD_TIMEOUT, button_label, callback_buttons,
                            callback_document, inline_buttons, require, run_scenario, text_of)


CATEGORY = "Другое"
CATEGORY_SLUGS = {
    "Паспорт и ID": "passport", "Справки": "certificates", "Страховки": "insurance",
    "Недвижимость": "realty", "Чеки и гарантии": "receipts", "Авто": "auto",
    "Медицина": "medical", "Путешествия": "travel", "Учёба": "education",
    "Работа": "work", CATEGORY: "other",
}
PROVIDERS = {"google": "Google Диск", "yandex": "Яндекс Диск"}


def count(text, label, optional=False):
    values = re.findall(rf"(?m)^{re.escape(label)}:\s*(\d+)\s*$", text)
    require(len(values) == 1 or (optional and not values), "Не удалось прочитать счётчик /settings.")
    return int(values[0]) if values else 0


@dataclass(frozen=True)
class Counts:
    total: int
    cloud: int
    telegram: int
    failed: int
    unknown: int
    unverified: int
    retry: int
    category: int


async def get_settings(chat, provider):
    after = await chat.send("/settings")
    message = await chat.wait_new(after, lambda m: re.search(r"(?m)^Документов:\s*\d+", text_of(m)),
                                  "Экран /settings")
    text = text_of(message)
    require(text.startswith(PROVIDERS[provider] + ": подключён ✅") and "Аккаунт не проверен" not in text,
            "Нужное облако не подключено или аккаунт не проверен. Проверь /settings вручную.")
    retry = [re.fullmatch(r"🔁 Повторить загрузку \((\d+)\)", button_label(b)) for b in callback_buttons(message)]
    retry = [int(m.group(1)) for m in retry if m]
    require(len(retry) <= 1, "Неоднозначный счётчик повторов /settings.")
    return (
        count(text, "Документов"), count(text, "☁ В облаке"), count(text, "📥 Только в Telegram"),
        count(text, "⚠ Не загрузились", optional=True),
        count(text, "⚠ Результат загрузки неизвестен", optional=True),
        count(text, "⚠ Копии с неизвестным аккаунтом", optional=True), retry[0] if retry else 0,
    )


async def get_category_count(chat):
    after = await chat.send("/list")
    message = await chat.wait_new(after, lambda m: text_of(m).startswith(("Твои документы:", "Пока пусто")),
                                  "Экран /list")
    if text_of(message).startswith("Пока пусто"):
        return 0
    counts = [re.fullmatch(rf"{CATEGORY} \((\d+)\)", button_label(b)) for b in callback_buttons(message)]
    counts = [int(m.group(1)) for m in counts if m]
    require(len(counts) <= 1, "Неоднозначный счётчик категории.")
    return counts[0] if counts else 0


async def baseline(chat, provider):
    return Counts(*await get_settings(chat, provider), await get_category_count(chat))


def check_deltas(before, after, added):
    require(after.total - before.total == added, "Не совпал прирост числа документов.")
    require(after.cloud - before.cloud == added, "Не совпал прирост числа облачных копий.")
    require(after.category - before.category == added, "Не совпал прирост числа документов категории.")
    require(after.telegram == before.telegram, "Изменилось число документов только в Telegram.")
    require(after.failed == before.failed and after.unknown == before.unknown
            and after.unverified == before.unverified and after.retry == before.retry,
            "Изменились счётчики ошибок, неизвестных результатов или повторов.")


def no_error(message):
    text = text_of(message)
    return (not any(marker in text for marker in ("⚠", "Не удалось", "не удалось", "Повторить"))
            and not any("🔁" in button_label(b) for b in callback_buttons(message)))


def picker_buttons(message):
    buttons = callback_buttons(message)
    by_label = {button_label(b): b.type.data for b in buttons}
    require(len(by_label) == len(buttons) == len(inline_buttons(message)),
            "Неожиданные или повторяющиеся кнопки выбора.")
    return by_label


def category_picker_anchor(message, action, doc_id=None):
    anchor, _ = callback_document(message, CATEGORY, action, doc_id)
    expected = {label: f"d:{action}:{anchor}:{slug}".encode() for label, slug in CATEGORY_SLUGS.items()}
    if action == "cat":
        expected["🛠 Действия с PDF"] = f"conv:doc:{anchor}".encode()
        expected["ℹ О файле"] = f"conv:i:{anchor}".encode()
    require(picker_buttons(message) == expected, "Неверный набор категорий или действий выбора.")
    return anchor


def album_choice_anchor(message):
    anchor, _ = callback_document(message, "💾 Сохранить по одному", "gpk")
    buttons = picker_buttons(message)
    require(set(buttons) == {"💾 Сохранить по одному", "📄 Собрать в один PDF"}
            and re.fullmatch(rb"conv:alb:[0-9a-f]{16}", buttons["📄 Собрать в один PDF"]),
            "Неверный набор действий для альбома.")
    return anchor


def google_card(message, name, doc_id):
    text = text_of(message)
    if not text.startswith("📄 " + name + "\n"):
        return False
    callback_document(message, "📤 Прислать", "snd", doc_id)
    require(no_error(message), "Карточка синтетического PDF показывает ошибку или повтор.")
    require(f"\n🗂 {CATEGORY} · PDF" in text, "В карточке PDF неверная категория или тип.")
    return "☁ Google Диск · копия в Telegram" in text


async def google(chat, name):
    before = await baseline(chat, "google")
    fixture = pdf(name)
    expected = fixture.getvalue()
    after = await chat.upload(fixture, name)
    picker = await chat.wait_screen(after, lambda m: text_of(m) == "В какую категорию сохранить?",
                                    "Выбор категории PDF")
    doc_id = category_picker_anchor(picker, "cat")
    await chat.click(picker, after, CATEGORY, "cat", doc_id)
    await chat.wait_edit(picker.id, lambda m: google_card(m, name, doc_id), "Загрузка PDF", UPLOAD_TIMEOUT)
    check_deltas(before, await baseline(chat, "google"), 1)

    after = await chat.send(name)
    search = await chat.wait_screen(after, lambda m: text_of(m).startswith("Нашёл"), "Поиск PDF")
    await chat.click(search, after, "☁ 📄 " + name, "oc", doc_id)
    card = await chat.wait_edit(search.id, lambda m: google_card(m, name, doc_id), "Карточка из поиска")
    await chat.click(card, after, "📤 Прислать", "snd", doc_id)
    received = await chat.wait_new(card.id, lambda m: text_of(m) == name + " · " + CATEGORY, "Получение PDF")
    require(received.document and received.document.mime_type == "application/pdf"
            and received.document.size == len(expected), "Бот прислал файл другого типа или размера.")
    require(await chat.download(received) == expected, "Байты полученного PDF не совпали с исходными.")


def album_complete(message, name):
    text = text_of(message)
    require(no_error(message), "Статус синтетического альбома показывает ошибку или повтор.")
    lines = text.splitlines()
    if not lines or not re.fullmatch(r"✅ Загрузил (?:4 из 4|на Яндекс Диск 4 документа)", lines[0]):
        return False
    require(f"📁 {CATEGORY} · 4" in lines, "В статусе альбома неверная категория или количество.")
    titles = [line.removeprefix("• ✅ ") for line in lines if line.startswith("• ✅ ")]
    expected = {f"{name} ({i})" for i in range(1, 5)}
    require(len(titles) == 4 and set(titles) == expected, "В статусе альбома нет четырёх разных ожидаемых документов.")
    return True


async def yandex(chat, name):
    before = await baseline(chat, "yandex")
    files = [png(f"{name}-{i}") for i in range(1, 5)]
    after = await chat.upload(files, name)
    choice = await chat.wait_screen(after, lambda m: re.match(r"Альбом:\s*4\s+изображения\b", text_of(m)),
                                    "Выбор действия для альбома")
    require("Уже есть у тебя" not in text_of(choice), "Часть синтетического альбома уже существует.")
    doc_id = album_choice_anchor(choice)
    await chat.click(choice, after, "💾 Сохранить по одному", "gpk", doc_id)
    picker = await chat.wait_edit(choice.id, lambda m: text_of(m) == "Выбери категорию для альбома:",
                                  "Выбор категории альбома")
    category_picker_anchor(picker, "ga", doc_id)
    await chat.click(picker, after, CATEGORY, "ga", doc_id)
    await chat.wait_edit(picker.id, lambda m: album_complete(m, name), "Загрузка четырёх изображений", UPLOAD_TIMEOUT)
    check_deltas(before, await baseline(chat, "yandex"), 4)
    require(album_complete(await chat.current(picker.id), name), "Изменился итоговый статус альбома.")
    for message in await chat.recent(after):
        if name in text_of(message):
            require(no_error(message), "Dev-бот сообщил об ошибке или повторе синтетического альбома.")


def run(scenario, prefix):
    name = f"e2e-{prefix}-{secrets.token_hex(6)}"
    try:
        asyncio.run(run_scenario(scenario, name))
    except SmokeFailure as exc:
        print(f"Telegram FAIL: {exc}", flush=True)
        pytest.fail("Telegram FAIL; см. этап выше.", pytrace=False)
    except (Exception, KeyboardInterrupt):
        # Unexpected exceptions may include account details, request objects or chat text.
        print("Telegram FAIL: локальная ошибка настройки, авторизации или выполнения.", flush=True)
        pytest.fail("Telegram FAIL; проверь локальную настройку по README.", pytrace=False)
    print("Telegram PASS. Облако: ручная проверка ещё не выполнена.", flush=True)


def test_google():
    run(google, "g")


def test_yandex():
    run(yandex, "y")

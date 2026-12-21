"""The two local Most Files Dev smoke scenarios."""

import re

from screens import (CATEGORY, album_choice_anchor, album_complete, baseline, category_picker_anchor, check_deltas,
                     google_card, no_error)
from synthetic import pdf, png
from telegram_local import UPLOAD_TIMEOUT, BotChat, require, text_of


async def test_google(chat: BotChat, run_name: str) -> None:
    before = await baseline(chat, "google")
    fixture = pdf(run_name)
    expected = fixture.getvalue()

    # Save the PDF to the category.
    after = await chat.upload(fixture, run_name)
    picker = await chat.wait_screen(after, lambda m: text_of(m) == "В какую категорию сохранить?",
                                    "Выбор категории PDF")
    doc_id = category_picker_anchor(picker, "cat")
    await chat.click(picker, after, CATEGORY, "cat", doc_id)
    await chat.wait_edit(picker.id, lambda m: google_card(m, run_name, doc_id), "Загрузка PDF", UPLOAD_TIMEOUT)
    check_deltas(before, await baseline(chat, "google"), added=1)

    # Find it and get the same bytes back.
    after = await chat.send(run_name)
    search = await chat.wait_screen(after, lambda m: text_of(m).startswith("Нашёл"), "Поиск PDF")
    await chat.click(search, after, "☁ 📄 " + run_name, "oc", doc_id)
    card = await chat.wait_edit(search.id, lambda m: google_card(m, run_name, doc_id), "Карточка из поиска")
    await chat.click(card, after, "📤 Прислать", "snd", doc_id)
    received = await chat.wait_new(card.id, lambda m: text_of(m) == f"{run_name} · {CATEGORY}", "Получение PDF")
    require(received.document and received.document.mime_type == "application/pdf"
            and received.document.size == len(expected), "Бот прислал файл другого типа или размера.")
    require(await chat.download(received) == expected, "Байты полученного PDF не совпали с исходными.")


async def test_yandex(chat: BotChat, run_name: str) -> None:
    before = await baseline(chat, "yandex")
    files = [png(f"{run_name}-{i}") for i in range(1, 5)]

    # Send a four-image album and save it one by one.
    after = await chat.upload(files, run_name)
    choice = await chat.wait_screen(after, lambda m: re.match(r"Альбом:\s*4\s+изображения\b", text_of(m)),
                                    "Выбор действия для альбома")
    require("Уже есть у тебя" not in text_of(choice), "Часть синтетического альбома уже существует.")
    doc_id = album_choice_anchor(choice)
    await chat.click(choice, after, "💾 Сохранить по одному", "gpk", doc_id)
    picker = await chat.wait_edit(choice.id, lambda m: text_of(m) == "Выбери категорию для альбома:",
                                  "Выбор категории альбома")
    category_picker_anchor(picker, "ga", doc_id)
    await chat.click(picker, after, CATEGORY, "ga", doc_id)
    await chat.wait_edit(picker.id, lambda m: album_complete(m, run_name), "Загрузка четырёх изображений",
                         UPLOAD_TIMEOUT)
    check_deltas(before, await baseline(chat, "yandex"), added=4)

    # The final status stays successful and no message blames these documents.
    require(album_complete(await chat.current(picker.id), run_name), "Изменился итоговый статус альбома.")
    for message in await chat.recent(after):
        if run_name in text_of(message):
            require(no_error(message), "Dev-бот сообщил об ошибке или повторе синтетического альбома.")

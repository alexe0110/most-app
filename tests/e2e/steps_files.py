"""Steps that the Most Files scenarios share. Each one waits for its result, so a scenario stays a plain list."""

import asyncio
from datetime import date, timedelta
from io import BytesIO
from typing import Any

from telethon.tl.custom import Message

from config import ScenarioFailure, require
from screens_files import (BACK, CHANGE_CATEGORY, CONFIRM_DELETE, DELETE, ONE_BY_ONE, OTHER, RENAME, Cloud, Counts,
                           counts, document_label, is_card, is_deleted, is_stored)
from telegram_local import UPLOAD_TIMEOUT, BotChat, has_button, rpc, starts, text_of


SYNC_CHECKS = 10
SYNC_PAUSE = 5


async def open_settings(chat: BotChat, cloud: str) -> Message:
    """Opens /settings and checks that exactly the needed cloud is connected."""
    sent = await chat.send("/settings")
    screen = await chat.wait(sent, lambda m: "\nДокументов: " in text_of(m), "Экран /settings")
    require(starts(screen, cloud), "В /settings не то облако, которое нужно сценарию.")
    require("Аккаунт не проверен" not in text_of(screen), "Аккаунт облака не проверен: подключи облако заново.")
    return screen


async def read_counts(chat: BotChat, cloud: str) -> Counts:
    return counts(await open_settings(chat, cloud))


async def open_catalog(chat: BotChat) -> Message:
    sent = await chat.send("/list")
    return await chat.wait(sent, lambda m: starts(m, "Твои документы:", "Пока пусто"), "Каталог")


async def send_group(chat: BotChat, files: list[BytesIO], caption: str) -> tuple[Message, list[str]]:
    """Sends several files in one message; the bot numbers their titles after the common caption."""
    sent = await chat.upload(files, caption)
    titles = [f"{caption} ({i})" for i in range(1, len(files) + 1)]
    for title in titles:
        chat.dump.created(title)
    return sent, titles


async def pick_category(chat: BotChat, sent: Message, question: str, category: str = OTHER) -> None:
    picker = await chat.wait(sent, lambda m: starts(m, question) and has_button(m, category), "Выбор категории")
    await chat.click(picker, category)


async def save_one(chat: BotChat, file: BytesIO, title: str, category: str = OTHER,
                   timeout: float = UPLOAD_TIMEOUT) -> Message:
    """Sends a file and picks its category. Returns the sent message: the picker may disappear in a common status."""
    sent = await chat.upload([file], title, timeout)
    chat.dump.created(title)
    await pick_category(chat, sent, "В какую категорию сохранить?", category)
    return sent


async def save_images_one_by_one(chat: BotChat, images: list[BytesIO], caption: str) -> tuple[Message, list[str]]:
    sent, titles = await send_group(chat, images, caption)
    choice = await chat.wait(sent, lambda m: starts(m, f"Альбом: {len(images)} изображения"), "Выбор для альбома")
    await chat.click(choice, ONE_BY_ONE)
    await pick_category(chat, sent, "Выбери категорию для альбома:")
    return sent, titles


async def find(chat: BotChat, title: str) -> Message:
    """Searches by the whole title. Similar titles may be found too, only the exact one counts."""
    sent = await chat.send(title)
    return await chat.wait(sent, lambda m: document_label(m, title), "Документ в поиске")


async def open_card(chat: BotChat, page: Message, title: str) -> Message:
    """Opens a document from a page of a list or a search."""
    await chat.click(page, document_label(page, title))
    return await chat.wait(page, lambda m: is_card(m, title) and has_button(m, BACK), "Карточка из списка")


async def reopen_until_stored(chat: BotChat, title: str, cloud: Cloud, file: str, folder: str) -> None:
    """Opens the card again and again: the docs do not promise that an open one follows the update of the copy."""
    for _ in range(SYNC_CHECKS):
        if is_stored(await open_card(chat, await find(chat, title), title), cloud, file, folder):
            return
        await asyncio.sleep(SYNC_PAUSE)
    raise ScenarioFailure("Карточка так и не показала копию в облаке после правки.")


async def answer(chat: BotChat, text: str) -> None:
    """Types what the bot asks for. It removes such messages to keep the chat clean."""
    await chat.wait_deleted(await chat.send(text), "Ответ пользователя убран из чата")


async def rename(chat: BotChat, card: Message, old: str, new: str) -> Message:
    await chat.click(card, RENAME)
    prompt = await chat.wait(card, lambda m: starts(m, f"Сейчас: «{old}»"), "Запрос названия")
    await answer(chat, new)
    renamed = await chat.wait(prompt, lambda m: is_card(m, new), "Карточка с новым названием")
    chat.dump.renamed(old, new)
    return renamed


async def change_category(chat: BotChat, card: Message, title: str, category: str) -> Message:
    await chat.click(card, CHANGE_CATEGORY)
    picker = await chat.wait(card, lambda m: starts(m, f"Новая категория для «{title}»"), "Выбор новой категории")
    await chat.click(picker, category)
    return await chat.wait(picker, lambda m: is_card(m, title, category), "Карточка с новой категорией")


async def set_reminder(chat: BotChat, screen: Message, title: str, expires: date, days: int) -> Message:
    """Types the expiry date after «⏰ Срок» or «⏰ Изменить дату» and picks «За N дней»; returns the card."""
    remind = f"{expires - timedelta(days=days):%d.%m.%Y}"
    prompt = await chat.wait(screen, lambda m: starts(m, "Пришли дату окончания срока"), "Запрос даты")
    await answer(chat, f"{expires:%d.%m.%Y}")
    leads = await chat.wait(prompt, lambda m: starts(m, f"Срок: {expires:%d.%m.%Y}"), "Выбор напоминания")
    await chat.click(leads, f"За {days} дней · {remind}")
    return await chat.wait(
        leads, lambda m: is_card(m, title) and f"⏰ Напомню {remind} в 10:00" in text_of(m)
        and has_button(m, f"⏰ до {expires:%d.%m.%Y}"), "Карточка с напоминанием")


async def delete_document(chat: BotChat, title: str, note: str = "Вернуть его будет нельзя") -> None:
    """Deletes a document found by its title and checks that the search does not find it any more.

    Args:
        chat: The chat with the bot.
        title: The exact title.
        note: What the confirmation says about the consequences.
    """
    card = await open_card(chat, await find(chat, title), title)
    await chat.click(card, DELETE)
    question = await chat.wait(card, lambda m: starts(m, f"Удалить «{title}»"), "Подтверждение удаления")
    require(note in text_of(question), "Подтверждение не говорит, что будет с файлом.")
    await chat.click(question, CONFIRM_DELETE)
    await chat.wait(question, lambda m: is_deleted(m, title), "Документ удалён")
    sent = await chat.send(title)
    page = await chat.wait(sent, lambda m: starts(m, "Нашёл", "Ничего не нашёл"), "Поиск после удаления")
    require(not document_label(page, title), "Удалённый документ всё ещё находится поиском.")
    chat.dump.deleted(title)


async def send_inline_result(chat: BotChat, result: Any) -> bytes:
    """Sends an inline result to Saved Messages, the one other chat nobody else reads, and removes it again."""
    # Said before the file is sent: if the answer is lost, its message is not known and stays there.
    chat.dump.check_by_hand("Telegram: в «Избранном» нет файла этого запуска. Если есть, удали его.")
    chat.dump.action("inline_send")
    saved = await rpc("Отправка в «Избранное»", result.click("me"))
    require(saved is not None, "Не подтверждена отправка в «Избранное».")
    try:
        require(saved.via_bot_id == chat.peer.user_id, "Файл в «Избранном» отправлен не через dev-бота.")
        return await chat.download(saved)
    finally:
        await rpc("Удаление из «Избранного»", chat.client.delete_messages("me", [saved.id]))

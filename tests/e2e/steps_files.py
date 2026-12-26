"""Steps that the Most Files scenarios share. Each one waits for its result, so a scenario stays a plain list."""

import asyncio
from datetime import date, timedelta
from io import BytesIO
from typing import Any

from telethon.tl.custom import Message

from config import ScenarioFailure, require
from screens_files import (BACK, CHANGE_CATEGORY, CHANGE_DATE, CONFIRM_DELETE, COPY, DELETE, EXPIRY, MORE, NO_CLOUD,
                           ONE_BY_ONE, OTHER, RENAME, TO_CARD, Cloud, Counts, counts, document_label, is_card, is_copy,
                           is_deleted, is_more, is_settings, is_stored)
from telegram_local import UPLOAD_TIMEOUT, BotChat, has_button, rpc, starts, text_of


SYNC_CHECKS = 10
SYNC_PAUSE = 5


async def open_settings(chat: BotChat, cloud: Cloud | None = None) -> Message:
    """Opens /settings and checks that exactly the needed cloud, or none, is connected."""
    sent = await chat.send("/settings")
    screen = await chat.wait(sent, is_settings, "Экран /settings")
    lines = text_of(screen).splitlines()
    require(not any(line.startswith("⚠ Не удалось проверить аккаунт") for line in lines),
            "Аккаунт облака не проверен: подключи облако заново.")
    require((cloud.connected if cloud else NO_CLOUD) in lines, "В /settings не то облако, которое нужно сценарию.")
    return screen


async def read_counts(chat: BotChat, cloud: Cloud | None = None) -> Counts:
    return counts(await open_settings(chat, cloud), cloud)


async def open_catalog(chat: BotChat) -> Message:
    sent = await chat.send("/list")
    return await chat.wait(sent, lambda m: starts(m, "📁 Мои документы · ", "📁 Пока нет документов."), "Каталог")


async def send_group(chat: BotChat, files: list[BytesIO], caption: str) -> tuple[Message, list[str]]:
    """Sends several files in one message; the bot numbers their titles after the common caption."""
    sent = await chat.upload(files, caption)
    titles = [f"{caption} ({i})" for i in range(1, len(files) + 1)]
    for title in titles:
        chat.dump.created(title)
    return sent, titles


async def pick_category(chat: BotChat, sent: Message, heads: tuple[str, ...], question: str,
                        category: str = OTHER) -> None:
    """Answers where to save the files; the picker begins with one of the heads and ends with the question."""
    picker = await chat.wait(sent, lambda m: starts(m, *heads) and text_of(m).endswith(question)
                             and has_button(m, category), "Выбор категории")
    await chat.click(picker, category)


async def save_one(chat: BotChat, file: BytesIO, title: str, category: str = OTHER,
                   timeout: float = UPLOAD_TIMEOUT) -> Message:
    """Sends a file and picks its category. Returns the sent message: the picker may disappear in a common status."""
    sent = await chat.upload([file], title, timeout)
    chat.dump.created(title)
    await pick_category(chat, sent, (f"📄 {title}\n", f"🖼 {title}\n"), "\n\nКуда сохранить документ?", category)
    return sent


async def save_images_one_by_one(chat: BotChat, images: list[BytesIO], caption: str) -> tuple[Message, list[str]]:
    sent, titles = await send_group(chat, images, caption)
    choice = await chat.wait(sent, lambda m: starts(m, f"🖼 {len(images)} фотографии\n")
                             and "Собрать фото в один PDF или сохранить каждое" in text_of(m), "Выбор для альбома")
    await chat.click(choice, ONE_BY_ONE)
    question = "🖼 Куда сохранить фотографии?"
    await pick_category(chat, sent, (question,), question)
    return sent, titles


async def find(chat: BotChat, title: str) -> Message:
    """Searches by the whole title. Similar titles may be found too, only the exact one counts."""
    sent = await chat.send(title)
    return await chat.wait(sent, lambda m: document_label(m, title), "Документ в поиске")


async def open_card(chat: BotChat, page: Message, title: str) -> Message:
    """Opens a document from a page of a list or a search."""
    await chat.click(page, document_label(page, title))
    return await chat.wait(page, lambda m: is_card(m, title) and has_button(m, BACK), "Карточка из списка")


async def reopen_until_stored(chat: BotChat, title: str, cloud: Cloud) -> Message:
    """Opens the card again and again: the docs do not promise that an open one follows the update of the copy."""
    for _ in range(SYNC_CHECKS):
        card = await open_card(chat, await find(chat, title), title)
        if is_stored(card, cloud):
            return card
        await asyncio.sleep(SYNC_PAUSE)
    raise ScenarioFailure("Карточка так и не показала копию в облаке после правки.")


async def answer(chat: BotChat, text: str) -> None:
    """Types what the bot asks for. It removes such messages to keep the chat clean."""
    await chat.wait_deleted(await chat.send(text), "Ответ пользователя убран из чата")


async def open_more(chat: BotChat, card: Message, title: str) -> Message:
    """Opens the other actions with a document in place of its card."""
    await chat.click(card, MORE)
    return await chat.wait(card, lambda m: is_more(m, title), "Другие действия с документом")


async def check_copy(chat: BotChat, card: Message, title: str, cloud: Cloud, file: str, folder: str) -> Message:
    """Checks the name and the folder of the copy where the bot shows them and returns to the card."""
    if not cloud.copy:
        return card
    more = await open_more(chat, card, title)
    await chat.click(more, COPY)
    screen = await chat.wait(more, lambda m: is_copy(m, cloud, file, folder), "Имя и папка копии")
    await chat.click(screen, TO_CARD)
    return await chat.wait(screen, lambda m: is_card(m, title), "Снова карточка")


async def rename(chat: BotChat, card: Message, old: str, new: str) -> Message:
    more = await open_more(chat, card, old)
    await chat.click(more, RENAME)
    prompt = await chat.wait(more, lambda m: starts(m, f"Сейчас — «{old}»."), "Запрос названия")
    await answer(chat, new)
    renamed = await chat.wait(prompt, lambda m: is_card(m, new), "Карточка с новым названием")
    chat.dump.renamed(old, new)
    return renamed


async def change_category(chat: BotChat, card: Message, title: str, category: str) -> Message:
    more = await open_more(chat, card, title)
    await chat.click(more, CHANGE_CATEGORY)
    picker = await chat.wait(more, lambda m: f" {title}\n" in text_of(m)
                             and text_of(m).endswith("В какую категорию перенести?"), "Выбор новой категории")
    await chat.click(picker, category)
    return await chat.wait(picker, lambda m: is_card(m, title, category), "Карточка с новой категорией")


async def open_expiry(chat: BotChat, card: Message, title: str, expires: date) -> Message:
    """Opens the screen of the expiry of a document that has one."""
    more = await open_more(chat, card, title)
    await chat.click(more, EXPIRY)
    return await chat.wait(more, lambda m: f" {title}\n\n📅 Действует до {expires:%d.%m.%Y}\n" in text_of(m)
                           and has_button(m, CHANGE_DATE), "Экран срока")


async def set_reminder(chat: BotChat, screen: Message, title: str, expires: date, days: int) -> Message:
    """Types the expiry date after «Указать срок» or «Изменить дату» and picks «За N дней»; returns the card."""
    remind = f"{expires - timedelta(days=days):%d.%m.%Y}"
    prompt = await chat.wait(screen, lambda m: starts(m, "Когда истекает срок документа?"), "Запрос даты")
    await answer(chat, f"{expires:%d.%m.%Y}")
    leads = await chat.wait(prompt, lambda m: starts(m, f"🔔 Когда напомнить?\nСрок действия — {expires:%d.%m.%Y}\n"),
                            "Выбор напоминания")
    await chat.click(leads, f"За {days} дней · {remind}")
    return await chat.wait(
        leads, lambda m: is_card(m, title)
        and f"📅 Действует до {expires:%d.%m.%Y}\n🔔 Напомню {remind} в 10:00" in text_of(m), "Карточка с напоминанием")


async def delete_document(chat: BotChat, title: str, note: str = "Вернуть документ через бота не получится.") -> None:
    """Deletes a document found by its title and checks that the search does not find it any more.

    Args:
        chat: The chat with the bot.
        title: The exact title.
        note: What the confirmation says about the consequences.
    """
    card = await open_card(chat, await find(chat, title), title)
    more = await open_more(chat, card, title)
    await chat.click(more, DELETE)
    question = await chat.wait(more, lambda m: starts(m, f"🗑 Удалить «{title}»?"), "Подтверждение удаления")
    require(note in text_of(question), "Подтверждение не говорит, что будет с файлом.")
    await chat.click(question, CONFIRM_DELETE)
    await chat.wait(question, lambda m: is_deleted(m, title), "Документ удалён")
    sent = await chat.send(title)
    page = await chat.wait(sent, lambda m: starts(m, "🔍 Нашёл", "🔍 Ничего не нашёл"), "Поиск после удаления")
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

"""Steps that the Most Stickers scenarios share. Each one waits for its result."""

from typing import Any

from telethon import functions, types
from telethon.tl.custom import Message

from config import require
from screens_stickers import (CONFIRM_DELETE, DELETE_PACK, EMOJI, MAKE_MOSAIC, MOSAIC_TITLE, MOSAICS, OPEN_PACK,
                              is_new_sticker, is_pack_list, names_pack, pack_label)
from synthetic import png
from telegram_local import BotChat, button_link, has_button, rpc, starts, text_of


# The bot gives one update two minutes, and the result still has to arrive.
WORK_TIMEOUT = 130


async def sticker_set(chat: BotChat, reference: Any, phase: str) -> types.messages.StickerSet:
    """Asks Telegram about a set: Telegram, not the bot, knows what is in it."""
    return await rpc(phase, chat.client(functions.messages.GetStickerSetRequest(reference, hash=0)))


async def public_sticker(chat: BotChat, name: str | None) -> types.Document:
    """The first static sticker of somebody else's set from the config; the bot does not take animated ones."""
    require(name, "Укажи bots.stickers.public_sticker_set в config.json.")
    found = await sticker_set(chat, types.InputStickerSetShortName(name), "Набор из public_sticker_set не найден")
    static = [sticker for sticker in found.documents if sticker.mime_type in ("image/webp", "image/png")]
    require(static and not found.set.emojis, "В наборе из public_sticker_set нет обычного неподвижного стикера.")
    return static[0]


async def check_sticker_is_from(chat: BotChat, sticker: Message, link: str) -> None:
    found = await sticker_set(chat, sticker.file.sticker_set, "Набор нового стикера")
    require(link.endswith(f"/{found.set.short_name}"), "Бот прислал стикер не из пака этого запуска.")


async def send_image(chat: BotChat, name: str) -> Message:
    """Sends an image without a caption; the bot asks for an emoji."""
    sent = await chat.upload([png(name)])
    return await chat.wait(sent, lambda m: starts(m, "Какой эмодзи") and has_button(m, MAKE_MOSAIC), "Выбор эмодзи")


async def wait_added(chat: BotChat, since: Message, title: str) -> str:
    """Waits until a sticker is in the pack; returns the link of the pack."""
    result = await chat.wait(since, lambda m: starts(m, "✅") and names_pack(m, title), "Стикер добавлен", WORK_TIMEOUT)
    return button_link(result, OPEN_PACK)


async def wait_sticker(chat: BotChat, since: Message) -> Message:
    """Waits for the sticker itself, which the bot sends after the result."""
    return await chat.wait(since, is_new_sticker, "Новый стикер с кнопкой отмены")


async def start_pack(chat: BotChat, title: str, image: str) -> str:
    """Starts a pack with an image that has its emoji in the caption; returns the link of the pack."""
    # Said before the pack exists: if the run stops right after its creation, the bot may not have told the link.
    chat.dump.check_by_hand(f"Telegram: пак «{title}» не остался. Если остался, удали его через @Stickers.")
    sent = await chat.send(f"/newpack {title}")
    await chat.wait(sent, lambda m: names_pack(m, title), "Название следующего пака")
    sent = await chat.upload([png(image)], EMOJI)
    link = await wait_added(chat, sent, title)
    chat.dump.created(title, link)
    await wait_sticker(chat, sent)
    return link


async def open_packs(chat: BotChat) -> Message:
    sent = await chat.send("/packs")
    return await chat.wait(sent, is_pack_list, "Список стикер-паков")


async def open_pack(chat: BotChat, title: str, link: str) -> Message:
    """Opens the card of a pack from /packs. New packs come first, so it is on the first page."""
    page = await open_packs(chat)
    require(pack_label(page, title), "Пака нет в /packs.")
    await chat.click(page, pack_label(page, title))
    card = await chat.wait(page, lambda m: names_pack(m, title) and has_button(m, DELETE_PACK), "Карточка пака")
    require(button_link(card, OPEN_PACK) == link, "Карточка ведёт на другой пак.")
    return card


async def open_top_mosaic(chat: BotChat) -> Message | None:
    """Opens the newest mosaic with the default title; None if there is none."""
    packs = await open_packs(chat)
    if not has_button(packs, MOSAICS):
        return None
    await chat.click(packs, MOSAICS)
    page = await chat.wait(packs, lambda m: starts(m, "Твои мозаики"), "Список мозаик")
    label = pack_label(page, MOSAIC_TITLE)
    if not label:
        return None
    await chat.click(page, label, first=True)
    return await chat.wait(page, lambda m: names_pack(m, MOSAIC_TITLE) and has_button(m, DELETE_PACK),
                           "Карточка мозаики")


async def confirm_deletion(chat: BotChat, card: Message, title: str, *, vouched: bool = False) -> None:
    """Deletes the pack whose card is open. vouched: see BotChat.click."""
    await chat.click(card, DELETE_PACK, vouched=vouched)
    question = await chat.wait(card, lambda m: starts(m, "Удалить пак") and names_pack(m, title),
                               "Подтверждение удаления")
    await chat.click(question, CONFIRM_DELETE, vouched=vouched)
    await chat.wait(question, lambda m: "Удалил пак" in text_of(m) and names_pack(m, title), "Пак удалён", WORK_TIMEOUT)


async def delete_pack(chat: BotChat, title: str, link: str) -> None:
    """Deletes a pack of this run and checks that /packs does not show it any more."""
    await confirm_deletion(chat, await open_pack(chat, title, link), title)
    require(not pack_label(await open_packs(chat), title), "Удалённый пак остался в /packs.")
    chat.dump.deleted(title)

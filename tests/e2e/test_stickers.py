"""Most Stickers scenarios: whole paths of a user through Telegram and the dev bot.

Expectations come from docs/products/most-stickers.md. Run one at a time: make test-e2e BOT=stickers SCENARIO=s1.
"""

from config import LocalConfig, require
from screens_stickers import (ADD, ADD_TO_MINE, DELETE_STICKER, EMOJI, MAKE_CURRENT, MAKE_MOSAIC, MOSAIC_TITLE,
                              OPEN_MOSAIC, TO_MOSAIC, is_mosaic_preview, is_same_mosaic, names_pack, no_free_mosaics,
                              pack_label, smallest_grid)
from steps_stickers import (WORK_TIMEOUT, check_sticker_is_from, confirm_deletion, delete_pack, open_pack, open_packs,
                            open_top_mosaic, public_sticker, send_image, start_pack, wait_added, wait_sticker)
from synthetic import png
from telegram_local import BotChat, button_link, confirm, has_button, starts, text_of


async def test_s1(chat: BotChat, local_config: LocalConfig, run_name: str) -> None:
    """Two packs from the first sticker to the deletion.

    Start a pack, add images with and without an emoji in the caption, delete an own sticker, take one from
    somebody else's set, start another pack, return to the first one, delete both.
    """
    first, second = f"{run_name}-a", f"{run_name}-b"

    chat.stage("Чужой набор")
    foreign = await public_sticker(chat, local_config.bot.public_sticker_set)

    chat.stage("Первый пак")
    link = await start_pack(chat, first, f"{run_name}-1")

    chat.stage("Стикер через превью")
    question = await send_image(chat, f"{run_name}-2")
    await chat.click(question, EMOJI)
    preview = await chat.wait(question, lambda m: m.photo and has_button(m, ADD), "Превью стикера",
                              WORK_TIMEOUT)
    await chat.click(preview, ADD)
    require(await wait_added(chat, question, first) == link, "Второй стикер попал в другой пак.")
    sticker = await wait_sticker(chat, question)

    chat.stage("Свой стикер")
    await check_sticker_is_from(chat, sticker, link)
    sent = await chat.resend(sticker)
    offer = await chat.wait(sent, lambda m: has_button(m, DELETE_STICKER), "Действия со своим стикером")
    # The docs do not promise the title here, but this is the answer to the sticker checked above.
    await chat.click(offer, DELETE_STICKER, vouched=True)
    await chat.wait(offer, lambda m: "Удалил стикер" in text_of(m) and names_pack(m, first), "Стикер удалён",
                    WORK_TIMEOUT)

    chat.stage("Чужой стикер")
    sent = await chat.resend(foreign)
    offer = await chat.wait(sent, lambda m: has_button(m, ADD_TO_MINE), "Действия с чужим стикером")
    await chat.click(offer, ADD_TO_MINE)
    require(await wait_added(chat, sent, first) == link, "Чужой стикер попал в другой пак.")
    await wait_sticker(chat, sent)

    chat.stage("Второй пак")
    second_link = await start_pack(chat, second, f"{run_name}-3")
    require(second_link != link, "Второй пак не создан: ссылка та же.")
    require(pack_label(await open_packs(chat), second).startswith("✅ "), "Новый пак не стал текущим.")

    chat.stage("Смена текущего пака")
    card = await open_pack(chat, first, link)
    require("Стикеров: 2 " in text_of(card), "В первом паке должно быть 2 стикера.")
    await chat.click(card, MAKE_CURRENT)
    await chat.wait(card, lambda m: names_pack(m, first) and not has_button(m, MAKE_CURRENT), "Первый пак стал текущим")
    sent = await chat.upload([png(f"{run_name}-4")], EMOJI)
    require(await wait_added(chat, sent, first) == link, "Стикер попал не в текущий пак.")
    await wait_sticker(chat, sent)

    chat.stage("Удаление")
    await delete_pack(chat, first, link)
    await delete_pack(chat, second, second_link)


async def test_s2(chat: BotChat, run_name: str) -> None:
    """A mosaic of custom emoji from an image, found in /packs by its link and deleted.

    Without Pro every run spends one of the 3 free mosaics, so the owner is asked first.
    """
    chat.stage("Pro")
    sent = await chat.send("/pro")
    pro = await chat.wait(sent, lambda m: starts(m, "⭐ Pro до", "Most Stickers Pro"), "Экран /pro")
    if not starts(pro, "⭐ Pro до"):
        confirm("На аккаунте нет Pro: запуск потратит одну из 3 бесплатных мозаик за 30 дней.")

    chat.stage("Превью")
    question = await send_image(chat, f"{run_name}-1")
    await chat.click(question, TO_MOSAIC)
    preview = await chat.wait(question, lambda m: is_mosaic_preview(m) or no_free_mosaics(m), "Превью мозаики",
                              WORK_TIMEOUT)
    require(not no_free_mosaics(preview), "Бесплатные мозаики закончились: подожди или запусти на аккаунте с Pro.")
    grid = smallest_grid(preview)
    require(grid, "Под превью нет других размеров.")
    await chat.click(preview, grid)
    preview = await chat.wait(preview, lambda m: is_mosaic_preview(m, grid), "Превью с другой сеткой", WORK_TIMEOUT)

    chat.stage("Мозаика")
    # Said before the set exists: if the run stops right after its creation, the bot may not have told the link.
    chat.dump.check_by_hand("Telegram: пак «Мозаика» этого запуска не остался. Если остался, удали его через "
                            "@Stickers.")
    await chat.click(preview, MAKE_MOSAIC)
    result = await chat.wait(preview, lambda m: starts(m, "✅ Мозаика"), "Мозаика готова", WORK_TIMEOUT)
    link = button_link(result, OPEN_MOSAIC)
    chat.dump.created(MOSAIC_TITLE, link)

    chat.stage("Удаление")
    card = await open_top_mosaic(chat)
    require(is_same_mosaic(card, link), "Верхняя мозаика в /packs не из этого запуска, удалять её нельзя.")
    await confirm_deletion(chat, card, MOSAIC_TITLE, vouched=True)
    require(not is_same_mosaic(await open_top_mosaic(chat), link), "Удалённая мозаика осталась в /packs.")
    chat.dump.deleted(MOSAIC_TITLE)

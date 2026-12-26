"""Most Files scenarios: whole paths of a user through Telegram, the dev bot and the cloud.

Expectations come from docs/products/most-files/. Run one at a time: make test-e2e BOT=files SCENARIO=f1.
"""

from datetime import datetime, timedelta
from zoneinfo import ZoneInfo

from config import require
from screens_files import (ALREADY_SAVED, BACK, CHANGE_DATE, DELETE_REMINDER, EXPIRY, GOOGLE, INBOX, INLINE_ON, OTHER,
                           SEND, SET_EXPIRY, SORT, TO_INBOX, TOO_LARGE, WORK, YANDEX, Cloud, Counts, category_count,
                           counts, document_label, inline_result, is_all_loaded, is_card, is_edited, is_file_left,
                           is_saved, is_stored)
from steps_files import (change_category, check_copy, delete_document, find, open_card, open_catalog, open_expiry,
                         open_more, open_settings, pick_category, read_counts, rename, reopen_until_stored,
                         save_images_one_by_one, save_one, send_group, send_inline_result, set_reminder)
from synthetic import large_pdf, pdf, png
from telegram_local import UPLOAD_TIMEOUT, BotChat, has_button, starts, text_of


# 21 MB takes about three minutes at 1 Mbit/s.
LARGE_UPLOAD_TIMEOUT = 600


async def test_f1(chat: BotChat, run_name: str) -> None:
    """One document from the first save to the deletion, without a cloud.

    Save an image, get it back, rename it, move it to another category, set, change and remove a reminder,
    find it in the catalog, by search and from another chat, delete it.
    """
    title, renamed = run_name, f"{run_name}-new"
    image = png(title)

    chat.stage("Исходные счётчики")
    settings = await open_settings(chat)
    require(INLINE_ON in text_of(settings).splitlines(), "Включи «Отправка в другие чаты» в /settings dev-бота.")
    before, at_work = counts(settings, None), category_count(await open_catalog(chat), WORK)

    chat.stage("Сохранение")
    sent = await save_one(chat, image, title)
    card = await chat.wait(sent, lambda m: is_card(m, title, OTHER), "Карточка документа")

    chat.stage("Прислать")
    await chat.click(card, SEND)
    received = await chat.wait(card, lambda m: m.document and text_of(m) == f"{title} · {OTHER}", "Файл от бота")
    require(await chat.download(received) == image.getvalue(), "Бот прислал не те байты.")

    chat.stage("Название и категория")
    card = await rename(chat, card, title, renamed)
    require(is_card(card, renamed, OTHER), "После переименования изменилась категория.")
    card = await change_category(chat, card, renamed, WORK)

    chat.stage("Срок")
    today = datetime.now(ZoneInfo("Asia/Almaty")).date()
    expires, later = today + timedelta(days=60), today + timedelta(days=90)
    more = await open_more(chat, card, renamed)
    await chat.click(more, SET_EXPIRY)
    card = await set_reminder(chat, more, renamed, expires, days=30)
    reminder = await open_expiry(chat, card, renamed, expires)
    await chat.click(reminder, CHANGE_DATE)
    card = await set_reminder(chat, reminder, renamed, later, days=7)
    reminder = await open_expiry(chat, card, renamed, later)
    await chat.click(reminder, DELETE_REMINDER)
    card = await chat.wait(reminder, lambda m: is_card(m, renamed, WORK) and "Действует до" not in text_of(m),
                           "Карточка без срока")
    more = await open_more(chat, card, renamed)
    require(has_button(more, SET_EXPIRY) and not has_button(more, EXPIRY), "Срок удалён, а в «Ещё» он есть.")

    chat.stage("Каталог")
    catalog = await open_catalog(chat)
    require(category_count(catalog, WORK) == at_work + 1, "Счётчик категории вырос не на 1.")
    await chat.click(catalog, f"{WORK} · {at_work + 1}")
    page = await chat.wait(catalog, lambda m: starts(m, f"💼 {WORK} · {at_work + 1}\n"), "Страница категории")
    require(document_label(page, renamed), "Документа нет на первой странице категории.")
    card = await open_card(chat, page, renamed)
    await chat.click(card, BACK)
    await chat.wait(card, lambda m: starts(m, f"💼 {WORK} · ") and document_label(m, renamed), "Снова страница категории")

    chat.stage("Поиск и inline")
    await find(chat, renamed)
    results = await chat.inline(renamed, lambda found: inline_result(found, renamed), "Документ в inline")
    forwarded = await send_inline_result(chat, inline_result(results, renamed))
    require(forwarded == image.getvalue(), "Inline отправил не те байты.")

    chat.stage("Удаление")
    await delete_document(chat, renamed)
    await chat.inline(renamed, lambda found: not inline_result(found, renamed), "Документа нет в inline")
    require(category_count(await open_catalog(chat), WORK) == at_work, "Счётчик категории не вернулся.")
    require(await read_counts(chat) == before, "Счётчик документов не вернулся.")


async def test_f2(chat: BotChat, run_name: str) -> None:
    """The same PDF sent twice is one document: the bot shows the card of the first one."""
    chat.stage("Исходные счётчики")
    before = await read_counts(chat)

    chat.stage("Сохранение")
    sent = await save_one(chat, pdf(run_name), run_name)
    await chat.wait(sent, lambda m: is_card(m, run_name, OTHER), "Карточка документа")

    chat.stage("Дубликат")
    again = await chat.resend(sent)
    await chat.wait(again, lambda m: starts(m, ALREADY_SAVED), "Ответ про дубликат")
    await chat.wait(again, lambda m: is_card(m, run_name, OTHER), "Карточка первого документа")
    require((await read_counts(chat)).total == before.total + 1, "Документов стало больше не на 1.")

    chat.stage("Удаление")
    await delete_document(chat, run_name)
    require(await read_counts(chat) == before, "Счётчик документов не вернулся.")


async def test_f3(chat: BotChat, run_name: str) -> None:
    """Several files at once, without a cloud, and a file put into «Входящие».

    Only an album of images offers a choice; PDFs and a mixed album go straight to the category.
    """
    images, pdfs, mixed, inbox = (f"{run_name}-{part}" for part in ("img", "pdf", "mix", "inbox"))

    chat.stage("Исходные счётчики")
    before = await read_counts(chat)
    catalog = await open_catalog(chat)
    other, unsorted = category_count(catalog, OTHER), category_count(catalog, INBOX)

    chat.stage("Альбом картинок")
    sent, titles = await save_images_one_by_one(chat, [png(f"{images}-{i}") for i in range(3)], images)
    await chat.wait(sent, lambda m: starts(m, f"Сохранил 3 документа в категории «{OTHER}»."), "Итог альбома картинок")

    chat.stage("Два PDF")
    sent, more = await send_group(chat, [pdf(f"{pdfs}-{i}") for i in range(2)], pdfs)
    titles += more
    await pick_category(chat, sent, ("📄 2 файла\n",), "\n\nКуда сохранить файлы?")
    await chat.wait(sent, lambda m: starts(m, f"Сохранил 2 документа в категории «{OTHER}»."), "Итог двух PDF")

    chat.stage("Смешанный альбом")
    sent, more = await send_group(chat, [png(f"{mixed}-0"), png(f"{mixed}-1"), pdf(f"{mixed}-2")], mixed)
    titles += more
    await pick_category(chat, sent, ("📄 3 файла\n",), "\n\nКуда сохранить файлы?")
    await chat.wait(sent, lambda m: starts(m, f"Сохранил 3 документа в категории «{OTHER}»."), "Итог смешанного альбома")

    chat.stage("Входящие")
    sent = await save_one(chat, png(inbox), inbox, TO_INBOX)
    await chat.wait(sent, lambda m: is_card(m, inbox, INBOX), "Карточка во «Входящих»")
    catalog = await open_catalog(chat)
    require(category_count(catalog, OTHER) == other + 8, "Счётчик «Другое» вырос не на 8.")
    require(category_count(catalog, INBOX) == unsorted + 1, "Счётчик «Входящие» вырос не на 1.")
    await chat.click(catalog, f"{INBOX} · {unsorted + 1}")
    page = await chat.wait(catalog, lambda m: document_label(m, inbox), "Страница «Входящие»")
    card = await open_card(chat, page, inbox)
    require(has_button(card, SORT), "В карточке из «Входящих» нет «Выбрать категорию».")
    require((await read_counts(chat)).total == before.total + 9, "Документов стало больше не на 9.")

    chat.stage("Удаление")
    for title in (*titles, inbox):
        await delete_document(chat, title)
    require(await read_counts(chat) == before, "Счётчик документов не вернулся.")


async def test_f4(chat: BotChat, run_name: str) -> None:
    """Documents with copies on Google Drive: the copy follows an edit and goes to the trash with the document."""
    await cloud_path(chat, run_name, GOOGLE)


async def test_f5(chat: BotChat, run_name: str) -> None:
    """Documents with copies on Yandex Disk: the bot never changes a copy it has made and says so."""
    await cloud_path(chat, run_name, YANDEX)


async def cloud_path(chat: BotChat, run_name: str, cloud: Cloud) -> None:
    """Save an image and an album, edit a document, save a file over the limit, delete everything."""
    title, renamed, images, large = (f"{run_name}-{part}" for part in ("doc", "new", "img", "large"))
    edited_file = cloud.edited_file.format(old=title, new=renamed)

    chat.stage("Исходные счётчики")
    before = await read_counts(chat, cloud)

    chat.stage("Один документ")
    sent = await save_one(chat, png(title), title)
    card = await chat.wait(sent, lambda m: is_card(m, title, OTHER) and is_stored(m, cloud),
                           "Карточка с копией в облаке", UPLOAD_TIMEOUT)
    await check_copy(chat, card, title, cloud, f"{title}.png", OTHER)

    chat.stage("Альбом")
    album, titles = await save_images_one_by_one(chat, [png(f"{images}-{i}") for i in range(3)], images)
    await chat.wait(album, lambda m: is_all_loaded(m, cloud, OTHER, len(titles)), "Итог загрузки альбома",
                    UPLOAD_TIMEOUT)
    for name in titles:
        card = await open_card(chat, await find(chat, name), name)
        require(is_stored(card, cloud), "Файл альбома загружен, а карточка об этом не говорит.")
        await check_copy(chat, card, name, cloud, f"{name}.png", OTHER)
        chat.dump.check_by_hand(cloud.check.format(file=f"{name}.png", folder=OTHER))

    chat.stage("Название и категория")
    card = await rename(chat, await open_card(chat, await find(chat, title), title), title, renamed)
    card = await change_category(chat, card, renamed, WORK)
    chat.dump.check_by_hand(cloud.check.format(file=edited_file, folder=cloud.edited_folder))
    await chat.wait(card, lambda m: is_edited(m, cloud), "Что с копией после правки")
    card = await reopen_until_stored(chat, renamed, cloud)
    await check_copy(chat, card, renamed, cloud, edited_file, cloud.edited_folder)

    chat.stage("Файл больше 20 МБ")
    await save_one(chat, large_pdf(large), large, timeout=LARGE_UPLOAD_TIMEOUT)
    # Soon after the album the file may get into the status of the album, which is above it in the chat.
    await chat.wait(album, lambda m: is_saved(m, large), "Большой файл сохранён")
    chat.dump.check_by_hand(cloud.check_large.format(file=f"{large}.pdf"))
    card = await open_card(chat, await find(chat, large), large)
    require(TOO_LARGE in text_of(card), "Карточка не говорит, что файл больше 20 МБ только в Telegram.")
    expected = Counts(before.total + 5, before.in_cloud + 4, before.telegram_only + 1)
    require(await read_counts(chat, cloud) == expected, "Не сошлись счётчики /settings.")

    chat.stage("Копия после правки")
    # Right after the edit the card may still be the old one, so an update that failed shows only now.
    card = await open_card(chat, await find(chat, renamed), renamed)
    require(is_stored(card, cloud), "Копия в облаке не обновилась после правки.")
    card = await check_copy(chat, card, renamed, cloud, edited_file, cloud.edited_folder)

    chat.stage("Удаление")
    for name in (renamed, *titles):
        await delete_document(chat, name, cloud.delete_note)
    await delete_document(chat, large)
    require(await read_counts(chat, cloud) == before, "Счётчики /settings не вернулись.")
    # A background job moves the files to the trash, so its error comes on its own, after the deletion.
    await chat.check_never_said(card, is_file_left, "Без ошибок удаления в облаке")

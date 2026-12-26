"""The dump must tell what happened and never show documents, contacts or secrets of the owner."""

import json
from pathlib import Path
import stat
from typing import Any

import pytest

from dump import FOREIGN, HIDDEN, Attachment, Dump, Redactor, Screen
import screens_files
import screens_stickers


RUN = "e2e-f1-1a2b3c4d"
PACK = "https://t.me/addstickers/s0a1b2c_by_example_dev_bot"


@pytest.fixture
def files() -> Redactor:
    return Redactor(screens_files.WORDS)


@pytest.fixture
def stickers() -> Redactor:
    return Redactor(screens_stickers.WORDS)


@pytest.fixture
def dump(tmp_path: Path) -> Dump:
    return Dump(tmp_path, RUN, "files", "none", screens_files.WORDS)


def steps(dump: Dump) -> list[dict[str, Any]]:
    return [json.loads(line) for line in (dump.path / "steps.jsonl").read_text(encoding="utf-8").splitlines()]


def summary(dump: Dump) -> str:
    return (dump.path / "summary.md").read_text(encoding="utf-8")


@pytest.mark.parametrize(("label", "shown"), [
    ("Категория", True),
    ("Работа · 12", True),
    ("За 30 дней · 01.12.2027", True),
    ("Срок и напоминание", True),
    ("😎", True),
    ("▶", True),
    (f"{RUN}-img (2)", True),
    (f"⚠ {RUN}-img (2)", True),
    (f"31.12.2027 · {RUN}", True),
    ("Паспорт Иванова", False),
    ("⚠ Паспорт Иванова", False),
    ("4500 123456", False),
    ("31.12.2027 · Паспорт Иванова", False),
    # What tells equal titles apart does not vouch for them.
    ("Паспорт Иванова · PDF", False),
    ("Паспорт Иванова · № 2", False),
    ("Какая-то новая кнопка", False),
    # An own title does not vouch for what stands next to it.
    (f"Паспорт Иванова {RUN}", False),
    (f"{RUN} Паспорт Иванова", False),
])
def test_buttons(files: Redactor, label: str, shown: bool) -> None:
    assert files.button(label) == (label if shown else FOREIGN)


@pytest.mark.parametrize(("line", "expected"), [
    # Titles in quotes.
    (f"🗑 Удалить «{RUN}»?", None),
    ("Сохранил 3 документа в категории «Другое».", None),
    ("Повторить загрузку можно в разделе «Облако».", None),
    ("Ищу по названию и категории. Напиши, например, «билет».", None),
    ("🗑 Удалить «Паспорт Иванова»?", f"🗑 Удалить «{FOREIGN}»?"),
    ("Удалить «123456»?", f"Удалить «{FOREIGN}»?"),
    (f"🔍 Ничего не нашёл по запросу «{RUN}»", None),
    (f"Сейчас — «{RUN}». Пришли новое название. Можно до 100 символов.", None),
    ("Не загрузил «Паспорт Иванова»", f"Не загрузил «{FOREIGN}»"),
    (f"«{RUN}» рядом с «Работа».", f"«{FOREIGN}»."),
    ("Удалить «Договор «Ромашка» 2020»? Документ", f"Удалить «{FOREIGN}»? Документ"),
    ("Удалить «Работа» Иванова»? Документ", f"Удалить «{FOREIGN}»? Документ"),
    (f"Удалить «{RUN}» Иванова»? Документ", f"Удалить «{FOREIGN}»? Документ"),
    ("Удалить «Иванов» и «Петров»?", f"Удалить «{FOREIGN}»?"),
    # The file of a copy, which has no quotes.
    (f"Файл {RUN}.png в папке «Другое».", None),
    (f"Папка «Другое»\nИмя файла\n{RUN}.png", None),
    (f"Папка «Копии Most»\nИмя файла\n{RUN}.png", None),
    ("Файл Паспорт Иванова.pdf в папке «Другое».", f"Файл {FOREIGN} в папке «Другое»."),
    ("Папка «Другое»\nИмя файла\nПаспорт Иванова.pdf", f"Папка «Другое»\nИмя файла\n{FOREIGN}"),
    ("Папка «Другое»\nИмя файла\nФайл Иванов в папке «Другое».", f"Папка «Другое»\nИмя файла\n{FOREIGN}"),
    ("Файл Иванов в папке «Работа» 1.pdf в папке «Другое».", f"Файл {FOREIGN} в папке «Другое»."),
    (f"Файл {RUN}.png в папке «Паспорт Иванова».", f"Файл {RUN}.png в папке «{FOREIGN}»."),
    ("🗑 Документ удалён. Файл остался на Google Диске — удали его вручную.", None),
    # The first line of a card and the headings under the same icons.
    (f"📄 {RUN}", None),
    *((f"{icon} {title}", f"{icon} {FOREIGN}")
      for icon in [*screens_files.CATEGORY_ICONS.values(), "🖼"] for title in ("Паспорт Иванова", "Иванов · 3")),
    (f"💼 {RUN} Паспорт Иванова", f"💼 {FOREIGN}"),
    ("📁 Мои документы · 12", None),
    ("💼 Работа · 3", None),
    ("🖼 3 фотографии", None),
    ("🖼 Куда сохранить фотографии?", None),
    ("Паспорт и ID · PDF · 3 стр. · 194 КБ", None),
    # Lists: counters and bare titles.
    (f"• {RUN} (1)", None),
    ("• На Google Диске — 5", None),
    ("• Только в Telegram — 7", None),
    ("• Паспорт Иванова", f"• {FOREIGN}"),
    ("• Паспорт Иванова — 7", f"• {FOREIGN}"),
    ("• «Ромашка» и Иванов", f"• {FOREIGN}"),
    ("• 🚗 Иванов", f"• {FOREIGN}"),
    (f"• {RUN}, Паспорт Иванова", f"• {FOREIGN}"),
    ("📅 Действует до 01.12.2027", None),
    # Contacts, links and numbers anywhere.
    ("Данные: https://example.com/privacy?id=1", f"Данные: {HIDDEN}"),
    ("Открой t.me/somebody или www.example.com", f"Открой {HIDDEN} или {HIDDEN}"),
    ("Пиши на ivan.petrov@example.com", f"Пиши на {HIDDEN}"),
    ("Пиши @ivan_petrov, @Stickers или @most_files_dev_bot", f"Пиши {HIDDEN}, @Stickers или @most_files_dev_bot"),
    ("Телефон +7 (999) 123-45-67", f"Телефон {HIDDEN}"),
    ("Чат -1001234567890", f"Чат -{HIDDEN}"),
    ("5000 документов на 22.12.2026 в 10:00", None),
    ("e2e-f1-12345678: готово", None),
])
def test_text(files: Redactor, line: str, expected: str | None) -> None:
    assert files.text(f"Начало\n{line}\nКонец") == f"Начало\n{expected or line}\nКонец"


@pytest.mark.parametrize(("text", "expected"), [
    ("Удалить «Паспорт\nИванова", f"Удалить «{FOREIGN}"),
    ("Паспорт\nИванова»? Вернуть", f"{FOREIGN}»? Вернуть"),
    ("Удалить «Работа» и «Паспорт\nИванова", f"Удалить «{FOREIGN}"),
    ("По «Работа»\nИванов\n«Другое» ничего", f"По «{FOREIGN}» ничего"),
])
def test_quotes_are_matched_over_the_whole_text(files: Redactor, text: str, expected: str) -> None:
    assert files.text(text) == expected


@pytest.mark.parametrize(("caption", "expected"), [
    (f"{RUN} · Другое", None),
    ("Паспорт Иванова · Паспорт и ID", f"{FOREIGN} · Паспорт и ID"),
    ("Паспорт Иванова", FOREIGN),
    (f"Паспорт Иванова · {RUN} · Другое", f"{FOREIGN} · Другое"),
    (f"{RUN} · Паспорт Иванова", f"{RUN} · {FOREIGN}"),
])
def test_captions(files: Redactor, caption: str, expected: str | None) -> None:
    shown = files.screen(Screen(caption, attachment=Attachment("image/png", 1)))
    assert shown["text"] == (expected or caption)


@pytest.mark.parametrize("text", [
    # The search echo repeats a query as it was typed, so a pair of quotes may span several lines.
    "🔍 Ничего не нашёл по запросу «пароль\nКарта Иванова\nконец»\nИщу по названию и категории.",
    # Titles keep control characters that are not spaces to the bot; they must not start a new, unguarded line.
    "📁 Другое\x1cИванов\nДругое · PDF",
    "• Другое\x1cИванов",
    # A title with quotes of its own, placed so that they pair up into two known words.
    "Удалить «Работа» Иванов «Другое»?",
    # Only pack titles of Most Stickers end with a bot name; here it is a part of the title.
    "💼 Работа @ivanov_bot",
])
def test_no_part_of_a_foreign_title_survives(files: Redactor, text: str) -> None:
    assert "ivanov" not in files.text(text).lower() and "Иванов" not in files.text(text)


def test_file_names_and_inline_results(files: Redactor) -> None:
    assert files.attachment(Attachment("image/png", 5, f"{RUN}-img.png"))["name"] == f"{RUN}-img.png"
    assert files.attachment(Attachment("application/pdf", 5, "Паспорт Иванова.pdf")) == {
        "name": FOREIGN, "type": "application/pdf", "size": 5}
    assert files.screen(Screen(results=(RUN, "Паспорт Иванова"))) == {"results": [RUN, FOREIGN]}


@pytest.mark.parametrize(("line", "expected"), [
    ("✅ Создал пак «Мои стикеры 2» и добавил стикер.", None),
    (f"📦 «{RUN}-a @example_dev_bot»", None),
    ("📦 «Мемы про Ивана @example_dev_bot»", f"📦 «{FOREIGN}»"),
    ("• «Мемы про Ивана» — 4", f"• «{FOREIGN}» — 4"),
    (f"• «{RUN}-a» — 4\n• «{RUN}-b» — 13", None),
    (f"Пак будет называться «{RUN}-b».\n\nСейчас: «{RUN}-a».", None),
    (f"Пак будет называться «{RUN}-b».\n\nСейчас: «Мемы».", f"Пак будет называться «{FOREIGN}»."),
    (f"✅ Теперь новые стикеры попадают в «{RUN}-a».\n\n📦 «{RUN}-a»\nСтикеров: 2 из 120.", None),
])
def test_pack_titles(stickers: Redactor, line: str, expected: str | None) -> None:
    assert stickers.text(line) == (expected or line)


@pytest.mark.parametrize("caption", [
    "Добавить этот стикер в пак?\nЭмодзи: 😎",
    "Сделать мозаику 4×4 из 16 эмодзи?\nЛинии — только на превью, в самих эмодзи их нет.\n"
    "Прозрачные места здесь белые, в эмодзи они останутся прозрачными.\n\n"
    "Картинка не помещается в эту сетку целиком: по краям пропадёт около 12\u00a0%.\n\n"
    "Бесплатных мозаик осталось: 2 из 3 за 30\u00a0дней, на эту уйдёт одна.\n\n"
    "Отправлять такие эмодзи можно только с Telegram Premium. Это подписка самого Telegram, "
    "Most Stickers Pro её не заменяет.",
    "Мозаика 4×4 из 16 эмодзи.\n\nБесплатные мозаики закончились: 3 за 30\u00a0дней. С Pro — без ограничений.",
    "Мозаику я ещё не делал: с прошлого превью изменилось, что на неё уйдёт.\n\n"
    "Сделать мозаику 4×4 из 16 эмодзи?\n\nУ тебя Pro: на эту мозаику ничего не уйдёт.",
])
def test_preview_captions_stay(stickers: Redactor, caption: str) -> None:
    preview = Screen(caption, attachment=Attachment("image/jpeg", 1))
    assert stickers.screen(preview)["text"] == caption


def test_secrets_are_hidden_everywhere(dump: Dump) -> None:
    dump.hide(123456, "0123456789abcdef0123456789abcdef", "ivan", None)
    dump.action("send", text="Ivan 123456")
    dump.toast("Ivan")
    dump.answer([Screen("ivan 0123456789ABCDEF0123456789abcdef")], "ivan", 1, "ok")
    dump.check_by_hand("ivan")
    dump.finish("ivan 123456")
    written = ((dump.path / "steps.jsonl").read_text(encoding="utf-8") + summary(dump)).lower()
    assert HIDDEN in written
    assert not any(secret in written for secret in ("ivan", "123456"))


def test_only_links_of_own_packs_are_shown(dump: Dump) -> None:
    dump.created(f"{RUN}-a", PACK)
    dump.created(f"{RUN}-b", "https://example.com/other")
    dump.answer([Screen(f"Пак: {PACK}\nЧужой: {PACK}2")], "Ссылка", 1, "ok")
    dump.finish()
    assert steps(dump)[0]["answer"]["messages"][0]["text"] == f"Пак: {PACK}\nЧужой: {HIDDEN}"
    assert f"{RUN}-a {PACK}" in summary(dump) and "example.com" not in summary(dump)


def test_action_and_its_wait_are_one_line(dump: Dump) -> None:
    dump.stage("Сохранение")
    dump.action("upload", text=RUN, files=[Attachment("image/png", 5, f"{RUN}.png")])
    dump.answer([Screen("Куда сохранить документ?", ("Другое",))], "Выбор категории", 1.26, "ok")
    dump.answer([Screen("Готово")], "Карточка", 2, "ok")
    dump.action("click", button="Прислать файл")
    dump.toast("Отправляю…")
    dump.action("send", text="/list")
    first, second, third = steps(dump)
    assert first.pop("time") and first == {
        "stage": "Сохранение",
        "action": {"type": "upload", "text": RUN,
                   "files": [{"name": f"{RUN}.png", "type": "image/png", "size": 5}]},
        "answer": {"messages": [{"text": "Куда сохранить документ?", "buttons": ["Другое"]}]},
        "expected": "Выбор категории", "waited_s": 1.3, "result": "ok",
    }
    assert "action" not in second
    assert third["action"]["button"] == "Прислать файл" and third["answer"] == {"toast": "Отправляю…"}


def test_passed_run(dump: Dump) -> None:
    for title in (RUN, f"{RUN}-img"):
        dump.created(title)
    dump.renamed(RUN, f"{RUN}-new")
    dump.deleted(f"{RUN}-new")
    dump.stage("Сохранение")
    dump.check_by_hand(f"{RUN} лежит в корзине")
    dump.finish()
    text = summary(dump)
    assert text.startswith(f"# {RUN}: PASS\n") and "- Сценарий: f1\n- Бот: files\n- Облако: none\n" in text
    assert "- Сохранение: 0.0 с\n" in text and f"- {RUN} лежит в корзине\n" in text
    assert f"## Удалено\n\n- {RUN}-new\n" in text and f"## Создано и не удалено\n\n- {RUN}-img\n" in text


def test_failed_run_keeps_the_first_reason(dump: Dump) -> None:
    dump.stage("Подготовка")
    dump.stage("Удаление")
    dump.action("click", button="Да, удалить")
    dump.finish("Нет ответа.")
    dump.finish("Не закрылась сессия.")
    last = steps(dump)[-1]
    assert len(steps(dump)) == 1 and last["action"]["button"] == "Да, удалить"
    assert (last["result"], last["reason"], last["stage"]) == ("fail", "Нет ответа.", "Удаление")
    assert "FAIL" in summary(dump) and "- Этап сбоя: Удаление\n- Причина: Нет ответа.\n" in summary(dump)


def test_failure_after_a_pass_is_still_a_failure(dump: Dump) -> None:
    dump.finish()
    dump.finish("Не закрылась сессия.")
    assert "FAIL" in summary(dump)


def test_only_the_owner_can_read_the_dump(dump: Dump) -> None:
    dump.action("send", text="/list")
    dump.finish()
    modes = {path.name: stat.S_IMODE(path.stat().st_mode) for path in (dump.path, *dump.path.iterdir())}
    assert modes == {RUN: 0o700, "steps.jsonl": 0o600, "summary.md": 0o600}

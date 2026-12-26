"""Dump of one run for the owner: every step and a summary, without anybody's private data."""

from collections.abc import Callable, Iterable, Sequence
from dataclasses import dataclass
from datetime import datetime
import json
import os
from pathlib import Path
import re
import time
from typing import IO, Any


HIDDEN = "<скрыто>"
FOREIGN = "<чужой документ>"

OWN_TITLE = re.compile(r"e2e-[a-z0-9-]+(?: \(\d+\))?(?:\.[a-z0-9]{2,5})?")
# How Most Stickers ends pack titles without Pro; a long title on a button is cut.
BOT_SUFFIX = re.compile(r" @\w*(?:bot|…)$", re.IGNORECASE)
PACK_LINK = re.compile(r"https://t\.me/add(?:stickers|emoji)/\w+")
# «⚠ title» in lists, «31.12.2030 · title» among the reminders, «📦 title» among the packs.
TITLE_BUTTON = re.compile(r"(?:[^\w\s]+ )*(?:\d\d\.\d\d\.\d{4} · )?(.*)", re.DOTALL)
# A title stands under the icon of its category or of a new file; so do headings, see BotWords.titles.
CARD_LINE = re.compile(r"(\s*[🪪📄🛡🏠🧾🚗🩺✈🎓💼📁📥🖼] )(.+)")
LIST_LINE = re.compile(r"(\s*• )(.+)")
# The name of a copy is a title too, and it has no quotes around it: in the question about a deletion and on
# a line of its own on the screen «Копия в облаке».
FILE_LINE = re.compile(r"(\s*Файл )(.+)( в папке «.*)")
FILE_NAME = re.compile(r"(?m)^(Имя файла\n)(.+)$")
# The first alternative keeps run names: their hex part may look like a long number.
SENSITIVE = re.compile(
    r"(?P<run>e2e-[fs]\d-[0-9a-f]{8})"
    r"|[a-z][a-z0-9+.-]*://\S+|\bwww\.\S+|\b(?:[\w-]+\.)+(?:[^\W\d_]{2,}/\S*|(?:com|ru|me|org|net|app|dev|io)\b)"
    r"|[\w.+-]+@[\w-]+(?:\.[\w-]+)+"
    r"|@(?!(?:stickers|\w*bot)\b)\w+"
    r"|\+?\d[\d ()-]{7,}\d|\d{7,}",
    re.IGNORECASE)


@dataclass(frozen=True)
class BotWords:
    """The bot's own words; anything else in their place may be somebody's title.

    Numbers are written as N (see numberless), U+FE0F is left out.

    Attributes:
        titles: Words that may stand where a title stands: categories, headings, default pack titles.
        labels: Buttons of the bot.
        clickable: The part of labels that scenarios press.
        captions: How the bot's own captions start; other captions are read as «title · category».
        lists_titles: The bot writes bare titles after «• », so any other line there is hidden.
        list_lines: What else this bot writes there: counters.
        between_titles: What may stand between two «titles» in one text.
        signs_titles: The bot may add its own name to the end of a title.
    """

    titles: frozenset[str]
    labels: frozenset[str]
    clickable: frozenset[str]
    captions: tuple[str, ...] = ()
    lists_titles: bool = False
    list_lines: frozenset[str] = frozenset()
    between_titles: frozenset[str] = frozenset()
    signs_titles: bool = False

    def unsigned(self, title: str) -> str:
        """The title without the name of the bot, if this bot adds it."""
        return BOT_SUFFIX.sub("", title) if self.signs_titles else title


@dataclass(frozen=True)
class Attachment:
    type: str
    size: int
    name: str = ""


@dataclass(frozen=True)
class Screen:
    """What the user sees in one message, or in the list of inline results."""

    text: str = ""
    buttons: tuple[str, ...] = ()
    attachment: Attachment | None = None
    results: tuple[str, ...] = ()


def numberless(text: str) -> str:
    """Turns «Работа (12)» into «Работа (N)», so that labels with numbers fit into plain sets."""
    return re.sub(r"\d+", "N", text)


def button_title(label: str) -> str:
    """The title on the button of a document or a pack, without icons and a date."""
    match = TITLE_BUTTON.fullmatch(label)
    return match[1] if match else label


class Redactor:
    """Fail-closed: a title that is neither the project's own nor the bot's word is hidden."""

    def __init__(self, words: BotWords) -> None:
        self.words = words
        self.links: set[str] = set()
        self._secrets: list[str] = []

    def hide(self, values: Iterable[object]) -> None:
        self._secrets += [str(value) for value in values if value]
        # A secret may be a part of a longer one.
        self._secrets.sort(key=len, reverse=True)

    def scrub(self, text: str) -> str:
        """Hides secrets, links, contacts and long numbers in a text without titles."""
        for secret in self._secrets:
            text = re.sub(re.escape(secret), HIDDEN, text, flags=re.IGNORECASE)
        return SENSITIVE.sub(lambda m: m[0] if m["run"] or m[0] in self.links else HIDDEN, text)

    def title(self, title: str) -> str:
        return self.scrub(title) if self._known(title) else FOREIGN

    def button(self, label: str) -> str:
        own = numberless(label) in self.words.labels or not re.search(r"\w", label)
        return self.scrub(label) if own or self._known(button_title(label)) else FOREIGN

    def text(self, text: str) -> str:
        named = FILE_NAME.sub(lambda m: m[1] + self.title(m[2]), text)
        return self._by_lines(named, self._line)

    def caption(self, text: str) -> str:
        return self._by_lines(text, self._caption_line)

    def screen(self, screen: Screen) -> dict[str, Any]:
        text = self.caption(screen.text) if screen.attachment else self.text(screen.text)
        shown = {
            "text": text,
            "buttons": [self.button(label) for label in screen.buttons],
            "attachment": self.attachment(screen.attachment) if screen.attachment else None,
            "results": [self.title(title) for title in screen.results],
        }
        return {key: value for key, value in shown.items() if value}

    def attachment(self, file: Attachment) -> dict[str, Any]:
        name = {"name": self.title(file.name)} if file.name else {}
        return {**name, "type": self.scrub(file.type), "size": file.size}

    def _known(self, title: str) -> bool:
        bare = self.words.unsigned(title)
        return bool(OWN_TITLE.fullmatch(bare)) or numberless(bare) in self.words.titles or bare in self.words.labels

    def _by_lines(self, text: str, read: Callable[[str], str]) -> str:
        # Not splitlines(): it also splits at control characters, which may be a part of a title.
        return self.scrub(self._quotes("\n".join(read(line) for line in text.split("\n"))))

    def _line(self, line: str) -> str:
        if card := CARD_LINE.fullmatch(line):
            return card[1] + self.title(card[2])
        if self.words.lists_titles and (listed := LIST_LINE.fullmatch(line)):
            return line if numberless(listed[2]) in self.words.list_lines else listed[1] + self.title(listed[2])
        if file := FILE_LINE.fullmatch(line):
            return file[1] + self.title(file[2]) + file[3]
        return line

    def _caption_line(self, line: str) -> str:
        if not line or line.startswith(self.words.captions):
            return self._line(line)
        title, dot, category = line.rpartition(" · ")
        return f"{self.title(title)}{dot}{self.title(category)}" if dot else self.title(line)

    def _quotes(self, text: str) -> str:
        """Hides everything between the first « and the last », unless all of it is known.

        A title may have quotes and line breaks of its own, so there is no telling where it ends. Hence known
        titles stay only if nothing but the bot's own words stands between them.
        """
        quotes = list(re.finditer("[«»]", text))
        if not quotes:
            return text
        # If the outer quote is not there, the title may have begun or ended anywhere.
        start = quotes[0].end() if quotes[0][0] == "«" else 0
        end = quotes[-1].start() if quotes[-1][0] == "»" else len(text)
        parts = re.split("[«»]", text[start:end])
        known = (all(self._known(title) for title in parts[::2])
                 and all(numberless(words) in self.words.between_titles for words in parts[1::2]))
        return text if known else text[:start] + FOREIGN + text[end:]


class Dump:
    """Writes steps.jsonl as the run goes and summary.md at its end; both are readable by the owner only."""

    def __init__(self, runs: Path, run_name: str, bot: str, cloud: str, words: BotWords) -> None:
        self.path = runs / run_name
        self.path.mkdir(mode=0o700)
        self.run_name = run_name
        self.words = words
        self.finished = False
        self.failure = ""
        self._about = {"Бот": bot, "Облако": cloud}
        self._redactor = Redactor(words)
        self._stages: list[tuple[str, float]] = []
        self._pending: dict[str, Any] = {}
        self._created: dict[str, str] = {}
        self._deleted: dict[str, str] = {}
        self._to_check: list[str] = []

    def hide(self, *values: object) -> None:
        """Adds secrets as soon as they are known."""
        self._redactor.hide(values)

    def stage(self, name: str) -> None:
        """Starts a stage: the summary shows how long each took and which one failed."""
        self._flush()
        self._stages.append((name, time.monotonic()))

    def action(self, kind: str, *, text: str = "", button: str = "", files: Sequence[Attachment] = ()) -> None:
        """Remembers what the scenario does; the line is written together with the answer."""
        self._flush()
        action: dict[str, Any] = {"type": kind}
        if text:
            action["text"] = self._redactor.scrub(text)
        if button:
            action["button"] = self._redactor.button(button)
        if files:
            action["files"] = [self._redactor.attachment(file) for file in files]
        self._pending = {"time": now(), "action": action}

    def toast(self, text: str) -> None:
        """Adds the pop-up that answered the last click."""
        self._pending["answer"] = {"toast": self._redactor.text(text)}

    def late_toast(self) -> None:
        """Notes that the bot was late to answer the last click; the next screens show whether it worked."""
        self._pending["answer"] = {"toast_late": True}

    def flood_wait(self, seconds: int) -> None:
        """Notes that Telegram, not the bot, held the current step up."""
        self._pending["flood_wait_s"] = self._pending.get("flood_wait_s", 0) + seconds

    def answer(self, screens: Iterable[Screen], expected: str, waited: float, result: str) -> None:
        """Writes the line of a wait: what was expected and what the bot showed."""
        shown = [self._redactor.screen(screen) for screen in screens]
        answer = {**self._pending.pop("answer", {}), "messages": shown}
        self._write(answer=answer, expected=self._redactor.scrub(expected), waited_s=round(waited, 1), result=result)

    def created(self, title: str, link: str = "") -> None:
        """Notes what the run made. The link of an own pack is needed for @Stickers, so it is shown."""
        if PACK_LINK.fullmatch(link):
            self._redactor.links.add(link)
        self._created[title] = link

    def renamed(self, old: str, new: str) -> None:
        self._created[new] = self._created.pop(old, "")

    def deleted(self, title: str) -> None:
        self._deleted[title] = self._created.pop(title, "")

    def check_by_hand(self, what: str) -> None:
        """Adds what only the owner can see: files in the cloud, packs in Telegram."""
        self._to_check.append(what)

    def finish(self, failure: str = "") -> None:
        """Ends the run. May be called again: closing the session can fail after a PASS; the first failure stays."""
        if self.failure:
            return
        if failure:
            self.failure = self._redactor.scrub(failure)
            self._write(result="fail", reason=self.failure)
        self._flush()
        self.finished = True
        with private_open(self.path / "summary.md", "w") as stream:
            stream.write(self._summary())

    def _flush(self) -> None:
        if self._pending:
            self._write(result="ok")

    def _write(self, **fields: Any) -> None:
        action, self._pending = self._pending, {}
        line = {"time": now(), "stage": self._stages[-1][0] if self._stages else "", **action, **fields}
        with private_open(self.path / "steps.jsonl", "a") as stream:
            stream.write(json.dumps(line, ensure_ascii=False) + "\n")

    def _summary(self) -> str:
        about = {"Сценарий": self.run_name.split("-")[1], **self._about}
        if self.failure:
            about |= {"Этап сбоя": self._stages[-1][0] if self._stages else "—", "Причина": self.failure}
        ends = [started for _, started in self._stages[1:]] + [time.monotonic()]
        stages = [f"{name}: {end - started:.1f} с" for (name, started), end in zip(self._stages, ends)]
        sections = {
            "Этапы": stages,
            "Проверь вручную": [self._redactor.scrub(what) for what in self._to_check],
            "Удалено": self._titles(self._deleted),
            "Создано и не удалено": self._titles(self._created),
        }
        lines = [f"# {self.run_name}: {'FAIL' if self.failure else 'PASS'}", ""]
        lines += [f"- {key}: {value}" for key, value in about.items()]
        for heading, items in sections.items():
            lines += ["", f"## {heading}", "", *(f"- {item}" for item in items or ["—"])]
        return "\n".join(lines) + "\n"

    def _titles(self, titles: dict[str, str]) -> list[str]:
        return [f"{self._redactor.title(title)} {self._redactor.scrub(link)}".rstrip()
                for title, link in titles.items()]


def now() -> str:
    return datetime.now().astimezone().isoformat(timespec="seconds")


def private_open(path: Path, mode: str) -> IO[str]:
    """Opens a file that only the owner can read, whatever the umask is."""
    return open(path, mode, encoding="utf-8", opener=lambda name, flags: os.open(name, flags | os.O_NOFOLLOW, 0o600))

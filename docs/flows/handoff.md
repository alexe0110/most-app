# Переходы между ботами

Как Most Files и Most Tools ведут пользователя друг к другу и почему файл между ними несёт он сам.
Читать перед новой ссылкой между ботами, новым payload `/start` и правкой экранов перехода.

Что видит пользователь — [Most Files](../products/most-files/converter.md#most-tools), [Most Tools](../products/most-tools.md#сохранить-в-most-files). Что попадает в ссылку — [security.md](../security.md#ссылки-между-ботами). Включение и откат — [operations.md](../operations.md#ссылки-между-most-files-и-most-tools).

```mermaid
sequenceDiagram
    actor U as Пользователь
    participant F as Most Files
    participant T as Most Tools
    U->>F: «Обработать в Most Tools» (/convert или справка о PDF)
    F->>F: событие tools_offer
    F-->>U: объяснение и ссылки по задачам
    U->>T: /start files_photo, files_pdf или files_meta
    T-->>U: приветствие под задачу
    U->>T: присылает или пересылает файл
    T-->>U: результат, под ним «Сохранить в Most Files»
    U->>T: «Сохранить в Most Files»
    T-->>U: объяснение и ссылка
    U->>F: /start tools_save
    F-->>U: как прислать результат
    U->>F: пересылает результат, выбирает категорию
```

## Правила

- **Файл несёт пользователь.** `file_id` действителен только у того бота, который его получил, поэтому передать его ссылкой нельзя. Второй раз бот ничего не загружает и сам другому боту не пишет. Пересланный файл для получателя новый: свои `file_id` и `file_unique_id`, обычный [приём](files-saving.md#сохранение-и-выгрузка).
- **Открытая ссылка — не передача.** Ни один бот не узнаёт, что было дальше, и не говорит, что файл передан.
- **Кнопка сначала спрашивает своего бота** и только потом даёт ссылку: о нажатии на ссылку Telegram не сообщает.
- **Payload — из списка** `internal/platform/handoff`, один на обоих ботов. Незнакомый, длинный или испорченный — обычный `/start`; в лог Most Tools он не попадает.

| Payload | Откуда → куда | Что делает получатель |
|---|---|---|
| `files_photo`, `files_pdf`, `files_meta` | Most Files → Most Tools | [приветствие под задачу](../products/most-tools.md#команды-и-прочее) и пометка в памяти, откуда пришёл |
| `tools_save` | Most Tools → Most Files | [инструкция](../products/most-files.md); закрывает диалог конвертера, иначе присланный файл достался бы ему, а не документам. Новому пользователю записывается [источник](../metrics.md#атрибуция) |

- **Адрес другого бота — только из переменной** своего окружения. Пусто — перехода нет; `/start` с payload при этом работает.

## Если процесс упал

- **Most Files** между показом экрана и записью `tools_offer`: пользователь экран видит, событие потеряно. Другой записи нет.
- **Most Tools** помнит в памяти только, что пользователь пришёл из Most Files, — для [одного слова в логе](../metrics.md#лог-most-tools). Кнопка «Сохранить в Most Files» [памяти не требует](../products/most-tools.md#сохранить-в-most-files).

## Где в коде

| Что | Код |
|---|---|
| Payload и сборка ссылки | `internal/platform/handoff` |
| Проверка имени другого бота | `internal/platform/config/other_bot.go` |
| Предложение в Most Files, `/start tools_save` | `internal/docsbot/telegram/docs_tools.go`, `docs_start.go` |
| `/start` со ссылкой, «Сохранить в Most Files», пометка о приходе | `internal/toolsbot/telegram/handoff.go`, клавиатура — `buttons.go` (`resultKeyboard`) |

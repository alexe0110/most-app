# Фоновые потоки

Что происходит после ответа пользователю: выгрузка документа, синхронизация, корзина, подметальщик, OAuth, отключение облака, напоминания о сроке, очередь задач, обратная связь. Отдельно — общий протокол платежей Stars и наборы Most Stickers.
Читать перед изменением воркеров `docsbot/jobs`, портов `Uploads`/`Syncs`, запросов статусов или OAuth. Статусы — в [model.md](../model.md), устройство процесса — в [architecture.md](../architecture.md).

```mermaid
flowchart LR
    H["хендлер Telegram"]
    TX["транзакция Postgres: строка + задача"]
    Q["очередь drive_upload"]
    W["воркер: upload, sync, trash"]
    C["облако"]
    N["Notifier: сообщение пользователю"]
    SW["sweep_uploads"]
    H --> TX --> Q --> W --> C
    W --> N
    SW -->|"зависшие"| Q
```

## Какой файл открыть

| Задача | Файл |
|---|---|
| Приём файла, дубликат, лимиты, автоназвание, загрузка в облако, «Повторить загрузку» | [files-saving.md](files-saving.md#сохранение-и-выгрузка) |
| Сборка PDF из альбома, черновик действий с PDF | [files-saving.md](files-saving.md#pdf-из-альбома) |
| Новое название, категория или содержимое не дошли до облака (`storage_sync`) | [files-sync.md](files-sync.md#синхронизация) |
| Удаление документа, файл в корзине облака (`storage_trash`) | [files-sync.md](files-sync.md#корзина) |
| Копия на Яндекс Диске: создание, проверка, ручной разбор | [files-sync.md](files-sync.md#проверка-копии-на-яндекс-диске) |
| Зависшие загрузки и задачи очистки (`sweep_uploads`, `purge_*`) | [files-sync.md](files-sync.md#подметальщик-и-очистки) |
| Подключение облака, ссылка на согласие, callback | [files-cloud.md](files-cloud.md#подключение-облака-oauth) |
| Другой или неизвестный аккаунт облака, поколение подключения | [files-cloud.md](files-cloud.md#аккаунт-облака) |
| Переподключение облака, когда есть старые копии | [files-cloud.md](files-cloud.md#старые-копии-после-переподключения) |
| Блокировка документа, неизвестный исход облачной операции | [files-cloud.md](files-cloud.md#владение-облачной-операцией) |
| Отключение облака, удаление данных пользователя | [files-deletion.md](files-deletion.md#отключение-и-удаление-данных) |
| Напоминание о сроке (`expiry_reminder`) | [files-reminders.md](files-reminders.md#напоминания-о-сроке) |
| Пак Most Stickers: создать, добавить, удалить, переименовать, обложка | [stickers-packs.md](stickers-packs.md#стикеры-telegram-и-база) |
| Превью стикера, черновик картинки | [stickers-packs.md](stickers-packs.md#превью-стикера) |
| Несколько картинок сразу в Most Stickers | [stickers-packs.md](stickers-packs.md#альбом) |
| Превью мозаики, другая сетка, «Сделать мозаику» | [stickers-mosaic.md](stickers-mosaic.md#мозаика) |
| Чем платят за мозаику | [stickers-mosaic.md](stickers-mosaic.md#чем-платим) |
| Мозаика после сбоя | [stickers-mosaic.md](stickers-mosaic.md#восстановление) |
| Счёт, проверка до списания, запись платежа и выдача | [stars.md](stars.md#платежи-stars-общий-протокол) |
| Платёж Stars пришёл повторно | [stars.md](stars.md#повторная-доставка-платежа) |
| Пропущенный платёж, сверка с историей Stars | [stars.md](stars.md#сверка-с-историей-stars) |
| Возврат звёзд | [stars.md](stars.md#возврат) |
| Подписки Stars | [stars.md](stars.md#подписки) |
| Очереди, приоритет, число воркеров, повторы задач | [queue.md](queue.md#очередь) |
| `/feedback`, `/paysupport`, ответ команды | [feedback.md](feedback.md#обратная-связь) |
| Ссылки между Most Files и Most Tools | [handoff.md](handoff.md#правила) |

## Общие правила

| Правило | Где описано |
|---|---|
| Строка и задача — одна транзакция | [architecture.md](../architecture.md#инварианты) |
| Порядок блокировок в базе | [Most Files](files-saving.md#порядок-блокировок), [Most Stickers](stickers-mosaic.md#чем-платим) |
| Блокировка документа на время облачной операции | [files-cloud.md](files-cloud.md#владение-облачной-операцией) |
| Постановка, приоритет и повтор задач | [queue.md](queue.md#очередь) |
| Лимит обработки файлов | [architecture.md](../architecture.md#обработка-файлов) |
| Состояние в памяти и рестарт | [architecture.md](../architecture.md#состояние-в-памяти) |
| Сроки хранения и очистка | [model.md](../model.md#хранение-и-очистка) |

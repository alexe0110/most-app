# Обратная связь

Как обращение пользователя попадает в чат команды и как ответ возвращается к нему в обоих ботах.
Читать перед изменением `platform/feedback`, `/feedback` или `/paysupport`.

См. также: [экраны Most Files](../products/most-files/data.md#обратная-связь), [поддержка Most Stickers](../products/most-stickers.md#поддержка), [приватность](../security.md#обратная-связь).

```mermaid
sequenceDiagram
    participant U as Пользователь
    participant T as telegram + feedback.Desk
    participant FC as Чат обратной связи
    participant DB as Postgres
    U->>T: /feedback или кнопка, затем сообщение
    T->>DB: Store.CountSince: лимит обращений
    T->>FC: шапка + копия сообщения
    T->>DB: Store.Record: id сообщений → пользователь
    FC->>T: реплай команды
    T->>DB: Store.Author
    T->>U: «Ответ от команды Most:» + копия
    T->>FC: «Доставлено» или причина
```

Текст и файлы не проходят через базу: бот копирует сообщения (`copyMessage`, альбом — `copyMessages`). Альбом — одно обращение.

**Если процесс упал после копирования, до `Store.Record`:** команда видит сообщение, но ответ на него не найдёт пользователя (`textFeedbackNotFound`).

У Most Stickers свои связи (`stickers.feedback_messages`) и своя очистка: `Store.Record` одной транзакцией пишет связи обращения и удаляет связи старше срока хранения ([model.md](../model.md#хранение-и-очистка)); упавшая запись не удаляет ничего. `/paysupport` идёт тем же потоком, источник — `payment` ([продукт](../products/most-stickers.md#поддержка)).

## Где в коде

- Обратная связь: `platform/feedback` (`Desk`: режим, альбом, лимит, шапка, доставка, ответы команды); Most Files — `telegram/feedback.go` (команда и кнопки, источники, тексты, `Store` поверх `docsbot/service_feedback.go`); Most Stickers — `stickerbot/telegram/feedback.go`, `paysupport.go` (выбор платежа), `Store` поверх `stickerbot/service_support.go`.

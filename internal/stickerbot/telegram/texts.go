package telegram

// User-facing texts of Most Stickers. Russian, in the voice of docs/texts.md:
// «ты», the bot speaks in the first person, male; every error says what to do.
// Plain text only (no HTML): pack titles are typed by users.

// Commands menu.
const (
	cmdDescStart    = "Начать"
	cmdDescPacks    = "Мои паки"
	cmdDescNewPack  = "Новый пак"
	cmdDescPro      = "Most Stickers Pro"
	cmdDescHelp     = "Что я умею"
	cmdDescFeedback = "Написать разработчикам"
	cmdDescSupport  = "Помощь с оплатой"
	cmdDescTerms    = "Условия"
)

// Pack titles the bot gives by default (stickerbot.Titles).
const (
	TitleStickers = "Мои стикеры"
	TitleMosaic   = "Мозаика"
)

const (
	textStart = "Привет! Я Most Stickers — делаю стикеры из картинок.\n\n" +
		"Пришли фото или картинку — сделаю стикер, покажу его и спрошу, добавить ли в пак. " +
		"Подпиши фото эмодзи, например 😎, — и добавлю сразу.\n\n" +
		"А ещё режу картинку на эмодзи-мозаику: добавь набор — и картинка соберётся из эмодзи прямо в сообщении."
	textHelp = "Что я умею:\n" +
		"• Стикер из картинки — пришли фото, PNG, JPG или WEBP. Можно альбомом: эмодзи будет один на всех.\n" +
		"• Чужой стикер — в твой пак: перешли его мне.\n" +
		"• 🧩 Мозаика — картинка из кастомных эмодзи (их видят все, отправлять можно с Telegram Premium).\n" +
		"• /packs — твои паки: открыть, выбрать текущий, переименовать, сменить обложку, удалить.\n" +
		"• /newpack — начать новый пак со своим названием.\n" +
		"• /pro — мозаики без ограничений.\n\n" +
		"Паки живут в Telegram и принадлежат тебе: их можно править в @Stickers.\n\n" +
		"Удалить свои данные у меня — кнопка ниже."

	textNotImage   = "Пришли картинку: фото, PNG, JPG или WEBP."
	textAnimated   = "Пока делаю только обычные стикеры, без анимации и видео."
	textAskEmoji   = "Какой эмодзи у стикера? Выбери или пришли свой."
	textNotEmoji   = "Это не эмодзи. Пришли эмодзи, например 😎, или выбери кнопкой."
	textNoDraft    = "Пришли картинку — сделаю из неё стикер."
	textActionGone = "Это действие уже недоступно."
	textDraftGone  = "Эта картинка устарела — пришли её ещё раз."
	textWorking    = "⏳ Делаю стикер…"

	textPreviewWorking = "⏳ Готовлю превью…"
	textPreview        = "Добавить этот стикер в пак?\nЭмодзи: %s"                                // emoji
	textPreviewWhite   = "\n\nПрозрачные места здесь белые, в стикере они останутся прозрачными." // only if it has any
	textPreviewRefused = "⚠️ Telegram не принял превью. В пак я ничего не добавил: можно повторить или добавить стикер без превью.\nЭмодзи: %s"
	textPreviewUnsure  = "⚠️ Telegram не дал ясного ответа, и я не знаю, дошло ли превью. В пак я ничего не добавил: можно повторить или добавить стикер без превью.\nЭмодзи: %s"
	textImageCancel    = "Хорошо, стикер не добавляю."

	textAdded       = "✅ Добавил в пак «%s» (%d из %d)."                                  // title, count, max
	textAddedNew    = "✅ Создал пак «%s» и добавил стикер. Открой пак и добавь его себе." // title
	textForeign     = "Добавить этот стикер в твой пак?"
	textOwn         = "Этот стикер из твоего пака «%s»."                  // title
	textDeleted     = "🗑 Удалил стикер из пака «%s»."                     // title
	textDeletedLast = "🗑 Удалил последний стикер — пака «%s» больше нет." // title
	textStickerGone = "Этого стикера уже нет в паке."
	textCopies      = "В паке несколько таких стикеров, и я не знаю, какой из них добавил. Ничего не удалил — открой пак и проверь."

	// textDeleteUnconfirmed is for one of several same stickers: deleting again could take a second one.
	textDeleteUnconfirmed = "⚠️ Telegram не дал ясного ответа, и я не знаю, удалился ли стикер. Таких в паке было несколько: открой пак и посмотри, сколько осталось, прежде чем удалять ещё раз."

	textMosaicPreviewWork = "⏳ Готовлю превью мозаики…"
	// The preview: the question, then what applies of the rest, then textMosaicPremium.
	textMosaicPreview = "Сделать мозаику %s из %d эмодзи?" // grid, tiles
	textMosaicLines   = "\nЛинии — только на превью, в самих эмодзи их нет."
	textMosaicCrop    = "\n\nКартинка не помещается в эту сетку целиком: по краям пропадёт около %d\u00a0%%." // percent
	textMosaicPremium = "\n\nОтправлять такие эмодзи можно только с Telegram Premium. Это подписка самого Telegram, Most Stickers Pro её не заменяет."
	// textMosaicRefused and textMosaicUnsure come before the text of the preview.
	textMosaicRefused = "⚠️ Telegram не принял превью. Мозаику я ещё не делал: можно повторить или сделать её без превью.\n\n"
	textMosaicUnsure  = "⚠️ Telegram не дал ясного ответа, и я не знаю, дошло ли превью. Мозаику я ещё не делал: можно повторить или сделать её без превью.\n\n"
	textMosaicLeft    = "\n\nБесплатных мозаик осталось: %d из %d за 30 дней."                    // left, total
	textMosaicLimit   = "Бесплатные мозаики закончились: %d за 30 дней. С Pro — без ограничений." // total
	textMosaicWork    = "⏳ Режу картинку на %d эмодзи…"                                           // tiles
	textMosaicDone    = "✅ Мозаика %s готова. Открой пак и добавь его себе."                      // grid
	// textMosaicByHand follows textMosaicDone unless the assembled mosaic came as a message.
	textMosaicByHand = "\n\nЧтобы собрать картинку, отправь эмодзи из пака одним сообщением, по порядку. " +
		"Рядов: %d, эмодзи в каждом: %d, новый ряд — с новой строки. Нужен Telegram Premium." // rows, columns
	// textMosaicPending: the bot settles it by itself and answers with
	// textMosaicRecovered or textMosaicNotMade. It promises no message: none comes
	// if the pack was stored and only the answer was lost, or if the message does
	// not get through. Hence /packs.
	textMosaicPending = "⏳ Не получил ясного ответа и пока не знаю, создалась ли мозаика. " +
		"Обычно проверяю сам и пишу в течение получаса. Не напишу — загляни в /packs: если создалась, будет там. " +
		"Заново пока не делай: дважды за эту мозаику ничего не спишется."
	textMosaicRecovered = "✅ Проверил: мозаика %s создалась. Открой пак и добавь его себе." // grid
	// textMosaicNotMade is about one attempt: the user may have made the same
	// mosaic with another one since.
	textMosaicNotMade = "Проверил одну попытку сделать мозаику %s: пака от неё в Telegram нет, и за неё ничего не списано. " +
		"Если мозаика ещё нужна, пришли картинку ещё раз." // grid
	textMosaicTooThin = "Картинка слишком вытянутая для мозаики. Пришли другую."

	textNoPacks     = "Паков пока нет. Пришли картинку — сделаю первый стикер."
	textNoStickers  = "Стикер-паков пока нет. Пришли картинку — сделаю первый стикер."
	textNoMosaics   = "Мозаик пока нет. Пришли картинку и нажми «🧩 Мозаика из эмодзи»."
	textPacks       = "Твои стикер-паки. Новые стикеры попадают в текущий — он первый в списке и отмечен ✅."
	textPacksNoCur  = "Твои стикер-паки. Текущего нет: следующий стикер начнёт новый пак. Чтобы добавлять в пак из списка, открой его и сделай текущим."
	textMosaics     = "Твои мозаики. Каждая — отдельный набор эмодзи, новые стикеры сюда не попадают."
	textPack        = "📦 «%s»\n%s"              // title, details
	textPackCount   = "Стикеров: %d из %d."     // count, max
	textPackEmoji   = "Мозаика %s, эмодзи: %d." // grid, count
	textPackCur     = "\nТекущий: новые стикеры попадают сюда."
	textPackGone    = "Не нашёл этот пак — возможно, он уже удалён."
	textMadeCur     = "✅ Теперь новые стикеры попадают в «%s»."                                             // title
	textConfirmRm   = "Удалить пак «%s»? Он пропадёт из Telegram у всех, кто его добавил. Это не отменить." // title
	textPackRm      = "🗑 Удалил пак «%s»."                                                                  // title
	textAskTitle    = "Как назвать новый пак? Пришли название — до 64 символов."
	textBadTitle    = "Название должно быть от 1 до 64 символов. Пришли другое."
	textTitleSet    = "Следующий стикер начнёт пак «%s». Пришли картинку." // title
	textTitleCancel = "Хорошо, новый пак не начинаю."

	textAskRename     = "Сейчас пак называется «%s». Пришли новое название — до 64 символов." // title
	textRenamePreview = "Пак будет называться «%s».\n\nСейчас: «%s»."                         // new, old title
	textRenameFree    = "\n\nБез Pro название заканчивается на @%s."                          // bot
	textRenameAgain   = "С тех пор Pro включился или закончился, и название будет другим. Проверь его ещё раз.\n\n"
	textRenameStale   = "Название не сохранил: с тех пор Pro включился или закончился. Начни переименование заново."
	textRenamed       = "✅ Теперь пак называется «%s»." // title
	// The second part is added only when the bot does wait for another title.
	textTitleRejected = "Telegram не принял это название, оно осталось прежним."
	textAnotherTitle  = " Пришли другое."
	textSameTitle     = "Пак уже так называется, менять нечего."

	textCoverSticker = "Пришли сюда стикер из этого пака — предложу сделать его обложкой.\n\n" +
		"Если сбросить обложку, Telegram покажет вместо неё первую картинку пака."
	textCoverRow         = "Какой эмодзи мозаики %s поставить на обложку? Выбери строку: первая — верхняя." // grid
	textCoverCol         = "Строка %d. Выбери столбец: первый — левый."                                     // row
	textCoverWorking     = "⏳ Делаю обложку…"
	textCoverDone        = "✅ Поменял обложку пака «%s»."                                                   // title
	textCoverReset       = "✅ Сбросил обложку пака «%s». Вместо неё Telegram покажет первую картинку пака." // title
	textCoverRejected    = "Telegram не принял обложку, она осталась прежней. Попробуй ещё раз или выбери другую."
	textCoverUnconfirmed = "⚠️ Telegram не дал ясного ответа, и я не знаю, поменялась ли обложка. Повторить можно без опаски."
	textCoverKind        = "У этого пака обложка выбирается иначе. Открой его в /packs и нажми «🖼 Обложка»."
	textSetChanged       = "Набор не совпадает с сеткой мозаики — похоже, его правили. Выбрать эмодзи по месту не выйдет, но обложку можно сбросить."

	textProOn = "⭐ Pro до %s: мозаики без ограничений, новые и переименованные паки — без @%s в названии. " +
		"Остальные названия сами не меняются." // date, bot
	textProOff = "Most Stickers Pro — %d ⭐ на 30 дней:\n" +
		"• мозаики из эмодзи без ограничений (бесплатно — %d за 30 дней);\n" +
		"• новые и переименованные паки — без @%s в названии, остальные названия сами не меняются.\n\n" +
		"Оплата разовая, без автопродления. Обычные стикеры бесплатны всегда." // price, free, bot
	textInvoiceTitle  = "Most Stickers Pro"
	textInvoiceDesc   = "30 дней: мозаики без ограничений, новые и переименованные паки — без @бота в названии. Без автопродления."
	textInvoiceLabel  = "Pro на 30 дней"
	textOrderStale    = "Это предложение устарело. Открой /pro ещё раз."
	textCheckoutBusy  = "Сейчас не могу принять оплату — попробуй через минуту. Звёзды не списаны."
	textPaid          = "⭐ Спасибо! Pro активен до %s." // date
	textPaidFailed    = "Оплата прошла, но я не смог её записать. Включу Pro сам в течение нескольких минут, а если нет — напиши в /paysupport."
	textPaidCase      = "Оплату получил, но включить Pro сам не могу. Напиши в /paysupport — разберусь или верну звёзды."
	textPaidAgain     = "Этот платёж уже учтён."
	textPaidRecovered = "⭐ Нашёл твою оплату — Pro активен до %s." // date
	textTerms         = "Условия Most Stickers:\n" +
		"• Стикеры и паки создаются в Telegram от твоего имени и принадлежат тебе.\n" +
		"• Не присылай картинки, на которые у тебя нет прав, и запрещённое правилами Telegram.\n" +
		"• Pro — разовая покупка на 30 дней за звёзды Telegram, без автопродления.\n" +
		"• Если Pro не заработал, напиши в /paysupport — верну звёзды.\n" +
		"• Возврат звёзд снимает только неиспользованные дни этой покупки; дни других покупок остаются.\n" +
		"• Картинки я не храню: после обработки они остаются только в Telegram.\n" +
		"• Удалить свои данные — кнопка в /help."
	textRefunded          = "Вернул звёзды. Pro плательщика — до %s." // date
	textRefundedOff       = "Вернул звёзды. Pro у плательщика нет."
	textRefundTwice       = "Этот платёж уже возвращён."
	textRefundedStars     = "Вернул звёзды. Платёж не привязан к аккаунту, так что Pro не трогал."
	textRefundNotice      = "Звёзды за Pro вернулись. Pro активен до %s." // date
	textRefundNoticeOff   = "Звёзды за Pro вернулись, Pro выключен."
	textRefundNoticePlain = "Звёзды за Pro вернулись."
	textRefundUnknown     = "Платёж не найден в базе. Если он есть в логе, добавь id плательщика: /refund <charge_id> <tg_user_id>"
	textRefundUsage       = "Формат: /refund <telegram_payment_charge_id> [tg_user_id плательщика, если платежа нет в базе]"

	textWipeAsk = "Удалить твои данные в Most Stickers? Я забуду список твоих паков и настройки, " +
		"добавлять стикеры в старые паки больше не смогу.\n\n" +
		"Сами паки останутся в Telegram — удалить их можно в @Stickers. " +
		"Платежи храню, чтобы можно было вернуть звёзды. Данные в других ботах Most не трогаю."
	textWipePro  = "\n\n⭐ Pro до %s тоже пропадёт." // date
	textWiped    = "🗑 Удалил твои данные. Паки остались в Telegram. Пришли картинку — начну новый пак."
	textWipeKept = "Хорошо, ничего не удаляю."

	textFileTooLarge = "Файл больше 20 МБ — Telegram не даёт ботам скачивать такие. Пришли картинку поменьше."
	textBadImage     = "Не смог прочитать картинку. Пришли JPG, PNG или WEBP — фото тоже подойдёт."
	textHugeImage    = "Картинка слишком большая. Пришли поменьше — до 25 мегапикселей."
	textBadEmojiTg   = "Telegram не принял этот эмодзи. Выбери другой."
	textRateLimited  = "Telegram просит подождать %d с. Попробуй чуть позже." // seconds
	textFailed       = "Что-то пошло не так. Попробуй ещё раз чуть позже."
	textUnconfirmed  = "⚠️ Telegram не дал ясного ответа, и я не знаю, добавился ли стикер. Открой пак через /packs и посмотри последний стикер, прежде чем отправлять снова."
	// textSetUnconfirmed covers a set Telegram did not confirm and a pack the
	// database did not confirm, so it names neither.
	textSetUnconfirmed = "⚠️ Не получил ясного ответа и не знаю, создался ли пак. Загляни в /packs, стикер-паки и мозаики там в разных списках: если его нет, пришли картинку ещё раз. Если что-то не так — напиши в /feedback."

	// textGroupNotice is sent once to a group the bot was added to, right before it leaves.
	textGroupNotice = "Я работаю только в личных сообщениях: паки создаются от имени того, кто пишет. Напиши мне в личку."
)

// Albums: several images with one emoji.
const (
	textAlbumAsk    = "%d %s. Какой эмодзи у стикеров? Выбери или пришли свой — поставлю его всем." // number, noun
	textAlbumGone   = "Этот альбом устарел — пришли его ещё раз."
	textAlbumCancel = "Хорошо, стикеры не добавляю."
	// textAlbumCancelRest is for an album that was added in part before.
	textAlbumCancelRest = "Хорошо, остальные не добавляю."
	textAlbumLate       = "Часть альбома дошла до меня слишком поздно, и я её не взял. Пришли эти картинки отдельно."
	textSkipForeign     = "Не картинки пропустил: %d."
	textSkipHeavy       = "Файлы больше 20 МБ не взял: %d — Telegram не даёт ботам скачивать такие."
	textSkipExtra       = "За раз беру не больше %d картинок и %d МБ. Не взял: %d — пришли их отдельно." // images, MB, number

	textBatchWait     = "⏳ Сначала закончу другой альбом, потом возьмусь за этот."
	textBatchWork     = "⏳ Добавляю стикеры: %d из %d…"
	textAlbumBusy     = "Сейчас добавляю твой альбом. Повтори, когда закончу, или останови его."
	textBatchStopping = "Останавливаюсь — новые картинки не начинаю"

	// The result: what was added and where, then a line for each reason why the rest was not.
	textBatchAll  = "✅ Добавил %d %s"  // number, noun; a pack or a list of packs follows
	textBatchPart = "Добавил %d из %d" // the same follows
	textBatchSure = "Точно добавил %d из %d"
	textBatchNone = "Не добавил ни одной картинки."
	// textBatchRest comes first when the numbers are only about the images an
	// earlier try left; textBatchNoneRest is textBatchNone then.
	textBatchRest       = "Оставшиеся картинки: %d."
	textBatchNoneRest   = "На этот раз не добавил ни одной."
	textBatchInPack     = " в пак «%s»."                              // title
	textBatchInPackGone = " в пак «%s», но этот пак уже удалён."      // the same
	textBatchPack       = "• «%s» — %d"                               // title, number
	textBatchPackGone   = "• «%s» — %d, но этот пак уже удалён"       // the same
	textBatchNew        = "Пак «%s» новый: открой его и добавь себе." // title
	textFailRead        = "• Не смог прочитать: %d. Нужны JPG, PNG или WEBP."
	textFailHuge        = "• Больше 25 мегапикселей: %d."
	textFailHeavy       = "• Больше 20 МБ: %d."
	textFailOther       = "• Не добавил из-за сбоя: %d."
	textBatchLeft       = "• Не дошла очередь: %d." // number; the reason follows
	textBatchUnsure     = "⚠️ Про одну картинку Telegram не дал ясного ответа: она могла добавиться. " +
		"Открой пак через /packs и посмотри последние стикеры, прежде чем продолжать."
	textBatchUnsureSet = "⚠️ Про одну картинку я не получил ясного ответа и не знаю, создался ли для неё пак. " +
		"Загляни в /packs: если его там нет, пришли её ещё раз."
	// textBatchResend follows textBatchUnsureSet: there is no «Повторить» then.
	textBatchResend = "Точно не добавил: %d %s. Сначала загляни в /packs, потом пришли ещё раз." // number, noun
	textBatchRetry  = "«Повторить» попробует ещё раз: %d %s."                                    // number, noun
	textBatchUnsaid = " Той, про которую нет ответа, там нет."

	textHaltStopped = "Ты остановил добавление."
	textHaltTime    = "Вышло время на обработку."
	textHaltQueue   = "Другие твои альбомы ещё в работе."
	textHaltBroken  = "Остановился из-за сбоя."
	textHaltEmoji   = "Telegram не принял этот эмодзи."
)

// Nouns after a number, by plural: 1, 2, 5.
const (
	imageOne, imageFew, imageMany       = "картинка", "картинки", "картинок"
	addedOne, addedFew, addedMany       = "стикер", "стикера", "стикеров"
	retriedOne, retriedFew, retriedMany = "картинку", "картинки", "картинок"
)

// Support: /feedback and /paysupport (platform/feedback). The fallback contact
// (Deps.Support) is shown only where a request did not reach the team.
const (
	textFeedbackPrompt   = "Напиши сообщение команде — можно приложить скриншот или файл."
	textFeedbackSent     = "Спасибо, передал команде. Ответ придёт в этот чат."
	textFeedbackCanceled = "Хорошо, ничего не отправил."
	// textFeedbackUnavailable and textFeedbackFailed end with the fallback contact.
	textFeedbackUnavailable = "Написать команде из бота сейчас нельзя.\nПоддержка: %s"
	textFeedbackFailed      = "Не смог передать сообщение. Попробуй ещё раз через минуту.\nПоддержка: %s"
	textFeedbackUnsupported = "Принимаю текст, фото и файлы. Стикер, видео или голосовое опиши словами или пришли скриншот."
	textFeedbackLimit       = "За последний час уже много обращений. Подожди немного и напиши снова."
	// textFeedbackAnswer comes before the team's reply, which is copied right after it.
	textFeedbackAnswer = "Ответ от команды Most:"

	textPayPrompt = "Опиши, что случилось с оплатой и когда: например, звёзды списались, а Pro не включился. Можно приложить скриншот."
	textPayPick   = "О каком платеже пишешь? Команда увидит его сумму, дату и статус."
	textPayPicked = "Платёж: %s" // receipt label
	textPayStale  = "Список платежей устарел. Отправь /paysupport ещё раз."

	// What the team sees in the support chat. textFeedbackHeader is a format
	// string: Telegram id, @username, language, source, send time (UTC).
	textFeedbackHeader      = "Обращение в Most Stickers\nTelegram id: %d\nUsername: %s\nЯзык: %s\nИсточник: %s\nОтправлено: %s UTC"
	textFeedbackNoValue     = "—"
	textFeedbackFromCommand = "команда /feedback"
	textPayFromNone         = "команда /paysupport; платежей нет"
	textPayFromUnread       = "команда /paysupport; платежи не прочитались"
	textPayFromUnlinked     = "команда /paysupport; без привязки к платежу"
	// textPayFromReceipt: product, amount, paid date, status, charge id (for /refund).
	textPayFromReceipt = "команда /paysupport\nПлатёж: %s, %d ⭐, оплачен %s\nСтатус: %s\nCharge id: %s"
	textReceiptPro     = "Pro до %s"             // grant end
	textReceiptCase    = "ждёт поддержки (%s)"   // issue
	textReceiptRefund  = "звёзды возвращены %s"  // refund date
	textReceiptNoGrant = "период Pro не записан" // a charge recorded before grants were
	// What the team hears after answering a user.
	textFeedbackDelivered    = "Доставлено"
	textFeedbackBlocked      = "Не доставлено: пользователь заблокировал бота"
	textFeedbackNotFound     = "Не доставлено: обращение не найдено"
	textFeedbackNotDelivered = "Не доставлено: ошибка Telegram"
)

// Buttons: one per row up to 25 characters, two up to 15 (docs/texts.md).
const (
	btnMosaic     = "🧩 Мозаика из эмодзи"
	btnMakeMosaic = "Сделать мозаику"
	btnAdd        = "➕ Добавить"
	btnEmoji      = "✏️ Изменить эмодзи"
	btnUndo       = "↩️ Отменить добавление"
	btnAddToMine  = "➕ В мой пак"
	btnDelete     = "🗑 Удалить из пака"
	btnOpenPack   = "📦 Открыть пак"
	btnOpenSet    = "🧩 Открыть набор"
	btnMakeCur    = "✅ Сделать текущим"
	btnRename     = "✏️ Переименовать"
	btnSave       = "Сохранить"
	btnCover      = "🖼 Обложка"
	btnMakeCover  = "🖼 Сделать обложкой"
	btnCoverReset = "Сбросить обложку"
	btnRemovePack = "🗑 Удалить пак"
	btnRemoveYes  = "🗑 Да, удалить"
	btnRetry      = "Повторить"
	btnCancel     = "Отмена"
	btnStop       = "⏹ Остановить"
	btnWipe       = "🗑 Удалить мои данные"
	btnWipeYes    = "🗑 Удалить"
	btnBack       = "⬅️ Назад"
	btnNext       = "Дальше ➡️"
	btnToList     = "⬅️ К списку"
	btnToPack     = "⬅️ К паку"
	btnMosaics    = "🧩 Мозаики"
	btnStickers   = "📦 Стикер-паки"
	btnBuy        = "⭐ Pro за %d звёзд" // price
	btnExtend     = "⭐ Продлить за %d"  // price
	btnReceiptPro = "Pro · %d ⭐ · %s"   // amount, paid date
	btnReceipt    = "%d ⭐ · %s"         // amount, paid date
	btnUnlinked   = "Без привязки к платежу"
)

// stickerEmoji are the emoji offered for a new sticker, two rows of four.
func stickerEmoji() []string {
	return []string{"😀", "😂", "😍", "😎", "👍", "❤️", "🔥", "😢"}
}

// defaultEmoji tags a copied sticker that came without one.
const defaultEmoji = "🙂"

const (
	textMediaBusy = "Сейчас много картинок в обработке. Попробуй чуть позже."
	// textUserBusy is for the user's own earlier work, whatever it is: a preview, a sticker, a mosaic or a cover.
	textUserBusy = "Ещё выполняю твой прошлый запрос. Повтори чуть позже."
)

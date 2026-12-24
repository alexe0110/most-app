package telegram

// User-facing texts of Most Stickers. Russian, in the voice of docs/texts.md:
// «ты», the bot speaks in the first person, male; every error says what to do.
// Plain text only (no HTML): pack titles are typed by users. A limit, a price or a
// period is never spelled out: it comes from its constant (units.go).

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
		"А ещё режу картинку на мозаику из эмодзи: получится отдельный пак, из него картинку можно собрать в сообщении. " +
		"Отправлять такие эмодзи можно только с Telegram Premium."
	textHelp = "Что я умею:\n" +
		"• Стикер из картинки — пришли фото, PNG, JPG или WEBP. Можно альбомом: эмодзи будет один на всех.\n" +
		"• 🎨 Оформление — текст на стикере, а если фон прозрачный, то и белая обводка. Кнопка — под превью.\n" +
		"• Чужой стикер — в твой пак: перешли его мне.\n" +
		"• 🧩 Мозаика — картинка из кастомных эмодзи (их видят все, отправлять можно только с Telegram Premium).\n" +
		"• /packs — твои паки: открыть, выбрать текущий, переименовать, сменить обложку, удалить.\n" +
		"• /newpack — начать новый пак со своим названием.\n" +
		"• /pro — Most Stickers Pro: мозаики без ограничений, новые паки без @бота в названии. Telegram Premium в него не входит.\n" +
		"• /paysupport — помощь с оплатой, /feedback — написать разработчикам.\n\n" +
		"Паки живут в Telegram и принадлежат тебе: их можно править в @Stickers.\n\n" +
		"Удалить свои данные у меня — кнопка ниже."

	textNotImage   = "Пришли картинку: фото, PNG, JPG или WEBP."
	textAnimated   = "Пока делаю только обычные стикеры, без анимации и видео."
	textAskEmoji   = "Какой эмодзи у стикера? Выбери или пришли свой."
	textNotEmoji   = "Это не эмодзи. Пришли эмодзи, например 😎, или выбери кнопкой."
	textNoDraft    = "Пришли картинку — сделаю из неё стикер."
	textActionGone = "Это действие уже недоступно"
	textDraftGone  = toastDraftGone + "."
	textWorking    = "⏳ Делаю стикер…"

	textPreviewWorking = "⏳ Готовлю превью…"
	textPreview        = "Добавить этот стикер в пак?\nЭмодзи: %s"                                // emoji
	textPreviewWhite   = "\n\nПрозрачные места здесь белые, в стикере они останутся прозрачными." // only if it has any
	// textPreviewTinted stands instead of textPreviewWhite under a sticker with
	// white of its own (Style.Tinted): an outline, a plate or both, so it names
	// neither. It names the color of the background (imaging.Flatten).
	textPreviewTinted  = "\n\nПрозрачные места здесь серо-голубые, чтобы белое на них было видно. В стикере они останутся прозрачными."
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
	// The preview: the question, or textMosaicShown when there is nothing left to
	// make it with; then what applies of the rest, with one of the four lines about
	// what the mosaic takes; then textMosaicPremium.
	textMosaicPreview = "Сделать мозаику %s из %d эмодзи?" // grid, tiles
	textMosaicShown   = "Мозаика %s из %d эмодзи."         // the same
	textMosaicLines   = "\nЛинии — только на превью, в самих эмодзи их нет."
	textMosaicWhite   = "\nПрозрачные места здесь белые, в эмодзи они останутся прозрачными."                 // only if it has any
	textMosaicCrop    = "\n\nКартинка не помещается в эту сетку целиком: по краям пропадёт около %d\u00a0%%." // percent
	textMosaicPremium = "\n\nОтправлять такие эмодзи можно только с Telegram Premium. Это подписка самого Telegram, Most Stickers Pro её не заменяет."
	// textMosaicRefused and textMosaicUnsure come before the text of the preview,
	// with textMosaicBlind if the mosaic can be made and textMosaicAgain if not.
	textMosaicRefused = "⚠️ Telegram не принял превью. Мозаику я ещё не делал: "
	textMosaicUnsure  = "⚠️ Telegram не дал ясного ответа, и я не знаю, дошло ли превью. Мозаику я ещё не делал: "
	textMosaicBlind   = "можно повторить или сделать её без превью.\n\n"
	textMosaicAgain   = "превью можно повторить.\n\n"
	// textMosaicChanged comes before the text of the preview shown again instead of making the mosaic.
	textMosaicChanged = "Мозаику я ещё не делал: с прошлого превью изменилось, что на неё уйдёт.\n\n"
	textMosaicPro     = "\n\nУ тебя Pro: на эту мозаику ничего не уйдёт."
	textMosaicFree    = "\n\nБесплатных мозаик осталось: %d из %d за %s, на эту уйдёт одна."                       // left, total, days
	textMosaicPaid    = "\n\nБесплатные мозаики закончились, на эту уйдёт одна купленная. Купленных осталось: %d." // left
	// textMosaicNone goes on with what is on sale or, while an earlier charge is
	// unresolved, with why nothing is.
	textMosaicNone    = "\n\nБесплатные мозаики закончились: %d за %s." // total, days
	textMosaicNonePro = " С Pro — без ограничений."
	textMosaicNoneBuy = " Можно купить ещё или взять Pro — с ним без ограничений."
	// textMosaicLimit and textMosaicUnasked are for a mosaic whose preview cannot be
	// shown again: the user has already sent another picture.
	textMosaicLimit   = "Мозаику не сделал: бесплатные закончились, %d за %s. Как делать ещё — смотри в /pro." // total, days
	textMosaicUnasked = "Мозаику не сделал: с прошлого превью изменилось, что на неё уйдёт. Пришли картинку ещё раз."
	textMosaicWork    = "⏳ Режу картинку на %d эмодзи…"                      // tiles
	textMosaicDone    = "✅ Мозаика %s готова. Открой пак и добавь его себе." // grid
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

	textNoPacks     = "Паков пока нет. Пришли картинку — сделаю первый стикер."
	textNoStickers  = "Стикер-паков пока нет. Пришли картинку — сделаю первый стикер."
	textNoMosaics   = "Мозаик пока нет. Пришли картинку и нажми «🧩 Мозаика из эмодзи»."
	textPacks       = "Твои стикер-паки. Новые стикеры попадают в текущий — он первый в списке и отмечен ✅."
	textPacksNoCur  = "Твои стикер-паки. Текущего нет: следующий стикер начнёт новый пак. Чтобы добавлять в пак из списка, открой его и сделай текущим."
	textMosaics     = "Твои мозаики. Каждая — отдельный пак эмодзи, новые стикеры сюда не попадают."
	textPack        = "📦 «%s»\n%s"              // title, details
	textPackCount   = "Стикеров: %d из %d."     // count, max
	textPackEmoji   = "Мозаика %s, эмодзи: %d." // grid, count
	textPackCur     = "\nТекущий: новые стикеры попадают сюда."
	textPackGone    = "Не нашёл этот пак — возможно, он уже удалён."
	textMadeCur     = "✅ Теперь новые стикеры попадают в «%s»."                                                   // title
	textConfirmRm   = "Удалить пак «%s»? Он пропадёт из Telegram у всех, кто его добавил. Это не отменить."       // title
	textPackRm      = "🗑 Удалил пак «%s»."                                                                        // title
	textAskTitle    = "Как назвать новый пак? Пришли название — до %s. Готовый пак можно переименовать в /packs." // characters
	textBadTitle    = "Название должно быть от 1 до %s. Пришли другое."                                           // characters
	textTitleSet    = "Следующий стикер начнёт пак «%s». Пришли картинку."                                        // title
	textTitleFree   = "\n\nБез Pro название заканчивается на @%s."                                                // bot; ends a text about a title
	textTitleCancel = "Хорошо, новый пак не начинаю."

	textAskRename     = "Сейчас пак называется «%s». Пришли новое название — до %s." // title, characters
	textRenamePreview = "Пак будет называться «%s».\n\nСейчас: «%s»."                // new, old title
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
	textSetChanged       = "Пак не совпадает с сеткой мозаики — похоже, его правили. Выбрать эмодзи по месту не выйдет, но обложку можно сбросить."

	textProOn = "⭐ Pro до %s: мозаики без ограничений, новые и переименованные паки — без @%s в названии. " +
		"Остальные названия сами не меняются.\n\n" +
		"Pro не продлевается сам: каждая покупка разовая, на %s. " + textProNotPremium // date, bot, days
	textProOff = "Most Stickers Pro — %d\u00a0⭐ на %s:\n" +
		"• мозаики из эмодзи без ограничений (бесплатно — %d за %s);\n" +
		"• новые и переименованные паки — без @%s в названии, остальные названия сами не меняются.\n\n" +
		"Оплата разовая, без автопродления. Обычные стикеры бесплатны. " + textProNotPremium // price, days, free, days, bot
	textProNotPremium = "Telegram Premium в Pro не входит, а без него эмодзи из мозаик не отправить."
	// textProPieces ends /pro while mosaics are sold by the piece.
	textProPieces = "\n\nМозаики можно купить и отдельно. Со временем они не сгорают: трачу их, когда нет Pro и закончились бесплатные."

	// The balance: a line for each part the user has, in /pro and after a purchase.
	textBalanceFree    = "Бесплатных мозаик осталось: %d из %d за %s." // left, total, days
	textBalancePaid    = "Купленных мозаик осталось: %d."
	textBalancePaidPro = "Купленных мозаик осталось: %d. Пока действует Pro, они не тратятся."
	textBalancePending = "Ещё проверяю, создались ли мозаики: %d. За несозданную ничего не спишется."

	textInvoiceTitle = "Most Stickers Pro"
	textInvoiceDesc  = "%s: мозаики без ограничений, новые и переименованные паки — без @бота в названии. Без автопродления. Telegram Premium не входит." // days
	textInvoiceLabel = "Pro на %s"                                                                                                                        // days
	// The invoice for mosaics by the piece; the number and the noun make its label.
	textInvoiceMosaics     = "%s из эмодзи" // mosaics
	textInvoiceMosaicsDesc = "Сверх бесплатных. Со временем не сгорают: трачу их, когда нет Pro и закончились бесплатные, и предупреждаю об этом до создания мозаики. Оплата разовая. Отправлять эмодзи можно только с Telegram Premium."
	textNotOnSale          = "Этого предложения больше нет — загляни в /pro"
	textOrderStale         = "Это предложение устарело. Открой /pro ещё раз."
	textCheckoutBusy       = toastCheckoutBusy + "."
	// textOrderHeld refuses to charge an invoice for the reasons below, which /pro tells.
	textOrderHeld     = "Прошлая оплата ещё не разобрана, поэтому новую не принимаю. Звёзды не списаны, подробности — в /pro."
	textInvoiceFailed = "Счёт мог не отправиться, звёзды не списаны. Если его нет, попробуй ещё раз чуть позже"
	// textBuyUnrecorded and textBuyOpenCase refuse an invoice, and stand on a screen
	// instead of its purchase buttons, while an earlier charge is unresolved.
	textBuyUnrecorded = "Прошлую оплату я ещё не записал, поэтому новый счёт не выставляю: так звёзды не спишутся дважды. " +
		"Обычно это проходит само за несколько минут — загляни в /pro чуть позже. Если покупка не появится, напиши в /paysupport."
	textBuyOpenCase = "По прошлой оплате я не смог выдать покупку, и, пока это не решено, новый счёт не выставляю. " +
		"Напиши в /paysupport — разберусь или верну звёзды."
	textPaid        = "⭐ Спасибо! Pro активен до %s." // date
	textPaidMosaics = "✅ Спасибо! Куплено: %s."       // what
	// textPaidFailed is also for a charge that was recorded and only the answer lost.
	textPaidFailed = "Оплата прошла, но я не уверен, что записал её. Второй раз не плати: обычно покупка появляется сама за несколько минут — " +
		"загляни в /pro чуть позже. Если её там не будет, напиши в /paysupport."
	textPaidCase      = "Оплату получил, но выдать покупку сам не могу. Напиши в /paysupport — разберусь или верну звёзды."
	textPaidAgain     = "Этот платёж уже учтён."
	textPaidRecovered = "⭐ Нашёл твою оплату — Pro активен до %s." // date
	textPaidFound     = "✅ Нашёл твою оплату. Куплено: %s."        // what
	// What comes after a purchase, last in its message.
	textPaidBack = "Можно вернуться к мозаике, которую ты смотрел. Сделаю её, когда подтвердишь."
	textPaidNext = "Пришли картинку — сделаю мозаику."
	// textTerms takes the days of Pro and textTermsMosaics, or "" for a user who has
	// no purchased mosaics and cannot buy them.
	textTerms = "Условия Most Stickers:\n" +
		"• Стикеры и паки создаются в Telegram от твоего имени и принадлежат тебе.\n" +
		"• Не присылай картинки, на которые у тебя нет прав, и запрещённое правилами Telegram.\n" +
		"• Pro — разовая покупка на %s за звёзды Telegram, без автопродления. Telegram Premium в неё не входит.\n" +
		"• Если покупка не заработала, напиши в /paysupport — верну звёзды.\n" +
		"• Возврат звёзд за Pro снимает только неиспользованные дни этой покупки; дни других покупок остаются.\n%s" +
		"• Картинки я не храню: после обработки они остаются только в Telegram.\n" +
		"• Удалить свои данные — кнопка в /help."
	textTermsMosaics = "• Купленные мозаики со временем не сгорают, но пропадут, если удалить свои данные. " +
		"Трачу их, когда нет Pro и закончились бесплатные, и предупреждаю об этом до создания мозаики.\n" +
		"• Возврат звёзд за мозаики снимает только неиспользованные мозаики этой покупки; готовые остаются у тебя.\n"
	textRefunded        = "Вернул звёзды за Pro. У плательщика Pro до %s." // date
	textRefundedOff     = "Вернул звёзды за Pro. Сейчас Pro у плательщика нет."
	textRefundedMosaics = "Вернул звёзды за %s. Использовано из покупки: %d, снято: %d." // what, used, taken back; textRefundPending and textRefundedMade may follow
	textRefundedMade    = " Готовые мозаики остаются у плательщика."
	textRefundedCase    = "Вернул звёзды. По этому платежу ничего не выдавалось, так что больше ничего не поменялось."
	textRefundTwice     = "Этот платёж уже возвращён."
	textRefundedStars   = "Вернул звёзды. Платёж не привязан к аккаунту, так что больше ничего не поменялось."
	textRefundNotice    = "Звёзды за Pro вернулись. Pro активен до %s." // date
	textRefundNoticeOff = "Звёзды за Pro вернулись, Pro выключен."
	// textRefundNoticePlain is for a charge that gave nothing or is not known; a
	// purchase is named, and for mosaics what applies of the rest follows.
	textRefundNoticePlain = "Звёзды вернулись."
	textRefundNoticeFor   = "Звёзды за %s вернулись." // what: textPro or a number of mosaics
	textPro               = "Pro"
	textRefundNoticeMade  = " Готовые мозаики остаются у тебя."
	textRefundNoticeTaken = " Неиспользованные больше недоступны: %d."
	textRefundNoticeOther = " Из других покупок осталось: %d."
	textRefundPending     = " Ещё проверяю, создались ли мозаики: %d." // to the payer and to the admin
	textRefundUnknown     = "Платёж не найден в базе. Если он есть в логе, добавь id плательщика: /refund <charge_id> <tg_user_id>"
	textRefundUsage       = "Формат: /refund <telegram_payment_charge_id> [tg_user_id плательщика, если платежа нет в базе]"

	textWipeAsk = "Удалить твои данные в Most Stickers? Я забуду список твоих паков и настройки, " +
		"добавлять стикеры в старые паки больше не смогу.\n\n" +
		"Сами паки останутся в Telegram — удалить их можно в @Stickers. " +
		"Платежи храню, чтобы можно было вернуть звёзды. Данные в других ботах Most не трогаю."
	textWipePro  = "\n\n⭐ Pro до %s тоже пропадёт."        // date
	textWipePaid = "\n\n🧩 Купленные мозаики пропадут: %d." // left
	textWiped    = "🗑 Удалил твои данные. Паки остались в Telegram. Пришли картинку — начну новый пак."
	textWipeKept = "Хорошо, ничего не удаляю."
	// textWipePending: the attempt goes with the data, and nobody is told how it ended.
	textWipePending = "\n\n⏳ Ещё не проверил, создались ли мозаики: %d. Если удалить данные сейчас, об итоге не напишу."
	// textWipeAgain stands before the question asked again: what would go is not what
	// the button's question named.
	textWipeAgain = "Пока ничего не удалил: проверь, что пропадёт, и подтверди ещё раз.\n\n"

	textFileTooLarge = "Файл больше %s — Telegram не даёт ботам скачивать такие. Пришли картинку поменьше." // size
	textBadImage     = "Не смог прочитать картинку. Пришли JPG, PNG или WEBP — фото тоже подойдёт."
	textHugeImage    = "Картинка слишком большая. Пришли поменьше — до %s." // megapixels
	textBadEmojiTg   = "Telegram не принял этот эмодзи. Выбери другой."
	textRateLimited  = "Telegram просит подождать %s. Потом попробуй ещё раз." // time
	textFailed       = toastFailed + "."
	textUnconfirmed  = "⚠️ Telegram не дал ясного ответа, и я не знаю, добавился ли стикер. Открой пак через /packs и посмотри последний стикер, прежде чем отправлять снова."
	// textSetUnconfirmed covers a set Telegram did not confirm and a pack the
	// database did not confirm, so it names neither.
	textSetUnconfirmed = "⚠️ Не получил ясного ответа и не знаю, создался ли пак. Загляни в /packs, стикер-паки и мозаики там в разных списках: если его нет, пришли картинку ещё раз. Если что-то не так — напиши в /feedback."

	// textGroupNotice is sent once to a group the bot was added to, right before it leaves.
	textGroupNotice = "Я работаю только в личных сообщениях: паки создаются от имени того, кто пишет. Напиши мне в личку."
)

// The look of a sticker. What is written on it is «текст»: «подпись» is only the
// caption of a photo.
const (
	textStyle = "Как оформить стикер?\nЭмодзи: %s" // emoji
	// textStyleNoEdge explains why there are no outlines on the screen.
	textStyleNoEdge = "\n\nОбводка бывает, только если у картинки прозрачный фон. " +
		"Пришли такую PNG или WEBP как файл («📎 → Файл»): в фото Telegram прозрачность не сохраняет."
	// textAskText names all the letters of the Kazakh alphabet the font lacks.
	textAskText = "Какой текст написать на стикере? Пришли его — до %s.\n\n" +
		"Подойдут русские и латинские буквы, цифры и знаки препинания. " +
		"Эмодзи и казахских букв Ә, Ғ, Қ, Ң, Ө, Ұ, Ү, Һ в моём шрифте нет." // characters
	textTextTooLong     = "Текст слишком длинный: можно до %s. Пришли покороче."                // characters
	textTextMissing     = "Этих символов нет в моём шрифте: %s. Пришли текст без них."          // characters
	textTextMissingMore = "Этих символов нет в моём шрифте: %s и ещё %d. Пришли текст без них." // characters, how many more
	textTextHidden      = "В тексте есть скрытые символы или знаки над буквами, которых нет в моём шрифте. Набери его заново без них."
	textTextNoRoom      = "Текст не помещается на стикер: буквы вышли бы слишком мелкими. Пришли покороче — длинное слово я не переношу. " +
		"На очень вытянутой картинке текст может не поместиться совсем."
)

// Albums: several images with one emoji.
const (
	textAlbumAsk    = "%s. Какой эмодзи у стикеров? Выбери или пришли свой — поставлю его всем." // images
	textAlbumGone   = "Этот альбом устарел — пришли его ещё раз"
	textAlbumCancel = "Хорошо, стикеры не добавляю."
	// textAlbumCancelRest is for an album that was added in part before.
	textAlbumCancelRest = "Хорошо, остальные не добавляю."
	textAlbumLate       = "Часть альбома дошла до меня слишком поздно, и я её не взял. Пришли эти картинки отдельно."
	textSkipForeign     = "Не картинки пропустил: %d."
	textSkipHeavy       = "Файлы больше %s не взял: %d — Telegram не даёт ботам скачивать такие." // size, number
	textSkipExtra       = "За раз беру не больше %s и %s. Не взял: %d — пришли их отдельно."      // images, size, number

	textBatchWait     = "⏳ Сначала закончу другой альбом, потом возьмусь за этот."
	textBatchWork     = "⏳ Добавляю стикеры: %d из %d…"
	textAlbumBusy     = "Сейчас добавляю твой альбом. Повтори, когда закончу, или останови его."
	textBatchStopping = "Останавливаюсь — новые картинки не начинаю"

	// The result: what was added and where, then a line for each reason why the rest was not.
	textBatchAll  = "✅ Добавил %s"     // stickers; a pack or a list of packs follows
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
	textFailBig         = "• Больше %s: %d." // megapixels or size, number
	textFailOther       = "• Не добавил из-за сбоя: %d."
	textBatchLeft       = "• Не дошла очередь: %d." // number; the reason follows
	textBatchUnsure     = "⚠️ Про одну картинку Telegram не дал ясного ответа: она могла добавиться. " +
		"Открой пак через /packs и посмотри последние стикеры, прежде чем продолжать."
	textBatchUnsureSet = "⚠️ Про одну картинку я не получил ясного ответа и не знаю, создался ли для неё пак. " +
		"Загляни в /packs: если его там нет, пришли её ещё раз."
	// textBatchResend follows textBatchUnsureSet: there is no «Повторить» then.
	textBatchResend = "Точно не добавил: %s. Сначала загляни в /packs, потом пришли ещё раз." // images
	textBatchRetry  = "«Повторить» попробует ещё раз: %s."                                    // images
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
	mosaicOne, mosaicFew, mosaicMany    = "мозаика", "мозаики", "мозаик"
	refundOne, refundFew, refundMany    = "мозаику", "мозаики", "мозаик" // what the Stars are returned for
	starOne, starFew, starMany          = "звезду", "звезды", "звёзд"    // a price
	dayOne, dayFew, dayMany             = "день", "дня", "дней"
	hourOne, hourFew, hourMany          = "час", "часа", "часов" // these three after «подождать»
	minuteOne, minuteFew, minuteMany    = "минуту", "минуты", "минут"
	secondOne, secondFew, secondMany    = "секунду", "секунды", "секунд"
)

// Nouns of a limit, after «до» or «больше»: 1 and the rest.
const (
	limitImage, limitImages         = "картинки", "картинок"
	limitChar, limitChars           = "символа", "символов"
	limitMegapixel, limitMegapixels = "мегапикселя", "мегапикселей"
	unitMegabyte                    = "МБ"
)

// Toasts that are messages elsewhere: a toast has no full stop (docs/texts.md).
const (
	toastDraftGone    = "Эта картинка устарела — пришли её ещё раз"
	toastCheckoutBusy = "Сейчас не могу принять оплату — попробуй через минуту. Звёзды не списаны"
	toastFailed       = "Что-то пошло не так. Попробуй ещё раз чуть позже"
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

	textPayPrompt = "Опиши, что случилось с оплатой и когда: например, звёзды списались, а покупка не появилась. Можно приложить скриншот."
	textPayPick   = "О каком платеже пишешь? Команда увидит его сумму, дату и статус."
	textPayPicked = "Платёж: %s" // receipt label
	textPayStale  = "Список платежей устарел. Отправь /paysupport ещё раз"

	// What the team sees in the support chat. textFeedbackHeader is a format
	// string: Telegram id, @username, language, source, send time (UTC).
	textFeedbackHeader      = "Обращение в Most Stickers\nTelegram id: %d\nUsername: %s\nЯзык: %s\nИсточник: %s\nОтправлено: %s UTC"
	textFeedbackNoValue     = "—"
	textFeedbackFromCommand = "команда /feedback"
	textPayFromNone         = "команда /paysupport; платежей нет"
	textPayFromUnread       = "команда /paysupport; платежи не прочитались"
	textPayFromUnlinked     = "команда /paysupport; без привязки к платежу"
	// textPayFromReceipt: product, amount, paid date, status, charge id (for /refund).
	textPayFromReceipt = "команда /paysupport\nПлатёж: %s, %d\u00a0⭐, оплачен %s\nСтатус: %s\nCharge id: %s"
	textReceiptPro     = "Pro до %s"                     // grant end
	textReceiptMosaics = "мозаик использовано: %d из %d" // used, bought; textReceiptPending may follow
	textReceiptPending = ", ещё проверяю: %d"            // unsettled
	textReceiptCase    = "ждёт поддержки (%s)"           // issue
	textReceiptRefund  = "звёзды возвращены %s"          // refund date; textReceiptMosaics may follow
	textReceiptNoGrant = "период Pro не записан"         // a charge recorded before grants were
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
	btnMakePaid   = "Сделать за 1 купленную" // instead of btnMakeMosaic when a purchase pays
	btnToMosaic   = "🧩 Вернуться к мозаике"
	btnAdd        = "➕ Добавить"
	btnEmoji      = "✏️ Изменить эмодзи"
	btnStyle      = "🎨 Оформить"
	btnUndo       = "↩️ Отменить добавление"
	btnAddToMine  = "➕ В мой пак"
	btnDelete     = "🗑 Удалить из пака"
	btnOpenPack   = "📦 Открыть пак"
	btnOpenSet    = "🧩 Открыть пак"
	btnMakeCur    = "✅ Сделать текущим"
	btnRename     = "✏️ Переименовать"
	btnSave       = "Сохранить"
	btnCover      = "🖼 Обложка"
	btnMakeCover  = "🖼 Сделать обложкой"
	btnCoverReset = "Сбросить обложку"
	btnRemovePack = "🗑 Удалить пак"
	btnRemoveYes  = "🗑 Да, удалить"
	btnWipeYes    = "🗑 Да, удалить данные" // not the words that delete one pack
	btnRetry      = "Повторить"
	btnCancel     = "Отмена"
	btnStop       = "⏹ Остановить"
	btnWipe       = "🗑 Удалить мои данные"
	btnBack       = "⬅️ Назад"
	btnNext       = "Дальше ➡️"
	btnToList     = "⬅️ К списку"
	btnToPack     = "⬅️ К паку"
	btnMosaics    = "🧩 Мозаики"
	btnStickers   = "📦 Стикер-паки"
	btnBuy        = "⭐ Pro за %s"            // price
	btnBuyMosaics = "🧩 %s за %s"             // mosaics, price
	btnExtend     = "⭐ Продлить за %d"       // price
	btnReceiptPro = "Pro · %d\u00a0⭐ · %s"   // amount, paid date
	btnReceipt    = "%d\u00a0⭐ · %s"         // amount, paid date
	btnReceiptOf  = "🧩 ×%d · %d\u00a0⭐ · %s" // mosaics, amount, paid date
	btnUnlinked   = "Без привязки к платежу"

	btnNoOutline    = "Без обводки"
	btnThinOutline  = "Тонкая обводка"
	btnThickOutline = "Толстая обводка"
	btnAddText      = "Добавить текст"
	btnNewText      = "Сменить текст"
	btnNoText       = "Убрать текст"
	btnContour      = "Текст с контуром"
	btnPlate        = "Текст на плашке"
	btnNoStyle      = "Сбросить оформление"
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

package telegram

// User-facing texts of Most Tools. Russian, in the voice of docs/texts.md: «ты»,
// the bot speaks in the first person, male; every refusal says what to do. Numbers come
// from their constants, through units.go.
//
// Messages (text*) and the captions of results are HTML: a value that is not ours is
// escaped where it is put. Buttons, toasts and captionFieldList are plain text. An icon
// is a value too, the first one of its text: an emoji.Icon.
//
// The bot keeps nothing, and the texts never say that it does. While no operation
// is allowed (TOOLS_OPERATIONS) it answers with the first group, which promises no
// date. textPrivacy describes this very code: change them together.

// Commands menu.
const (
	cmdDescStart   = "Начать"
	cmdDescHelp    = "Что я умею"
	cmdDescCancel  = "Отменить"
	cmdDescSupport = "Связаться с поддержкой"
	cmdDescPrivacy = "Что с твоими данными"
)

// With no operations allowed.
const (
	textStart = "Привет! Я Most Tools. Меня создают, чтобы помогать с фото и файлами прямо в чате.\n\n" +
		"Обрабатывать их я пока не умею, поэтому присылать ничего не нужно. " +
		"Что уже работает — в /help. Есть вопрос или идея — загляни в /support."
	textHelp = "Фото и файлы я пока не обрабатываю: отвечу, но ничего с ними не сделаю.\n\n" +
		"Что уже работает:\n" +
		"• /support — куда написать, если есть вопрос или идея.\n" +
		"• /privacy — что я делаю с твоими сообщениями и файлами.\n" +
		"• /cancel — отменить то, чем я занят. Сейчас отменять нечего."

	// textFile answers a photo, a file and an album with one, so it fits both one
	// and many.
	textFile = "Обрабатывать фото и файлы я пока не умею, поэтому ничего с ними не сделал. " +
		"Они остались в этом чате.\n\n" +
		"Что уже работает — в /help. Если хочешь рассказать, какая обработка тебе нужна, контакт — в /support."
	textOtherMedia = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю. " +
		"Меня создают для фото и файлов, но и с ними я пока не умею работать. Что уже работает — в /help."
	textUnknown = "Я понимаю только команды, их список — в /help. " +
		"Если хочешь задать вопрос или предложить идею, контакт поддержки — в /support."
)

// With at least one operation allowed.
const (
	// textStartOn takes what to send (invited) and the lines of the allowed operations
	// (partStart*).
	textStartOn = "<b>Most Tools</b>\n\n" +
		"Пришли %s — помогу обработать.\n\n%s"
	// textStartTask greets a user whom a link has brought for a task. It takes the same,
	// for the allowed operations of the task.
	textStartTask = "<b>Most Tools</b>\n\n" +
		"Пришли %s в этот чат — помогу обработать. " +
		"Сами файлы сюда не попадают, даже если ты открыл меня по ссылке.\n\n%s\n\n" +
		"Всё, что я умею, — в /help."

	// What to send first, after «пришли»; for photos alone it is partWantImages.
	partSendAny  = "фото или файл"
	partSendPDF  = "PDF"
	partSendFile = "файл"

	// The lines of the greeting. *Too follow another item of the same line.
	partStartToPDF       = "Фото в PDF"
	partStartCompress    = "Сжатие фото"
	partStartCompressToo = "сжатие"
	partStartToJPG       = "WEBP в JPG"
	partStartPages       = "Страницы PDF"
	partStartPagesMerge  = "Страницы и склейка PDF"
	partStartMerge       = "Склейка PDF"
	partStartInfo        = "Просмотр метаданных"
	partStartClean       = "Очистка метаданных"
	partStartMetadata    = "Просмотр и очистка метаданных"

	// textHelpOn takes emoji.Help, how to send files (textHelpSend, textHelpMany), the
	// lines of the allowed operations, textHelpTypes.
	textHelpOn = "%s <b>Как пользоваться</b>\n%s\n\n" +
		"<b>Что умею</b>\n%s\n\n" +
		"<b>Форматы и лимиты</b>\n%s\n\n" +
		"<b>Команды</b>\n" +
		"• /cancel — остановить обработку и забыть присланные файлы.\n" +
		"• /support — куда написать, если есть вопрос или идея.\n" +
		"• /privacy — что я делаю с твоими сообщениями и файлами."
	textHelpSend = "Пришли %s — предложу, что можно сделать." // partWant*
	// textHelpMany takes partMany*.
	textHelpMany = "Несколько %s присылай альбомом или по одному: " +
		"соберу в один PDF в том порядке, в котором ты их прислал."
	partManyPhotos = "фото"
	partManyPDFs   = "PDF"
	partManyBoth   = "фото или PDF"

	textHelpPDF      = "• Собрать PDF из одного или нескольких фото, до %s."                                           // pageLimit
	textHelpCompress = "• Сжать фото до %s или до своего размера. Из PNG — JPG или PNG на выбор, из остального — JPG." // the sizes
	partOr           = "%s или %s"
	partAnd          = "%s и %s"
	textHelpJPG      = "• Перевести WEBP в JPG."
	textHelpRotate   = "• Повернуть все страницы PDF."
	textHelpPages    = "• Оставить в PDF только нужные страницы или убрать лишние."
	textHelpMerge    = "• Склеить несколько PDF в один: до %s, вместе до %s." // fileLimit, megabytes
	textHelpInfo     = "• Показать, какие метаданные нашёл в файле: например, автора, устройство или место съёмки."
	textHelpClean    = "• Прислать копию без метаданных, которые умею проверять."
	textHelpTypes    = "Беру %s, файл до %s." // takenTypes, megabytes
	textHelpPhoto    = "Чтобы Telegram не сжимал фото, присылай его файлом."
	textOtherMediaOn = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю. " +
		"Пришли %s. Что я умею — в /help."
	textUnknownOn = "Текст я не разбираю: пришли %s. " +
		"Что я умею — в /help, контакт поддержки — в /support."

	// What to send, after «пришли».
	partWantImages    = "фото или картинку файлом"
	partWantPDF       = "PDF"
	partWantImagesPDF = "фото, картинку файлом или PDF"
	partWantFiles     = "картинку файлом, PDF или файл Office"
	partWantAll       = "фото, картинку файлом, PDF или файл Office"

	// The draft: what it is and what can be added.
	// Each begins with an icon, emoji.Photos or emoji.File.
	textDraftOne  = "%s <b>Что сделать с %s?</b>\n%s"                        // partWith*, the facts
	textDraftAdd  = "Можно прислать ещё фото: соберу всё в один PDF, до %s." // pageLimit
	textDraftMany = "%s <b>В PDF будет %s</b>\n" +
		"Соберу в том порядке, в котором ты прислал фото.\n\n" +
		"Можно прислать ещё, до %s, или нажать «%s»." // pages, pageLimit, btnBuildPDF
	textDraftFull = "%s <b>В PDF будет %s</b>\n" +
		"Соберу в том порядке, в котором ты прислал фото. Больше не поместится.\n\n" +
		"Нажми «%s»." // pages, btnBuildPDF
	// textDraftAgain and textDraftAgainPDF: an attempt on the files has ended, and new
	// ones start a draft of their own.
	textDraftAgain = "%s <b>В PDF будет %s</b>\n" +
		"Соберу в том порядке, в котором ты прислал фото.\n\n" +
		"Нажми «%s». Новые фото возьму отдельно от этих." // pages, btnBuildPDF
	textDraftAddPDF    = "Можно прислать ещё PDF: склею все в один, до %s."         // fileLimit
	textDraftMergeOnly = "%s <b>Пришли ещё PDF</b>\n%s\n\nСклею все в один, до %s." // the facts, fileLimit
	textDraftManyPDF   = "%s <b>Склею %s</b>\n" +
		"В том порядке, в котором ты их прислал.\n\n" +
		"Можно прислать ещё, до %s, или нажать «%s»." // files, fileLimit, btnMerge
	textDraftFullPDF = "%s <b>Склею %s</b>\n" +
		"В том порядке, в котором ты их прислал. Больше за раз не возьму.\n\n" +
		"Нажми «%s»." // files, btnMerge
	textDraftAgainPDF = "%s <b>Склею %s</b>\n" +
		"В том порядке, в котором ты их прислал.\n\n" +
		"Нажми «%s». Новые PDF возьму отдельно от этих." // files, btnMerge
	partWithPhoto = "фото"
	partWithPDF   = "PDF"
	partWithFile  = "файлом"
	// textCompressedPhoto: the bot has only the copy Telegram made.
	textCompressedPhoto = "Исходных метаданных в сжатом фото нет: Telegram пересобрал его. " +
		"Чтобы проверить оригинал, пришли его файлом."
	textDropped = "Отменил. Можно прислать другое фото или файл."

	// What was not taken: textNote* begin with partNotTaken*.
	textNoActions       = "С этим файлом мне сейчас нечего сделать. Что я умею — в /help."
	textOneByOne        = "Несколько таких файлов сразу я не обрабатываю. Пришли их по одному."
	textNoteLarge       = "%s: больше %s, такие Telegram мне не отдаёт."
	textNoteUndecodable = "%s: HEIC, HEIF и AVIF я не читаю. Пришли в JPG, PNG или WEBP."
	textNoteForeign     = "%s: обрабатываю только %s." // takenTypes
	textNoteOtherKind   = "%s: за раз работаю с файлами одного вида. Пришли отдельно."
	textNoteExtra       = "%s: в один PDF помещается до %s." // pageLimit
	textNoteExtraPDF    = "%s: за раз склеиваю до %s."       // fileLimit
	textNoteTooMuch     = "%s: все вместе были бы больше %s и в один PDF не поместились бы."
	textRefusedHint     = "Что я умею — в /help."
	textDraftStays      = "Остальное на месте: выбери действие в сообщении выше."
	partNotTakenOne     = "Этот файл не взял"
	partNotTakenMany    = "Не взял %s" // counted("файл")

	// What is asked before an operation.
	textAskRotate = "<b>На сколько градусов повернуть?</b>\nПоверну все страницы по часовой стрелке."
	textAskKeep   = "<b>Какие страницы оставить?</b>\nНапиши номера. Например: %s.\n\nВ этом PDF %s." // pageExample, pages
	textAskDrop   = "<b>Какие страницы убрать?</b>\nНапиши номера. Например: %s.\n\nВ этом PDF %s."
	textAskSize   = "<b>До какого размера сжать?</b>\n%s" // the facts
	textAskCustom = "<b>До какого размера сжать?</b>\n" +
		"Напиши размер в килобайтах, целым числом от %s до %s. Например: %s." // the limits, an example
	textAskFormat = "<b>В каком формате прислать?</b>\nСожму до %s, если получится." // targetSize
	textBadSize   = "Такой размер не подходит: нужно целое число от %s до %s."       // the limits
	textBadPages  = "Такие страницы не подходят: в PDF %s. " +                       // pages
		"Пиши номера через запятую, а диапазон — от меньшего к большему."
	textAllPages   = "Так в PDF не останется ни одной страницы. Оставь хотя бы одну."
	textOnePage    = "В этом PDF одна страница, выбирать не из чего."
	textSendLonger = "Пришли PDF, где страниц больше."
	textCounting   = "Считаю страницы. Остановить можно кнопкой или командой /cancel."
	textNotAsking  = "Про страницы уже не спрашиваю: ты отменил или прислал другой файл."

	// The operation.
	textWorking  = "Обрабатываю. Остановить можно кнопкой или командой /cancel."
	textBelow    = "Результат ниже." // when this message could not be deleted
	textStopping = "Останавливаю обработку. Если файл уже был готов, он мог прийти."
	textStopped  = "Остановил обработку. Чтобы начать заново, пришли файл ещё раз."
	// textUnsure: the result was sent and no answer came, so it may be in the chat. It
	// takes emoji.Warn, partUnsure*.
	textUnsure = "%s <b>Не знаю, дошёл ли результат</b>\n" +
		"Ответа от Telegram нет. Проверь чат: если результата там нет, %s."
	partUnsureAgain  = "нажми «%s»" // btnAgain
	partUnsureResend = "пришли файл ещё раз"

	// Why there is no result. textNotDone takes emoji.Warn, one of the reasons and one of
	// the two lines that say what to do.
	textNotDone          = "%s <b>Не получилось</b>\n%s\n\n%s"
	textChooseAgain      = "Выбери действие или отмени."
	textSendAgain        = "Чтобы попробовать ещё раз, пришли файл заново."
	textRate             = "Слишком много обработок подряд. Подожди %s и попробуй ещё раз." // waitText
	textUserBusy         = "Ещё не закончил прошлую обработку. Подожди немного и попробуй снова."
	textBusy             = "Сейчас много файлов в обработке. Попробуй через минуту."
	textNotSent          = "Результат готов, но отправить не вышло: Telegram его не принял. Попробуй ещё раз."
	textTimeout          = "Не успел: обработка заняла слишком много времени. Попробуй ещё раз или пришли файл поменьше."
	textTooLarge         = "Файл больше %s, такие Telegram мне не отдаёт. Пришли файл поменьше."
	textTooMuch          = "Файлы вместе больше %s, в один PDF не поместятся. Отмени и пришли меньше файлов."
	textDownloadFailed   = "Не смог скачать файл из Telegram. Попробуй ещё раз."
	textUnreadable       = "Не смог прочитать картинку. Проверь, что это JPG, PNG или WEBP и файл не повреждён."
	textUnreadableOne    = "PDF не собрал: одну из картинок не смог прочитать. Отмени и пришли остальные без неё."
	textHugeImage        = "Слишком большая картинка: беру до %s. Пришли поменьше." // megapixels
	textResultTooLarge   = "Результат вышел слишком большим, Telegram такой не примет. Пришли файл поменьше."
	textNoGain           = "Сжимать нечего: картинка уже меньше %s или после сжатия меньше не станет."
	textUnreadablePDF    = "Не смог открыть PDF: файл повреждён или защищён паролем. Пришли другой."
	textUnreadablePDFOne = "PDF не склеил: один из файлов повреждён или защищён паролем. Отмени и пришли остальные без него."
	textRestrictedPDFOne = "PDF не склеил: в одном из файлов запрещены изменения. Отмени и пришли остальные без него."
	textTooManyPages     = "В PDF слишком много страниц: обрабатываю до %s. Пришли PDF поменьше."                   // pageLimit
	textTooManyPagesAll  = "Вместе слишком много страниц: в один PDF помещается до %s. Отмени и пришли меньше PDF." // pageLimit

	// Metadata. Cleaning never promises that nothing is left: only what is checked.
	textUnsupportedInside = "Внутри файла не тот формат, который указан в названии, или такой я не читаю. Пришли другой."
	textUnreadableFile    = "Не смог прочитать файл: возможно, он повреждён. Пришли другой."
	textEncrypted         = "Файл защищён паролем: метаданные не прочитать и не убрать. Пришли файл без пароля."
	textNothingToClean    = "Очищать нечего: не нашёл метаданных, которые умею проверять."
	textOwnerPassword     = "Файл зашифрован: прочитать метаданные можно, а очистить такой файл не могу."
	textSigned            = "В файле есть электронная подпись или метка времени. После очистки она перестанет действовать, поэтому не очищаю."
	textCleanFailed       = "Метаданные убрать не вышло. Твой файл в чате не изменился."
	textStillDirty        = "Убрал не все метаданные, которые умею проверять, поэтому копию не прислал. Твой файл в чате не изменился."
	textVerifyFailed      = "Очищенная копия не прошла проверку, поэтому не прислал её. Твой файл в чате не изменился."

	textFailed = "Что-то сломалось, и файл не получился. Попробуй ещё раз, а если не поможет, напиши в поддержку: /support."

	// Captions of the result: the facts first.
	captionDone      = "<b>Готово</b>\n%s"
	captionMissed    = "<b>Готово</b>\n%s\nДо %s сжать не вышло: меньше не получилось"       // targetSize
	captionClean     = "<b>Готово</b>\n%s\nЭто очищенная копия, оригинал остался в чате\n%s" // what was checked
	captionSigned    = "\nЭлектронная подпись или метка времени исходного файла в этом PDF не действует, оригинал остался в чате"
	captionFieldList = "Все поля списком: в сообщение они не поместились"
	partWas          = "было %s" // the size of the source

	toastGone  = "Этот файл я уже не помню. Пришли его ещё раз"
	toastMoved = "Кнопка устарела. Нажми кнопку в последнем сообщении"
	toastBusy  = "Уже обрабатываю. Остановить — /cancel"
)

// Buttons.
const (
	btnPDF        = "В PDF"
	btnBuildPDF   = "Собрать PDF"
	btnJPG        = "В JPG"
	btnCompress   = "Сжать"
	btnCustomSize = "Свой размер"
	btnRotate     = "Повернуть"
	btnDegrees    = "%s°"
	btnKeep       = "Оставить страницы"
	btnDrop       = "Убрать страницы"
	btnMerge      = "Склеить"
	btnInfo       = "О файле"
	btnClean      = "Очистить метаданные"
	btnBack       = "Назад"
	btnActions    = "К действиям"
	btnCancel     = "Отмена"
	btnAgain      = "Обработать ещё"
)

// The way to Most Files, only while its username is configured (FILES_BOT_USERNAME).
// No other text names a bot of the series.
const (
	// textToFiles, after emoji.Inbox, goes above btnOpenFiles, which only opens the chat.
	textToFiles = "%s <b>Сохранить в Most Files</b>\n" +
		"Это отдельный бот, он хранит документы. Сам я ему ничего не передаю.\n\n" +
		"Перешли туда файл, под которым ты нажал кнопку. Если переслать не получится, скачай его и пришли в Most Files."
	btnToFiles   = "Сохранить в Most Files"
	btnOpenFiles = "Открыть Most Files"
)

// Names of the results. %s is the name of the user's file or, in nameScan, the date.
const (
	nameFallback     = "фото"
	nameFallbackFile = "файл"
	nameScan         = "Скан %s.pdf" // the same as in Most Files
	namePDF          = "%s-PDF.pdf"
	nameJPG          = "%s-JPG.jpg"
	nameCompressed   = "%s-сжатый.%s" // and the extension
	nameEdited       = "%s-изменён.pdf"
	nameCleaned      = "%s-очищен.%s" // and the extension

	// Types of the files the bot takes, as docs/texts.md writes them.
	nameTypeJPG  = "JPG"
	nameTypePNG  = "PNG"
	nameTypeWebP = "WEBP"
	nameTypeHEIC = "HEIC"
	nameTypePDF  = "PDF"
	nameTypeDOCX = "DOCX"
	nameTypeXLSX = "XLSX"
	nameTypePPTX = "PPTX"
)

// Units of the numbers, see units.go.
const (
	unitKilobyte      = "КБ"
	unitMegabyte      = "МБ"
	unitPageShort     = "стр."
	unitPageOne       = "страница"
	unitPageFew       = "страницы"
	unitPageMany      = "страниц"
	unitFileOne       = "файл"
	unitFileFew       = "файла"
	unitFileMany      = "файлов"
	unitSecondOne     = "секунду"
	unitSecondFew     = "секунды"
	unitSecondMany    = "секунд"
	unitMinuteOne     = "минуту"
	unitMinuteFew     = "минуты"
	unitMinuteMany    = "минут"
	unitMegapixelFew  = "мегапикселя"
	unitMegapixelMany = "мегапикселей"
)

// Whatever is allowed.
const (
	textCancel = "Отменять нечего: сейчас я ничего не обрабатываю. Что я умею — в /help."

	// textSupport takes the contact, which is outside the bot: nothing the user
	// writes here reaches it.
	textSupport = "Есть вопрос, идея или что-то сломалось? Напиши в поддержку: %s\n\n" +
		"Пиши именно туда: сообщения из этого чата поддержка не видит." // contact

	toastDeadButton = "Эта кнопка не работает. Список команд — в /help"

	// textGroupNotice is sent once to a group the bot was added to, right before it leaves.
	textGroupNotice = "Я работаю только в личных сообщениях. Напиши мне в личку."

	// textPrivacy takes the lives of a draft (drafts.go) and of the mark of a start from
	// another bot (handoff.go). The album marks are albums (album.go), the Telegram id is
	// the key of all of them and of the media budget, the log is what platform/tg writes
	// about an update, logOutcome about an operation and handoff.go about the links.
	textPrivacy = "У меня нет ни базы данных, ни аккаунтов: твои сообщения и файлы я нигде не храню.\n\n" +
		"• Фото и файлы скачиваю, только когда ты выбрал, что с ними сделать. Держу их в оперативной памяти, " +
		"пока обрабатываю и отправляю результат. Метаданные, которые нашёл, показываю в чате и у себя не оставляю. Всё, что есть в этом чате, хранит Telegram.\n" +
		"• Вместе с сообщением Telegram передаёт мне твоё имя и ник. Их я никуда не записываю.\n" +
		"• Чтобы помнить, с чем ты работаешь, держу в оперативной памяти номера, размеры, типы и названия присланных файлов, число страниц в PDF и размер, до которого сжать: " +
		"не дольше %s после последнего действия с ними.\n" +
		"• Там же держу твой Telegram ID и номер альбома, чтобы отвечать на альбом один раз и не обрабатывать слишком много сразу. " +
		"После перезапуска ничего из этого там нет.\n" +
		"• Если тебя привела ссылка из другого бота, помню об этом вместе с твоим Telegram ID до первого готового результата, " +
		"не дольше %s. Файлы и данные о тебе ссылка не передаёт.\n" +
		"• В журнал работы пишу номер и вид события, а про обработку — какая она была, сколько заняла, " +
		"сколько было файлов, их размер и чем всё кончилось. Ещё пишу, что меня открыли по ссылке из другого бота и для какой задачи, " +
		"что после этого получился первый результат и что нажали кнопку перехода в другой бот. Твоих сообщений, файлов, их названий, имени и ника там нет.\n" +
		"• Поддержка из /support — это переписка вне бота. Что ты туда напишешь, я не вижу."
)

package telegram

// User-facing texts of Most Tools. Russian, in the voice of docs/texts.md: «ты»,
// the bot speaks in the first person, male; every refusal says what to do. Plain
// text only (no HTML). Numbers come from their constants, through units.go.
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
	textStartOn = "Привет! Я Most Tools. Помогаю с фото и файлами прямо в чате.\n\n" +
		"Пришли %s — предложу, что можно сделать. Всё, что я умею, — в /help." // partWant*
	// textHelpOn takes partWant*, the lines of the allowed operations, textHelpTypes.
	textHelpOn = "Пришли %s, и я предложу, что можно сделать:\n%s\n\n%s\n\n" +
		"Команды:\n" +
		"• /cancel — остановить обработку и забыть присланные файлы.\n" +
		"• /support — куда написать, если есть вопрос или идея.\n" +
		"• /privacy — что я делаю с твоими сообщениями и файлами."
	// textStartTask greets a user whom a link has brought for a task: the lines of the
	// allowed operations, partWant*.
	textStartTask = "Привет! Я Most Tools. Вот чем могу помочь:\n%s\n\n" +
		"Пришли %s в этот чат: сами файлы сюда не попадают, даже если ты открыл меня по ссылке. " +
		"Всё, что я умею, — в /help."
	textHelpPDF      = "• Собрать PDF из одного или нескольких фото, до %s." // pageLimit
	textHelpCompress = "• Сжать картинку до %s. Получится JPG."              // the sizes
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
	textDraftOne  = "Что сделать с картинкой?"
	textDraftAdd  = "Можно прислать ещё: соберу всё в один PDF, до %s." // pageLimit
	textDraftMany = "В PDF будет %s в том порядке, в котором ты прислал фото. " +
		"Можно прислать ещё, до %s, или нажать «%s»." // pages, pageLimit, btnBuildPDF
	textDraftFull      = "В PDF будет %s, больше не поместится. Нажми «%s»." // pages, btnBuildPDF
	textDraftPDF       = "Что сделать с PDF?"
	textDraftAddPDF    = "Можно прислать ещё PDF: склею все в один, до %s." // fileLimit
	textDraftMergeOnly = "Пришли ещё PDF: склею все в один, до %s."         // fileLimit
	textDraftManyPDF   = "Склею %s в том порядке, в котором ты их прислал. " +
		"Можно прислать ещё, до %s, или нажать «%s»." // files, fileLimit, btnMerge
	textDraftFullPDF = "Склею %s, больше за раз не возьму. Нажми «%s»." // files, btnMerge
	textDraftOther   = "Что сделать с файлом?"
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
	textAskRotate = "На сколько градусов повернуть все страницы? Поворот — по часовой стрелке."
	textAskKeep   = "Какие страницы оставить? Например: %s.\n\nВ этом PDF %s." // pageExample, pages
	textAskDrop   = "Какие страницы убрать? Например: %s.\n\nВ этом PDF %s."
	textBadPages  = "Такие страницы не подходят: в PDF %s. " + // pages
		"Пиши номера через запятую, а диапазон — от меньшего к большему."
	textAllPages   = "Так в PDF не останется ни одной страницы. Оставь хотя бы одну."
	textOnePage    = "В этом PDF одна страница, выбирать не из чего."
	textSendLonger = "Пришли PDF, где страниц больше."
	textCounting   = "Считаю страницы. Остановить можно кнопкой или командой /cancel."
	textNotAsking  = "Про страницы уже не спрашиваю: ты отменил или прислал другой файл."

	// The operation.
	textWorking  = "Обрабатываю. Остановить можно кнопкой или командой /cancel."
	textDone     = "Готово, файл ниже."
	textDoneInfo = "Готово, показал ниже."
	textStopping = "Останавливаю обработку. Если файл уже был готов, он мог прийти."
	textStopped  = "Остановил обработку. Чтобы начать заново, пришли файл ещё раз."
	// textUnsure: the result was sent and no answer came, so it may be in the chat.
	textUnsure       = "Не знаю, дошёл ли результат: ответа от Telegram нет. Проверь чат."
	textUnsureAgain  = "Если его нет, нажми «%s»." // btnAgain
	textUnsureResend = "Если его нет, пришли файл ещё раз."

	// Why there is no result; one of the two lines after it says what to do.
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
	textTooManyPages     = "В PDF слишком много страниц: обрабатываю до %s. Пришли PDF поменьше."                   // pageLimit
	textTooManyPagesAll  = "Вместе слишком много страниц: в один PDF помещается до %s. Отмени и пришли меньше PDF." // pageLimit

	// Metadata. Cleaning never promises that nothing is left: only what is checked.
	textUnsupportedInside = "Внутри файла не тот формат, который указан в названии, или такой я не читаю. Пришли другой."
	textUnreadableFile    = "Не смог прочитать файл: возможно, он повреждён. Пришли другой."
	textEncrypted         = "Файл защищён паролем: метаданные не прочитать и не убрать. Пришли файл без пароля."
	textNothingToClean    = "Очищать нечего: не нашёл метаданных, которые умею проверять."
	textOwnerPassword     = "Файл зашифрован: прочитать метаданные можно, а очистить такой файл не могу."
	textSigned            = "В файле есть электронная подпись или метка времени. После очистки она перестанет действовать, поэтому не очищаю."
	textCleanFailed       = "Не получилось убрать метаданные. Твой файл в чате не изменился."
	textStillDirty        = "Убрал не все метаданные, которые умею проверять, поэтому копию не прислал. Твой файл в чате не изменился."
	textVerifyFailed      = "Очищенная копия не прошла проверку, поэтому не прислал её. Твой файл в чате не изменился."

	textFailed = "Что-то сломалось, и файл не получился. Попробуй ещё раз, а если не поможет, напиши в поддержку: /support."

	// Captions of the result.
	captionPDF       = "Готово: %s, %s"                               // pages, size
	captionImage     = "Готово: %s (было %s)"                         // sizes
	captionClean     = "Очищенная копия, %s. Оригинал остался в чате" // size; what was checked follows
	captionFieldList = "Все поля списком: в сообщение они не поместились"
	captionMissed    = "До %s сжать не вышло, меньше всего получилось %s (было %s)"

	toastGone  = "Этот файл я уже не помню. Пришли его ещё раз"
	toastMoved = "Кнопка устарела. Нажми кнопку в последнем сообщении"
	toastBusy  = "Уже обрабатываю. Остановить — /cancel"
)

// Buttons.
const (
	btnPDF      = "PDF"
	btnBuildPDF = "Собрать PDF"
	btnJPG      = "В JPG"
	btnCompress = "Сжать до %s" // megabytes
	btnRotate   = "Повернуть"
	btnDegrees  = "%s°"
	btnKeep     = "Оставить страницы"
	btnDrop     = "Убрать страницы"
	btnMerge    = "Склеить"
	btnInfo     = "О файле"
	btnClean    = "Очистить метаданные"
	btnBack     = "Назад"
	btnActions  = "К действиям"
	btnCancel   = "Отмена"
	btnAgain    = "Ещё раз"
)

// The way to Most Files, only while its username is configured (FILES_BOT_USERNAME).
// No other text names a bot of the series.
const (
	// textToFiles goes under btnOpenFiles, which only opens the chat.
	textToFiles = "Most Files — отдельный бот, он хранит документы. Сам я ему ничего не передаю.\n\n" +
		"Перешли туда файл, под которым ты нажал кнопку. Если переслать не получится, скачай его и пришли в Most Files."
	btnToFiles   = "В Most Files"
	btnOpenFiles = "Открыть Most Files"
)

// Names of the results; the same as in Most Files. %s is the name of the user's
// file or, in nameScan, the date.
const (
	nameFallback     = "фото"
	nameFallbackFile = "файл"
	nameScan         = "Скан %s.pdf"
	namePDF          = "%s-PDF.pdf"
	nameJPG          = "%s-JPG.jpg"
	nameCompressed   = "%s-сжатый.jpg"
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
		"• Чтобы помнить, с чем ты работаешь, держу в оперативной памяти номера, размеры, типы и названия присланных файлов и число страниц в PDF: " +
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

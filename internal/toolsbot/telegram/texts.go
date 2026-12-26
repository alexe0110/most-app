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
	textStartOn = "Привет! Я Most Tools. Помогаю с фото и картинками прямо в чате.\n\n" +
		"Пришли фото или картинку файлом — предложу, что с ней сделать. Всё, что я умею, — в /help."
	// textHelpOn takes the lines of the allowed operations and the file limit.
	textHelpOn = "Пришли фото или картинку файлом, и я предложу, что с ней сделать:\n%s\n\n" +
		"Беру JPG, PNG и WEBP, файл до %s. Чтобы Telegram не сжимал фото, присылай его файлом.\n\n" +
		"Команды:\n" +
		"• /cancel — остановить обработку и забыть присланные файлы.\n" +
		"• /support — куда написать, если есть вопрос или идея.\n" +
		"• /privacy — что я делаю с твоими сообщениями и файлами."
	textHelpPDF      = "• Собрать PDF из одного или нескольких фото, до %s." // pageLimit
	textHelpCompress = "• Сжать картинку до %s. Получится JPG."              // the sizes
	partOr           = "%s или %s"
	textHelpJPG      = "• Перевести WEBP в JPG."
	textOtherMediaOn = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю. " +
		"Пришли фото или картинку файлом. Что я умею — в /help."
	textUnknownOn = "Текст я не разбираю: пришли фото или картинку файлом. " +
		"Что я умею — в /help, контакт поддержки — в /support."

	// The draft: what it is and what can be added.
	textDraftOne  = "Что сделать с картинкой?"
	textDraftAdd  = "Можно прислать ещё: соберу всё в один PDF, до %s." // pageLimit
	textDraftMany = "В PDF будет %s в том порядке, в котором ты прислал фото. " +
		"Можно прислать ещё, до %s, или нажать «%s»." // pages, pageLimit, btnBuildPDF
	textDraftFull = "В PDF будет %s, больше не поместится. Нажми «%s»." // pages, btnBuildPDF
	textDropped   = "Отменил. Можно прислать другое фото или файл."

	// What was not taken: textNote* begin with partNotTaken*.
	textNoActions       = "С этой картинкой мне сейчас нечего сделать. Что я умею — в /help."
	textOneByOne        = "Несколько картинок сразу я не обрабатываю. Пришли их по одной."
	textNoteLarge       = "%s: больше %s, такие Telegram мне не отдаёт."
	textNoteUndecodable = "%s: HEIC, HEIF и AVIF я не читаю. Пришли в JPG, PNG или WEBP."
	textNoteForeign     = "%s: обрабатываю только картинки JPG, PNG и WEBP."
	textNoteExtra       = "%s: в один PDF помещается до %s." // pageLimit
	textNoteTooMuch     = "%s: все вместе были бы больше %s и в один PDF не поместились бы."
	textRefusedHint     = "Что я умею — в /help."
	textDraftStays      = "Остальное на месте: выбери действие в сообщении выше."
	partNotTakenOne     = "Этот файл не взял"
	partNotTakenMany    = "Не взял %s" // counted("файл")

	// The operation.
	textWorking  = "Обрабатываю. Остановить можно кнопкой или командой /cancel."
	textDone     = "Готово, файл ниже."
	textStopping = "Останавливаю обработку. Если файл уже был готов, он мог прийти."
	textStopped  = "Остановил обработку. Чтобы начать заново, пришли файл ещё раз."
	// textUnsure: the result was sent and no answer came, so it may be in the chat.
	textUnsure       = "Не знаю, дошёл ли файл: ответа от Telegram нет. Проверь чат."
	textUnsureAgain  = "Если файла нет, нажми «%s»." // btnAgain
	textUnsureResend = "Если файла нет, пришли фото ещё раз."

	// Why there is no result; one of the two lines after it says what to do.
	textChooseAgain    = "Выбери действие или отмени."
	textSendAgain      = "Чтобы попробовать ещё раз, пришли файл заново."
	textRate           = "Слишком много обработок подряд. Подожди %s и попробуй ещё раз." // waitText
	textUserBusy       = "Ещё не закончил прошлую обработку. Подожди немного и попробуй снова."
	textBusy           = "Сейчас много файлов в обработке. Попробуй через минуту."
	textNotSent        = "Файл сделал, но не отправил: Telegram его не принял. Попробуй ещё раз."
	textTimeout        = "Не успел: обработка заняла слишком много времени. Попробуй ещё раз или пришли файл поменьше."
	textTooLarge       = "Файл больше %s, такие Telegram мне не отдаёт. Пришли файл поменьше."
	textTooMuch        = "Фото вместе больше %s, в один PDF не поместятся. Отмени и пришли меньше фото."
	textDownloadFailed = "Не смог скачать файл из Telegram. Попробуй ещё раз."
	textUnreadable     = "Не смог прочитать картинку. Проверь, что это JPG, PNG или WEBP и файл не повреждён."
	textUnreadableOne  = "PDF не собрал: одну из картинок не смог прочитать. Отмени и пришли остальные без неё."
	textHugeImage      = "Слишком большая картинка: беру до %s. Пришли поменьше." // megapixels
	textResultTooLarge = "Результат вышел слишком большим, Telegram такой не примет. Пришли файл поменьше."
	textNoGain         = "Сжимать нечего: картинка уже меньше %s или после сжатия меньше не станет."
	textFailed         = "Что-то сломалось, и файл не получился. Попробуй ещё раз, а если не поможет, напиши в поддержку: /support."

	// Captions of the result.
	captionPDF    = "Готово: %s, %s"       // pages, size
	captionImage  = "Готово: %s (было %s)" // sizes
	captionMissed = "До %s сжать не вышло, меньше всего получилось %s (было %s)"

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
	btnCancel   = "Отмена"
	btnAgain    = "Ещё раз"
)

// Names of the results; the same as in Most Files. %s is the name of the user's
// file or, in nameScan, the date.
const (
	nameFallback   = "фото"
	nameScan       = "Скан %s.pdf"
	namePDF        = "%s-PDF.pdf"
	nameJPG        = "%s-JPG.jpg"
	nameCompressed = "%s-сжатый.jpg"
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

	// textPrivacy takes the life of a draft (drafts.go). The album marks are albums
	// (album.go), the Telegram id is the key of both and of the media budget, the log
	// is what platform/tg writes about an update and logOutcome about an operation.
	textPrivacy = "У меня нет ни базы данных, ни аккаунтов: твои сообщения и файлы я нигде не храню.\n\n" +
		"• Фото и файлы скачиваю, только когда ты выбрал, что с ними сделать. Держу их в оперативной памяти, " +
		"пока обрабатываю и отправляю результат. Всё, что есть в этом чате, хранит Telegram.\n" +
		"• Вместе с сообщением Telegram передаёт мне твоё имя и ник. Их я никуда не записываю.\n" +
		"• Чтобы помнить, с чем ты работаешь, держу в оперативной памяти номера, размеры и названия присланных файлов: " +
		"не дольше %s после последнего действия с ними.\n" +
		"• Там же держу твой Telegram ID и номер альбома, чтобы отвечать на альбом один раз и не обрабатывать слишком много сразу. " +
		"После перезапуска ничего из этого там нет.\n" +
		"• В журнал работы пишу номер и вид события, а про обработку — какая она была, сколько заняла, " +
		"сколько было файлов, их размер и чем всё кончилось. Твоих сообщений, файлов, их названий, имени и ника там нет.\n" +
		"• Поддержка из /support — это переписка вне бота. Что ты туда напишешь, я не вижу."
)

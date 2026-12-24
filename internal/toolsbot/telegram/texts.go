package telegram

// User-facing texts of Most Tools. Russian, in the voice of docs/texts.md: «ты»,
// the bot speaks in the first person, male; every refusal says what to do. Plain
// text only (no HTML).
//
// The bot does not process files yet, and the texts say so. They promise no date
// and never say that a file was kept: change them together with the first
// conversion, textPrivacy above all.

// Commands menu.
const (
	cmdDescStart   = "Начать"
	cmdDescHelp    = "Что я умею"
	cmdDescCancel  = "Отменить"
	cmdDescSupport = "Связаться с поддержкой"
	cmdDescPrivacy = "Что с твоими данными"
)

const (
	textStart = "Привет! Я Most Tools. Меня создают, чтобы помогать с фото и файлами прямо в чате.\n\n" +
		"Обрабатывать их я пока не умею, поэтому присылать ничего не нужно. " +
		"Что уже работает — в /help. Есть вопрос или идея — загляни в /support."
	textHelp = "Фото и файлы я пока не обрабатываю: отвечу, но ничего с ними не сделаю.\n\n" +
		"Что уже работает:\n" +
		"• /support — куда написать, если есть вопрос или идея.\n" +
		"• /privacy — что я делаю с твоими сообщениями и файлами.\n" +
		"• /cancel — отменить то, чем я занят. Сейчас отменять нечего."
	textCancel = "Отменять нечего: сейчас я ничего не обрабатываю. Что я умею — в /help."

	// textSupport takes the contact, which is outside the bot: nothing the user
	// writes here reaches it.
	textSupport = "Есть вопрос, идея или что-то сломалось? Напиши в поддержку: %s\n\n" +
		"Пиши именно туда: сообщения из этого чата поддержка не видит." // contact

	// textFile answers a photo, a file and an album with one, so it fits both one
	// and many.
	textFile = "Обрабатывать фото и файлы я пока не умею, поэтому ничего с ними не сделал. " +
		"Они остались в этом чате, присылать ещё раз не нужно.\n\n" +
		"Что уже работает — в /help. Если хочешь рассказать, какая обработка тебе нужна, контакт — в /support."
	textOtherMedia = "Голосовые, видео, стикеры и похожие сообщения я не обрабатываю. " +
		"Меня создают для фото и файлов, но и с ними я пока не умею работать. Что уже работает — в /help."
	textUnknown = "Я понимаю только команды, их список — в /help. " +
		"Если хочешь задать вопрос или предложить идею, контакт поддержки — в /support."

	toastDeadButton = "Эта кнопка не работает. Список команд — в /help"

	// textGroupNotice is sent once to a group the bot was added to, right before it leaves.
	textGroupNotice = "Я работаю только в личных сообщениях. Напиши мне в личку."

	// textPrivacy describes this very code: the album marks are albums (album.go),
	// the log is what platform/tg writes about an update (logUpdate, LogFailure).
	textPrivacy = "У меня нет ни базы данных, ни аккаунтов: твои сообщения и файлы я нигде не храню.\n\n" +
		"• Фото и файлы не скачиваю. Они остаются в этом чате, и хранит их Telegram.\n" +
		"• Вместе с сообщением Telegram передаёт мне твоё имя и ник. Их я тоже никуда не записываю.\n" +
		"• Чтобы ответить на альбом один раз, держу в оперативной памяти номер чата и номер альбома. После перезапуска их там нет.\n" +
		"• В журнал работы пишу номер и вид события, а при сбое — что сломалось. Твоих сообщений, файлов, имени и ника там нет.\n" +
		"• Поддержка из /support — это переписка вне бота. Что ты туда напишешь, я не вижу."
)

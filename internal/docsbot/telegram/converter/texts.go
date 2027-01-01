package converter

// User-facing texts of the album PDF. Russian, kept in one place per project
// convention.

// textSendFailed is also a text of the docs adapter. A copy, because the converter
// cannot import the telegram package.
const textSendFailed = "Не удалось отправить файл. Попробуй ещё раз."

// Making the PDF. After a failure the buttons of the offer are back, so the photos
// can also be saved one by one.
const (
	BtnAlbumPDF  = "Собрать в один PDF"
	BtnAlbumName = "Задать имя PDF"
	BtnAlbumEach = "Сохранить по отдельности"

	// textSendUnsure: the PDF was sent and Telegram did not say that it took it.
	// %s = BtnAlbumPDF.
	textSendUnsure = "Не знаю, дошёл ли PDF: Telegram не подтвердил отправку. Проверь чат. Если файла нет, нажми «%s» ещё раз."

	textProgress = "⏳ Обрабатываю…"

	textMediaBusy = "Сейчас много файлов в обработке. Попробуй чуть позже."

	textAlbumTooBig = "Фото в альбоме больше %d\u00A0МБ вместе — в один PDF не поместятся. Сохрани их по одному."

	textDownloadFailed = "Не удалось получить файл. Попробуй ещё раз."
	textImageTooLarge  = "Изображение слишком большое. Пришли снимок поменьше."
	textUnsupported    = "С таким файлом не справлюсь. Пришли фото в JPG, PNG или WEBP."
	textConvertFailed  = "Не удалось обработать изображение. Проверь, что это JPG, PNG или WEBP."
	textOutputTooLarge = "PDF получился слишком большим. Пришли меньше фото или сохрани их по отдельности."

	// TextAlbumOld answers an offer whose album is not remembered: it has been
	// used, or the time or a restart took it. Which of these, the bot does not know.
	TextAlbumOld = "Эта кнопка уже не работает. Пока фото ждут категорию, их можно сохранить по отдельности или прислать альбомом ещё раз."
)

// The PDF in the chat.
const (
	textResultPages = "Готово: %d %s." // caption: pages, plural("страница")

	// What the message of the offer says afterwards; it is above the PDF. BtnAlbumEach
	// stays under it until the photos are gone.
	textPDFReady    = "PDF ниже, выбери для него категорию. После этого фото без категории уберу из бота. Нужны и они — сохрани их по отдельности."
	textPDFSaved    = "PDF сохранён."
	textPhotosGone  = "Фото без категории убрал из бота, они остались в этом чате."
	textPDFForward  = "PDF ниже, но сам сохранить его не могу. Нужен в документах — перешли его сюда."
	textPDFNotSaved = "PDF ниже, но в документы он не попал. Нажми «%s» ещё раз — сохраню его, второй файл не пришлю." // BtnAlbumPDF

	// ToastOld answers a button of the album PDF on a message Telegram no longer gives.
	ToastOld = "Эта кнопка уже не работает"
)

// Plural forms (one, few, many) for plural().
const (
	pluralPageOne  = "страница"
	pluralPageFew  = "страницы"
	pluralPageMany = "страниц"
)

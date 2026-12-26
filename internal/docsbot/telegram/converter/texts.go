package converter

// User-facing texts of the album PDF. Russian, kept in one place per project
// convention.

// Texts the docs adapter also has. A copy, because the converter cannot import
// the telegram package.
const (
	textError      = "Что-то пошло не так. Попробуй ещё раз через минуту — твои документы на месте."
	textSendFailed = "Не удалось отправить файл. Попробуй ещё раз."
)

// Making the PDF. After a failure the buttons of the offer are back, so the photos
// can also be saved one by one.
const (
	// BtnAlbumPDF is the button of the offer, which the docs adapter draws.
	BtnAlbumPDF = "Собрать в один PDF"

	// textSendUnsure: the PDF was sent and Telegram did not say that it took it.
	// %s = BtnAlbumPDF.
	textSendUnsure = "Не знаю, дошёл ли PDF: Telegram не подтвердил отправку. Проверь чат. Если файла нет, нажми «%s» ещё раз."

	textProgress = "⏳ Обрабатываю…"
	textDone     = "Готово ✅"

	textMediaBusy = "Сейчас много файлов в обработке. Попробуй чуть позже."

	textAlbumTooMany = "В один PDF помещается не больше %d страниц. Сохрани фото по одному."
	textAlbumTooBig  = "Фото в альбоме больше %d\u00A0МБ вместе — в один PDF не поместятся. Сохрани их по одному."

	textDownloadFailed = "Не удалось получить файл. Попробуй ещё раз."
	textImageTooLarge  = "Изображение слишком большое. Пришли снимок поменьше."
	textUnsupported    = "С таким файлом не справлюсь. Пришли фото в JPG, PNG или WEBP."
	textConvertFailed  = "Не удалось обработать изображение. Проверь, что это JPG, PNG или WEBP."
	textOutputTooLarge = "PDF получился слишком большим. Пришли меньше фото или сохрани их по отдельности."

	// textAlbumOld answers an offer whose album is not remembered: it has been
	// used, or the time or a restart took it. Which of these, the bot does not know.
	textAlbumOld = "Эта кнопка уже не работает. Пока фото ждут категорию, их можно сохранить по отдельности или прислать альбомом ещё раз."
)

// The PDF in the chat.
const (
	nameScan = "Скан %s.pdf" // %s = date, 02.01.2006

	textResultPages = "Готово: %d %s." // pages, plural("страница")
	btnSavePDF      = "💾 Сохранить PDF"
	btnSkipResult   = "Ничего не делать"

	// textResultOld answers a choice under a PDF that is not remembered any more.
	textResultOld = "Эта кнопка уже не работает. Чтобы сохранить файл, перешли его сюда."
	// toastOld answers any button of a message Telegram no longer gives.
	toastOld = "Эта кнопка уже не работает"
)

// Plural forms (one, few, many) for plural().
const (
	pluralPageOne  = "страница"
	pluralPageFew  = "страницы"
	pluralPageMany = "страниц"
)

package fileinfo

// Texts of the screen. Russian, in the voice of docs/texts.md: the bots show the
// same ones, so they live here and not in the texts.go of each.

// The screen is HTML: the values come from the file, the labels and group titles
// from here (field labels: labels.go).
const (
	textInfoTitle = "ℹ️ О файле"
	// TextClean is the summary of a file without the metadata the inspector knows:
	// what it knows is the scope line under it. Most Files also refuses to clean with
	// it; Most Tools has a refusal of its own.
	TextClean        = "Не нашёл метаданных, которые умею проверять"
	textInfoNoValues = "Нашёл метаданные, но ни одного поля из них показать не могу"
	// TextEncrypted is a PDF behind a user password: nothing could be read.
	TextEncrypted = "🔒 Файл зашифрован: метаданные не прочитать и не убрать."

	// textInfoScope is the line under the summary: what is checked (and removed by
	// cleaning) and what may remain; see the scope* and remain* texts.
	textInfoScope = "<i>Проверяю: %s. Может остаться: %s.</i>"

	// Summary under the title. %d = the number of fields, %s = their noun form.
	textInfoFoundSafe = "✅ <b>Найдено %d\u00A0%s, чувствительных нет</b>"
	// textInfoFoundUnread replaces textInfoFoundSafe while page XMP, which the
	// inspector counts but does not read, is in the file.
	textInfoFoundUnread = "⚠️ <b>Найдено %d\u00A0%s</b>\n<i>XMP страниц не читаю — там может быть автор или программа</i>"
	// textInfoFoundRisky also takes the number of sensitive fields and, in the
	// line below, what they are.
	textInfoFoundRisky = "⚠️ <b>Найдено %d\u00A0%s, чувствительных — %d</b>\n<i>%s</i>"

	textInfoMapLink  = "Открыть на карте"
	textInfoMore     = "…и ещё %d\u00A0%s" // %d = the fields left out, %s = their noun form
	textInfoOtherSum = " · %d\u00A0%s"     // appended to the title of «Прочее»
	textInfoBinary   = "двоичные данные, %d\u00A0%s"
	textInfoMapPlain = "Карта: %s" // plain-text file: the link as is

	// Group titles, in the order of the screen.
	groupLocation = "📍 Геолокация"
	groupAuthor   = "👤 Автор"
	groupDevice   = "📱 Устройство"
	groupDates    = "📅 Даты"
	groupShooting = "📷 Параметры съёмки"
	groupImage    = "🖼 Изображение"
	groupDocument = "📑 Документ"
	groupSecurity = "🛡 Безопасность"
	groupOther    = "🔧 Прочее"

	// Kinds of sensitive data, for the summary line and the summary of a cleaning.
	sensLocation  = "геолокация"
	sensDirection = "направление съёмки"
	sensAuthor    = "автор"
	sensOwner     = "владелец"
	sensDevice    = "модель устройства"
	sensSerial    = "серийный номер"
	sensComputer  = "имя компьютера"
	sensUserPath  = "имя пользователя в пути"

	// textCleanedRemoved takes the number of fields, their noun form and the
	// kinds of sensitive data among them.
	textCleanedRemoved        = "Убрал %d\u00A0%s"
	textCleanedRemovedInclude = ", включая %s"
	// textCleanedScope is what the check of the copy no longer found and what
	// may remain; see the scope* and remain* texts.
	textCleanedScope = "Проверил копию — не нашёл: %s. Может остаться: %s."

	valueYes  = "да"
	valueNo   = "нет"
	valueScan = "скан (картинки)"
	valueText = "текст"
)

// What the screen checks and cleaning removes, by format, and what may
// remain in the cleaned copy. The inspector and the writers of platform/convert
// decide it; docs/products/most-files/converter.md has the table.
const (
	// The copy of a JPEG, PNG or WEBP keeps a minimal EXIF with a non-trivial
	// orientation; HEIC keeps it in irot, outside EXIF.
	scopeJPEG   = "EXIF (кроме ориентации), XMP, IPTC и комментарий"
	scopePNG    = "EXIF (кроме ориентации), XMP, текстовые блоки и время изменения"
	scopeWebP   = "EXIF (кроме ориентации) и XMP"
	scopeHEIC   = "EXIF и XMP"
	scopePDF    = "свойства документа, XMP документа и страниц"
	scopeOffice = "свойства документа (docProps)"

	remainJPEG   = "ориентация и цветовой профиль"
	remainChunks = "ориентация, цветовой профиль и другие служебные блоки" // PNG and WEBP copy unknown chunks
	remainHEIC   = "миниатюры и другие данные контейнера HEIC"
	remainPDF    = "аннотации, вложенные файлы, поля форм, закладки, метаданные картинок, служебные данные программ и другие данные внутри PDF"
	remainOffice = "комментарии и исправления с именами авторов, встроенные объекты, миниатюра, метаданные картинок и другие части документа"
)

// Values.
const (
	valueDimensions = "%d\u00A0×\u00A0%d" // width, height

	// Units after a number.
	unitMM      = "\u00A0мм"
	unitPixels  = "\u00A0пикс."
	unitMeters  = "\u00A0м"
	unitSeconds = "\u00A0с"
	unitEV      = "\u00A0EV"

	// Sides of the horizon of a bearing, clockwise from north.
	compassN  = "север"
	compassNE = "северо-восток"
	compassE  = "восток"
	compassSE = "юго-восток"
	compassS  = "юг"
	compassSW = "юго-запад"
	compassW  = "запад"
	compassNW = "северо-запад"

	orientNormal      = "обычная"
	orientRotate180   = "поворот на 180°"
	orientRotate90CW  = "поворот на 90° по часовой"
	orientRotate90CCW = "поворот на 90° против часовой"

	flashFired    = "сработала"
	flashNotFired = "не сработала"

	// White balance and exposure modes.
	modeAuto       = "авто"
	modeManual     = "ручной"
	modeBracketing = "брекетинг"

	programNotSet   = "не задана"
	programManual   = "ручная"
	programNormal   = "обычная"
	programAperture = "приоритет диафрагмы"
	programShutter  = "приоритет выдержки"

	meteringUnknown   = "неизвестно"
	meteringAverage   = "средний"
	meteringCenter    = "центровзвешенный"
	meteringSpot      = "точечный"
	meteringMultiSpot = "мультиточечный"
	meteringPattern   = "матричный"
	meteringPartial   = "частичный"

	// Resolution units.
	unitInch       = "дюйм"
	unitCentimeter = "сантиметр"
)

// Noun forms for the info screen.
const (
	pluralFieldOne  = "поле"
	pluralFieldFew  = "поля"
	pluralFieldMany = "полей"

	pluralByteOne  = "байт"
	pluralByteFew  = "байта"
	pluralByteMany = "байт"
)

// Short names of the file types in the info screen.
const (
	typeJPEG = "JPG"
	typePNG  = "PNG"
	typeWebP = "WEBP"
	typeHEIC = "HEIC"
	typePDF  = "PDF"
	typeDOCX = "DOCX"
	typeXLSX = "XLSX"
	typePPTX = "PPTX"
)

// Name of the plain-text file with the whole list of fields: the cut screen
// sends it after the message. %s = the document's name.
const nameMetadataFile = "metadata-%s.txt"

// Size units of the header.
const (
	textSizeKB       = "%d\u00A0КБ"
	textSizeMBSuffix = "\u00A0МБ"
)

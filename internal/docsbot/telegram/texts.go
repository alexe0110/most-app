package telegram

// User-facing texts. Russian, kept in one place per project convention. Tone
// (docs/texts.md): documents are "хранятся в Telegram" / "ещё не на Google Диске", the
// goal is the user's own cloud; never "временно". A text about one cloud names it
// through %s with a cloudName phrase (cloud.go), preposition included.
//
// Messages are HTML (screens): a value put into one is escaped where it is put.
// Button labels, toasts, file captions and inline results are plain text.

// Cloud names by case, preposition included (cloudName). The plain «облако» is
// for a text that cannot tell which cloud it is about.
const (
	cloudGoogleNom = "Google Диск"
	cloudGoogleAcc = "на Google Диск"
	cloudGoogleLoc = "на Google Диске"
	cloudGoogleDat = "к Google Диску"
	cloudGoogleGen = "Google Диска"
	cloudYandexNom = "Яндекс Диск"
	cloudYandexAcc = "на Яндекс Диск"
	cloudYandexLoc = "на Яндекс Диске"
	cloudYandexDat = "к Яндекс Диску"
	cloudYandexGen = "Яндекс Диска"
	cloudAnyTitle  = "Облако"
	cloudAnyNom    = "облако"
	cloudAnyAcc    = "в облако"
	cloudAnyLoc    = "в облаке"
	cloudAnyDat    = "к облаку"
	cloudAnyGen    = "облака"

	// Loc at the start of a sentence (cloudName.LocTitle).
	cloudGoogleLocTitle = "На Google Диске"
	cloudYandexLocTitle = "На Яндекс Диске"
	cloudAnyLocTitle    = "В облаке"

	// The account a cloud is connected to (cloudName.Account).
	cloudGoogleAccount = "аккаунт Google"
	cloudYandexAccount = "аккаунт Яндекса"
	cloudAnyAccount    = "аккаунт облака"
)

// Core flow texts.
const (
	textStart = "Привет! Я Most Files — храню документы и быстро нахожу нужный.\n\n" +
		"Пришли фото, PDF или файл: паспорт, полис, справку. Выбери категорию — и готово. " +
		"Потом напиши слово из названия, и я пришлю документ.\n\n" +
		"Документы хранятся в Telegram. Хочешь копию в своём облаке — подключи его в /settings: " +
		"я создам там свою папку и буду видеть только то, что положу в неё сам."

	// textHelp* are joined by helpText: the inline line needs the bot username.
	textHelp = "Что я умею:\n" +
		"• Сохраняю документы — пришли фото, PDF или файл и выбери категорию.\n" +
		"• Нахожу — напиши слово из названия, например «полис».\n" +
		"• /list — все документы по категориям.\n" +
		"• /convert — фото в PDF, сжатие, страницы и склейка PDF.\n"
	textHelpInline   = "• В любом чате набери @%s и название — отправлю документ прямо туда. Включается в /settings.\n" // %s = bot username
	textHelpFeedback = "• /feedback — написать разработчикам.\n"
	textHelpTail     = "• /settings — облако, отправка из чатов, удаление данных.\n\n" +
		"Документы хранятся в Telegram, а после подключения облака — ещё и там."

	// textStartInline answers ?start=inline when inline mode is already on: %s = bot username.
	textStartInline = "Набери @%s и слово из названия в любом чате — я покажу документы, выбери нужный, и он отправится в этот чат."
	// textPrivacy closes /help and /settings: %s = URL of the privacy page.
	textPrivacy = "Как я обращаюсь с данными: %s"

	textDriveConnected = "%s подключён ✅" // cloudName.Title of a known cloud
	// textStorageBusy refuses a second cloud while the chosen one works:
	// new cloudName.Nom, chosen cloudName.Loc, chosen cloudName.Nom.
	textStorageBusy = "Не подключил %s: копии уже сохраняются %s. " +
		"Одновременно работает только одно облако — сначала отключи %s в /settings."
	// textStorageOtherAccount refuses a consent for another account of the
	// connected cloud: cloudName.Nom twice.
	textStorageOtherAccount = "Не подключил %s: не удалось подтвердить, что это тот же аккаунт. " +
		"Чтобы сменить аккаунт, сначала отключи %s — файлы в прежнем аккаунте останутся."
	// textAccountChanged follows textDriveConnected when the cloud now belongs
	// to another account than before.
	textStorageAccountUnknown = "Не удалось проверить аккаунт %s. Отключи облако и подключи его заново. Документы в Telegram на месте."
	textAccountChanged        = "Это другой аккаунт. Копии в прежнем, если они там есть, остаются на месте: " +
		"правки и удаление в боте их не затронут."
	// textConnectIntro is the screen before Google's consent page: %s = Drive root folder name.
	textConnectIntro = "Сейчас откроется Google. Я попрошу доступ только к своей папке «%s» — " +
		"другие файлы на твоём Google Диске я не вижу. " +
		"Если у тебя уже есть папка с таким названием, появится вторая — это нормально."
	// textConnectIntroYandex is the screen before Yandex's consent page: %s/%s =
	// yandexAppsDir and the app folder name; Yandex makes the folder itself.
	textConnectIntroYandex = "Сейчас откроется Яндекс. Я попрошу доступ только к своей папке «%s/%s» — " +
		"другие файлы на твоём Яндекс Диске я не вижу."
	textConnectLater = "Хорошо, подключить можно позже в /settings."

	// textFirstDoc follows the first saved document.
	textFirstDoc = "Сохранил. Чтобы найти его потом, напиши слово из названия — или открой /list."

	// The question about a new file, after what the file is; for the photos of an
	// album saved one by one it is the whole screen.
	textChooseCategory       = "Куда сохранить документ?"
	textChooseCategoryGroup  = "Куда сохранить файлы?"
	textChooseCategoryPhotos = "Куда сохранить фотографии?"
	// textPickerFile stands for a new file with neither a name nor a known type.
	textPickerFile = "Файл"
	// textAlbumHead is the new files of an album: count, plural("фотография") or
	// plural("файл"); the rest of the album is counted below it.
	textAlbumHead       = "<b>%d %s</b>"
	textAlbumDuplicates = "Уже есть в твоих документах: %d"
	textAlbumRefused    = "Не принял: %d" // the reason is a message of its own
	textAlbumChoice     = "Собрать фото в один PDF или сохранить каждое как отдельный документ?"
	textGroupTooLarge   = "Больше %d\u00A0МБ, остались только в Telegram: %d" // docsbot.MaxDriveBytes in MB, files
	textAlreadySaved    = "Уже есть в твоих документах."                      // heads the card of a file sent again
	textReplacedDone    = "Заменил оригинал."                                 // heads the card after the converter replaced the file

	textRenamePrompt = "<b>Сейчас — «%s». Пришли новое название. Можно до %d\u00A0символов.</b>" // title, docsbot.MaxTitleRunes
	// textChangeCategory follows the title while the category picker replaces the card.
	textChangeCategory = "В какую категорию перенести?"
	textRenameEmpty    = "Название пустое. Пришли новое название или нажми «Отмена»."
	textRenameTooLong  = "Название слишком длинное, максимум %d\u00A0символов. Пришли покороче или нажми «Отмена»." // docsbot.MaxTitleRunes

	// The question before a document is deleted: what goes, then one of the lines
	// about its cloud file.
	textDeleteConfirm  = "<b>Удалить «%s»?</b>" // title
	textDeleteCatalog  = "Документ исчезнет из каталога."
	textDeleteReminder = "Напоминание отменю."
	// textDeleteTelegram: there is no cloud file to speak of.
	textDeleteTelegram = "Вернуть документ через бота не получится."
	// textDeleteTrash: Google Drive keeps its trash for 30 days: cloudName.Gen.
	textDeleteTrash           = "Попробую отправить файл в корзину %s. Там он хранится 30\u00A0дней."
	textDeleteTrashUnverified = "Если подтвердится аккаунт копии, попробую отправить файл в корзину %s. Там он хранится 30\u00A0дней." // Gen
	textDeleteOtherAccount    = "Файл %s останется: он в другом аккаунте."                                                             // Loc
	textDeleteNotConnected    = "Файл %s останется: это облако не подключено."                                                         // Loc
	textDeleteUnchanged       = "Файл %s я не меняю."                                                                                  // Loc
	// textDeleteUnknown: the last write to the cloud has no confirmed result: Loc.
	textDeleteUnknown = "Последняя операция с файлом %s не подтверждена. Проверь вручную, остался ли он там."
	// textDeleteUnchecked: the bot could not read which cloud is connected: Dat.
	textDeleteUnchecked = "Не удалось проверить подключение %s, поэтому не знаю, что будет с файлом там."

	textDeletedYandex = "Документ удалён из каталога. Файл на Яндекс Диске не менял. Если нужно, проверь копию в папке приложения."
	// textTrashUnconfirmed: nothing is known of the cloud file: cloudName.Loc.
	textTrashUnconfirmed = "Документ удалён. Не удалось подтвердить удаление файла %s. Проверь облако."
	// textDeletedRemoteKept: the cloud file could not be trashed and stays: cloudName.Loc.
	textDeletedRemoteKept = "Документ удалён. Файл остался %s — удали его вручную."
	// textDeletedOtherAccount: the file is in another account of the connected
	// cloud, which the bot does not touch: cloudName.Loc.
	textDeletedOtherAccount = "Документ удалён. Файл остался %s в другом аккаунте — удали его вручную."
	textDeleted             = "Документ удалён из каталога."
	textGone                = "Этого документа уже нет."

	// Callback toasts.
	toastSending = "Отправляю…"
	toastDone    = "Готово"
	// toastNotRetryable: the upload is no longer failed (double tap or stale button).
	toastNotRetryable = "Уже в работе или готово"
	// toastNothingToRetry: the retry button of a batch has outlived its failed uploads.
	toastNothingToRetry = "Повторять нечего"
	// toastCloudNotReady: no cloud is connected, its access is lost or its
	// account is not known; /settings tells which.
	toastCloudNotReady = "Не могу загрузить. Проверь облако в /settings"

	textSearchHint = "Напиши, что искать: часть названия документа."

	// textOfferDrive comes with a button per cloud the user can connect.
	textOfferDrive = "Куда сохранять копии документов? Подключи облако — " +
		"новые файлы будут попадать туда автоматически, а я увижу только то, что создам сам."

	textTransferOffer     = "Загрузить %s %d %s из Telegram?" // cloudName.Acc, count, plural("документ")
	textNothingToTransfer = "Всё уже %s."                     // cloudName.Loc
	textTransferDeclined  = "Хорошо. Загрузить можно позже в /settings."
	textBackedUp          = "«%s» теперь %s."                                             // title, cloudName.Loc
	textBackupFailed      = "Не удалось загрузить «%s» %s. Документ в Telegram на месте." // title, cloudName.Acc
	// textReconnect: cloudName.Dat, cloudName.Nom.
	textReconnect = "Я потерял доступ %s — возможно, его отключили в настройках аккаунта. " +
		"Документы в Telegram на месте. Подключи %s заново — кнопкой ниже или в /settings."

	// Where a document lives, the last line of its card. HTML; %s is a cloudName
	// phrase, the case is in the comment.
	textStorageTelegramOnly = "Telegram"
	textStorageTooLarge     = "Telegram. Файлы больше %d\u00A0МБ в облако не загружаю." // docsbot.MaxDriveBytes in MB
	textStorageInDrive      = "Telegram · %s"                                           // Title
	textStorageIndependent  = "Telegram · %s, отдельная копия"                          // Title
	textStoragePending      = "Загружаю %s…"                                            // Acc
	textStorageSyncing      = "Обновляю %s…"                                            // Loc
	textStorageFailed       = "Не удалось загрузить %s. Документ в Telegram на месте."
	// textRetryNeedsCloud stands in for a retry button the connection cannot
	// serve, for the reasons of toastCloudNotReady.
	textRetryNeedsCloud      = "Чтобы повторить загрузку, проверь облако в /settings."
	textStorageSyncFailed    = "Не удалось обновить файл %s. Изменения сохранены в Telegram." // Loc
	textStorageMissing       = "Файла нет %s. Документ остался в Telegram."                   // Loc
	textStorageInOtherAcc    = "Копия %s в другом аккаунте, я её не меняю. Документ в Telegram на месте."
	textStorageSeparateOther = "Отдельная копия %s в другом аккаунте, я её не меняю. Документ в Telegram на месте."
	textStorageUnverified    = "Не удалось подтвердить аккаунт копии %s. Проверь файл вручную. Документ в Telegram на месте."
	// textStorageSyncRevoked: Dat, then cloudName.Account.
	textStorageSyncRevoked = "Нет доступа %s. Файл можно получить в Telegram. Чтобы проверить копию, подключи тот же %s."
	// textStorageUploadUnknown: the upload may have landed or not: Loc.
	textStorageUploadUnknown = "Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку %s. Возможно, копия уже там."
	// textUploadOtherAccount follows it when that was another account of the cloud.
	textUploadOtherAccount = "Загружал в другой аккаунт, не в подключённый."
	// textStorageSyncUnknown: the change may have landed or not: Loc.
	textStorageSyncUnknown = "Не удалось проверить изменение файла %s. В Telegram оно сохранено. Проверь копию вручную."
	// textStorageSyncManual: the bot does not change this file itself: Loc.
	textStorageSyncManual = "Файл %s не менял. Проверь копию вручную. Документ в Telegram на месте."

	// textYandexFile tells a person which file to look for: name, folder. The
	// name is <code> so that a tap copies it.
	textYandexFile = "Файл <code>%s</code> в папке «%s»."
	// textYandexFileMaybe is the same for an upload that recorded no path.
	textYandexFileMaybe = "Копия может называться <code>%s</code> и лежать в папке «%s»."

	// Notes under a card after a change that does not reach the cloud file: Loc.
	textIndependentEdit = "Изменение сохранено в Telegram. Если копия есть %s, измени её вручную."
	textDriveFileStayed = "Файл остался %s в прежней папке — перенеси его вручную, если нужно."

	// textGroupNotice is sent once to a group the bot was added to, right before it leaves.
	textGroupNotice = "Я работаю только в личных сообщениях: документы не должны попадать в общий чат. Напиши мне в личку."
	textUnsupported = "Я принимаю фото и файлы. Видео или голосовое пришли как файл: 📎 → Файл."
	// Intake limits: a refused file is not stored.
	textTooManyPending = "Этот файл я не сохранил: сначала выбери категорию для файлов выше. Потом пришли его ещё раз."
	textRateLimited    = "Часть файлов я не сохранил — слишком много сразу. Подожди минуту и пришли их ещё раз."
	textQuotaExceeded  = "У тебя уже %d документов — это максимум. Удали ненужные в /list, и можно будет добавить новые." // %d = docsbot.MaxDocumentsPerUser
	textUnknown        = "Такой команды нет. Вот что есть: /list, /convert, /settings, /help."
	textError          = "Что-то пошло не так. Попробуй ещё раз через минуту — твои документы на месте."
	textSendFailed     = "Не удалось отправить файл. Попробуй ещё раз."
)

// Plural forms (one, few, many) for plural().
const (
	pluralDocumentOne  = "документ"
	pluralDocumentFew  = "документа"
	pluralDocumentMany = "документов"

	pluralPhotoOne  = "фотография"
	pluralPhotoFew  = "фотографии"
	pluralPhotoMany = "фотографий"

	pluralFileOne  = "файл"
	pluralFileFew  = "файла"
	pluralFileMany = "файлов"

	// Accusative: «проверил 1 копию, 2 копии, 5 копий».
	pluralCopyOne  = "копию"
	pluralCopyFew  = "копии"
	pluralCopyMany = "копий"

	pluralDayOne  = "день"
	pluralDayFew  = "дня"
	pluralDayMany = "дней"
)

// Document card facts.
const (
	textFactPages    = "%d\u00A0стр."
	textFactPhoto    = "Фото"
	textFactSaved    = "Сохранён %s" // date
	textSizeKB       = "%d\u00A0КБ"
	textSizeMBSuffix = "\u00A0МБ"
)

// The catalog, a category page and search results. The headings come after an icon.
const (
	textCatalogTitle  = "<b>Мои документы · %d</b>" // all documents
	textCatalogSearch = "Ищу по названию и категории. Напиши, например, «билет»."
	textCatalogEmpty  = "<b>Пока нет документов. Пришли фото или файл.</b>"
	// textCatalogCount is a button of the catalog: a category or textUpcoming, its count.
	textCatalogCount = "%s · %d"

	textCategoryTitle = "<b>%s · %d</b>" // label, count
	textCategoryOrder = "Сначала новые"
	textCategoryEmpty = "<b>%s</b>\nЗдесь нет документов." // label

	// textRowNumber ends the button of a document that nothing else tells apart
	// from another on the page.
	textRowNumber = "№\u00A0%d"

	textFoundTitle = "<b>Нашёл %d %s</b>" // count, plural("документ")
	// textFoundMore heads a search page with matches after it; the total is
	// not counted: shown so far (the page's last), the page's first, its last.
	textFoundMore = "<b>Нашёл больше %d — показаны %d–%d</b>"
	// textFoundRange heads the last of several search pages: total,
	// plural("документ"), the page's first, its last.
	textFoundRange   = "<b>Нашёл %d %s — показаны %d–%d</b>"
	textNothingFound = "<b>Ничего не нашёл по запросу «%s»</b>\n" + // query
		"Ищу по названию и категории. Попробуй запрос короче или открой /list."
)

// Command menu descriptions (setMyCommands).
const (
	cmdDescStart    = "Как начать"
	cmdDescList     = "Мои документы по категориям"
	cmdDescConvert  = "Фото в PDF, сжатие, работа с PDF"
	cmdDescSettings = "Облако и мои данные"
	cmdDescHelp     = "Что умеет бот"
	cmdDescFeedback = "Написать разработчикам"
)

// Settings, disconnect, export and delete texts.
const (
	// textDisconnected: cloudName.Nom; the verb comes first, so «облако» fits too.
	textDisconnected = "Отключил %s. Файлы, которые уже там, остались на месте. " +
		"Новые документы будут храниться в Telegram. Подключить снова можно в /settings."
	textNoFailed = "Сейчас нет документов, доступных для повторной загрузки."

	textExportEmpty        = "Пока нечего присылать — сохранённых документов нет."
	textExportRunning      = "Присылаю документы — подожди, пока закончу."
	textExportStart        = "Присылаю твои документы — это может занять пару минут. Если прервётся, воспользуйся /export resume."
	textExportDone         = "Готово — прислал %d %s."                                           // count, plural("документ")
	textExportTruncated    = "Прислал %d %s. Осталось ещё %d — пришлю следующие по кнопке ниже." // sent, plural("документ"), remaining
	textExportPaused       = "Экспорт приостановлен.\n"
	textExportFinished     = "Экспорт завершён.\n"
	textExportCounts       = "Прислал: %d. Пропущено: %d. Осталось по последней проверке: %s."
	textExportUnknownCount = "пока неизвестно"
	textExportResume       = "\nПродолжи по кнопке ниже. Если кнопка устарела, введи /export resume."
	textExportSkipDeferred = "\nДо выбранного для пропуска документа не дошёл. Сначала реши, что делать с предыдущим."
	textExportUncertain    = "\nTelegram не подтвердил отправку. При повторе некоторые документы могут прийти ещё раз."
	textExportLimited      = "\nTelegram ограничил частоту отправки. Попробуй чуть позже."
	textExportExpired      = "Место остановки больше недоступно — возможно, бот перезапустился. Начни заново командой /export."
	textExportNoMore       = "Больше присылать нечего — остальные документы уже удалены."

	textDeleteDataPrompt = "Это удалит все твои данные у бота: документы, категории и подключение к облаку.\n\n" +
		"Файлы, уже загруженные в твоё облако, останутся у тебя. Сообщения в этом чате бот удалить не может.\n\n" +
		"Советую сначала забрать документы: кнопка ниже или команда /export.\n\n" +
		"Чтобы подтвердить, пришли слово %s. Любое другое сообщение отменит удаление."
	// confirmWord is the word the user must type to delete all their data; the prompt
	// shows it, so the text and the check share this one value.
	confirmWord     = "УДАЛИТЬ"
	textDataDeleted = "Данные удалены. Файлы в облаке остались у тебя; сообщения в этом чате можно удалить вручную.\n\n" +
		"Напиши /start, чтобы начать заново."
	textDeleteWrongWord = "Удаление отменено, твои данные на месте."
	textDeleteExpired   = "Время на подтверждение вышло — открой /settings ещё раз."
	// textDisconnectConfirm: cloudName.Nom.
	textDisconnectConfirm = "Отключить %s? Файлы, которые уже там, останутся. " +
		"Новые документы будут храниться в Telegram."
)

// Inline button labels for the core flow.
const (
	btnConnectCloud   = "☁️ Подключить %s" // cloudName.Nom; one cloud per row
	btnCardSend       = "Прислать файл"    // under iconSend
	btnCardOpenFolder = "Открыть папку"    // the folder of a document on Yandex Disk
	btnCardMore       = "Ещё"
	btnPickCategory   = "Выбрать категорию" // on the card of a document in «Входящие»
	btnOpenFolder     = "Папка %s"          // cloudName.Loc, under iconFolder
	btnToList         = "К списку"
	btnToCard         = "К документу"
	btnRetryUpload    = "Повторить загрузку" // with a count under a batch status
	btnRetrySync      = "Повторить обновление"
	btnRename         = "Переименовать"
	btnChangeCat      = "Категория"
	btnToInbox        = "Во входящие" // under iconInbox
	btnDelete         = "Удалить документ"
	btnDeleteYes      = "Да, удалить"
	btnCancel         = "Отмена"
	btnBack           = "⬅️ Назад"
	btnMyDocs         = "Мои документы"
	btnBackToCats     = "К категориям"
	btnTransferYes    = "Да, загрузить"
	btnTransferNo     = "Не сейчас"
	btnReupload       = "Загрузить заново"
	btnReconnect      = "Переподключить облако"
	btnDisconnect     = "🔌 Отключить %s" // cloudName.Nom
	btnDisconnectYes  = "Да, отключить"
	btnContinue       = "☁️ Продолжить"
	btnRetryAll       = "🔁 Повторить загрузку"
	btnExportAll      = "📤 Прислать все документы"
	btnExportRetry    = "📤 Продолжить экспорт"
	btnExportSkip     = "Пропустить документ"
	btnExportMore     = "📤 Прислать ещё %d" // the next page's size
	btnDeleteData     = "🗑 Удалить мои данные"
	btnFeedback       = "Написать разработчикам" // under iconChat
	btnReportProblem  = "Сообщить о проблеме"
	btnInlineOn       = "🔗 Из любого чата: вкл"
	btnInlineOff      = "🔗 Из любого чата: выкл"
)

// Feedback: the user writes to the team, the team answers in the same chat.
const (
	textFeedbackPrompt      = "Напиши сообщение — можно приложить скриншот или файл."
	textFeedbackSent        = "Спасибо, передали. Ответим здесь же."
	textFeedbackCanceled    = "Хорошо, ничего не отправил."
	textFeedbackUnavailable = "Связаться с разработчиками из бота пока нельзя. Попробуй позже."
	textFeedbackUnsupported = "Я принимаю текст, фото и файлы. Видео или голосовое опиши словами или пришли как файл: 📎 → Файл."
	textFeedbackLimit       = "За последний час уже много обращений. Подожди немного и напиши снова."
	textFeedbackFailed      = "Не удалось передать сообщение. Попробуй ещё раз через минуту."
	// textFeedbackAnswer comes before the team's reply, which is copied right after it.
	textFeedbackAnswer = "Ответ от команды Most:"

	// What the team sees in the feedback chat. textFeedbackHeader is a format
	// string: Telegram id, @username, language, source, send time (UTC).
	textFeedbackHeader = "Обращение\nTelegram id: %d\nUsername: %s\nЯзык: %s\nИсточник: %s\nОтправлено: %s UTC"
	// textFeedbackFrom* fill the source: for an error %s = scenario, then the time of the error (UTC).
	textFeedbackFromCommand  = "команда /feedback"
	textFeedbackFromSettings = "настройки"
	textFeedbackFromError    = "ошибка: %s"
	textFeedbackFromErrorAt  = "ошибка: %s, %s UTC"
	textFeedbackNoValue      = "—"

	// Replies to the team after answering a user.
	textFeedbackDelivered    = "Доставлено"
	textFeedbackBlocked      = "Не доставлено: пользователь заблокировал бота"
	textFeedbackNotFound     = "Не доставлено: обращение не найдено"
	textFeedbackNotDelivered = "Не доставлено: ошибка Telegram"
)

// Inline mode: the button on top of the inline results (Telegram allows ~64 chars).
const (
	btnInlineUnknown  = "Открыть Most Files"
	btnInlineEmpty    = "Добавить документ"
	btnInlineDisabled = "Включить в настройках"
)

// Inline button labels that open the converter from the docs flow.
const (
	btnConvertCard      = "Преобразовать"
	btnConvertPicker    = "Сжать или в PDF"
	btnConvertPickerPDF = "Действия с PDF"
)

// Inline button labels for an album of images.
const (
	btnAlbumPDF  = "Собрать в один PDF"
	btnAlbumEach = "Сохранить по отдельности"
)

// The status message of a batch of uploads (HTML). A «count» is countText: «4
// фото» when all of them are photos, «4 документа» otherwise.
const (
	textCountPhotos = "%d фото"

	// Where the documents of a batch were saved: count, then the category.
	textSavedIn    = "<b>Сохранил %s в категории «%s».</b>"
	textSavedInbox = "<b>Сохранил %s во «Входящие».</b>"
	textSavedApart = "<b>Сохранил %s в разных категориях.</b>"

	textStatusRunning  = "<b>Загружаю %s</b>"    // cloudName.Acc
	textStatusProgress = "Загрузил %d из %d"     // files confirmed in the cloud, all
	textStatusDone     = "<b>Загрузил %s %s</b>" // count, cloudName.Acc
	textStatusPartial  = "<b>%s — %d из %d</b>"  // cloudName.LocTitle, confirmed, all
	// textStatusAllInTelegram follows textStatusPartial when every document is
	// saved: count of two or more.
	textStatusAllInTelegram = "Все %s есть в Telegram."
	textStatusOneInTelegram = "Документ есть в Telegram."
	// textStatusEmpty: the documents of the batch have been deleted since.
	textStatusEmpty    = "Документов из этой загрузки уже нет."
	textStatusCategory = "%s · %d"  // category label (maybe a link), uploaded documents
	textStatusMore     = "и ещё %s" // count of the titles left out
	// textStatusSeparate: the bot does not change a separate copy later: cloudName.Loc.
	textStatusSeparate = "Копии %s отдельные: если изменишь документ здесь, они не обновятся."

	// What happened to the documents that did not reach the cloud, before the
	// title of the one or the count of several, and the line below it.
	textTroubleFailed       = "Не загрузил"
	textTroubleUnknown      = "Не удалось проверить загрузку:"
	textTroubleMissing      = "Файла нет %s:" // cloudName.Loc
	textTroubleTelegram     = "Только в Telegram:"
	textTroubleUnverified   = "Аккаунт копии не проверен:"
	textTroubleOtherAccount = "Копия в другом аккаунте:"
	textTroubleOtherCloud   = "Копия в другом облаке:"

	textReasonQuota = "%s нет места. Освободи место и повтори загрузку." // cloudName.LocTitle
	// textReasonRevoked is about the moment of the upload: the access may be back: cloudName.Dat.
	textReasonRevoked = "Я потерял доступ %s. Подключи его заново в /settings и повтори загрузку."
	// textReasonUnavailable: the reason is not known, only that the upload is over.
	textReasonUnavailable = "Загрузка не завершилась. Попробуй повторить её."
	textReasonUnknown     = "Проверь папку %s. Возможно, копия уже там. Подробнее — в карточке документа." // cloudName.Loc
	textReasonTooLarge    = "Файлы больше %d\u00A0МБ в облако не загружаю."                                // docsbot.MaxDriveBytes in MB
)

// /settings.
const (
	textSettingsOn  = "%s: подключён ✅" // cloudName.Title
	textSettingsOff = "Облако: не подключено\n" +
		"Подключи — документы будут копироваться в отдельную папку в твоём облаке. Я буду видеть только эту папку."
	// textSettingsRevoked: the chosen cloud lost access, cloudName.Nom.
	textSettingsRevoked = "%s: нет доступа ⚠️\n" +
		"Подключи его заново — документы в Telegram на месте."
	// textSettingsSwitch follows the chosen cloud when another one could be connected instead.
	textSettingsSwitch = "Чтобы перейти на другое облако, отключи текущее. Документы в нём останутся."
	// textSettingsInline sits above the switch: who sees the list, who gets the document. %s = bot username.
	textSettingsInline = "🔗 Отправка из любого чата: набери @%s и слово из названия — список документов видишь только ты. " +
		"Выбранный документ уйдёт в этот чат, и его увидят все участники. Поиск здесь, в чате с ботом, работает и без этого."
	textSettingsTotal         = "Документов: %d"          // %d = all documents
	textSettingsInDrive       = "☁️ В облаке: %d"         // %d = backed up to the active cloud
	textSettingsTelegram      = "📥 Только в Telegram: %d" // %d = documents
	textSettingsUnknownCopies = "⚠️ Результат загрузки неизвестен: %d"
	textSettingsFailed        = "⚠️ Не загрузились: %d" // %d = documents
	// textSettingsInOtherCloud counts documents left in a cloud other than the
	// active one: cloudName.Loc, count.
	textSettingsInOtherCloud = "⛅ Ещё %s: %d"
	// textSettingsUnknownAccount: the connection's account is unknown and
	// failed uploads cannot be retried until it is.
	textSettingsUnknownAccount = "⚠️ Аккаунт не проверен, поэтому повторить загрузку не получится. Отключи облако и подключи его заново."
	// textSettingsInOtherAccount counts documents left in another account of the
	// active cloud: cloudName.Loc, count.
	textSettingsInOtherAccount = "⛅ Ещё %s, в другом аккаунте: %d"
)

// The explicit copy check from /settings.
const (
	btnCheckCopies    = "🔎 Проверить копии"
	btnCheckMore      = "🔎 Проверить ещё %d" // the next page's size
	btnCheckRestart   = "🔎 Начать заново"
	btnCheckAgain     = "🔎 Проверить снова" // the cloud did not answer: retry from that copy
	btnCheckStop      = "⏹ Остановить"
	toastCheckRunning = "Уже проверяю"
	textCheckRunning  = "⏳ Проверяю копии…"
	// textCheckHead: checked, plural("копия", accusative), cloudName.Loc, time.
	textCheckHead         = "🔎 Проверил %d %s %s в %s."
	textCheckPresent      = "На месте: %d"
	textCheckMissing      = "Нет в облаке: %d"
	textCheckUnknown      = "Не удалось проверить: %d"
	textCheckOtherAccount = "В другом аккаунте: %d"
	textCheckSkipped      = "Без проверки: %d — почему, написано в карточке документа"
	textCheckRecent       = "Из них проверены меньше минуты назад, показан прошлый результат: %d"
	textCheckLeft         = "Осталось проверить: %d из %d." // remaining, total
	textCheckAllDone      = "Больше проверять нечего."
	textCheckNone         = "Копий %s для проверки нет." // cloudName.Loc
	textCheckUnknownHint  = "«Не удалось проверить» не значит, что файла нет."
	textCheckMissingHint  = "Открой документ, чтобы загрузить его заново."
	textCheckMoment       = "Это проверка на момент нажатия."
	textCheckInterrupted  = "Проверку остановил."
	// textCheckUnavailable: cloudName.Title. A copy without an answer is not
	// asked again within the minute, so retrying sooner shows this again.
	textCheckUnavailable  = "%s не отвечает. Попробуй снова через минуту."
	textCheckRevoked      = "Я потерял доступ %s. Переподключи облако, чтобы проверить копии." // cloudName.Dat
	textCheckChanged      = "Подключение к облаку изменилось — проверку нужно начать заново."
	textCheckNotConnected = "Облако не подключено — проверять нечего."
)

// Expiry reminders: the expiry on a card, its screens and the reminder itself.
// Dates are dd.mm.yyyy (formatDay), times hh:mm in the bot's zone (zoneShort).
const (
	btnReminderAdd     = "Указать срок"       // for a document without an expiry
	btnReminderEdit    = "Срок и напоминание" // for one with it
	btnReminderDate    = "Изменить дату"
	btnReminderLeads   = "Когда напомнить"
	btnReminderDelete  = "Удалить напоминание"
	btnReminderOpenDoc = "Открыть документ" // under the reminder; its text names no document

	// The example date is one the parser takes (docsbot.Service.ExampleExpiry).
	textExpiryPrompt = "Когда истекает срок документа? Пришли дату в формате ДД.ММ.ГГГГ, например %s."
	// The hints replace the prompt and keep waiting for a date.
	textExpiryFormat     = "Не понял дату. Пришли её в формате ДД.ММ.ГГГГ, например %s, или нажми «Отмена»."
	textExpiryNoSuchDate = "Такой даты нет в календаре. Проверь день и месяц или нажми «Отмена»."
	textExpiryPast       = "Срок должен быть не раньше завтрашнего дня. Пришли другую дату или нажми «Отмена»."
	textExpiryTooFar     = "Срок дальше чем через %d\u00A0лет — так далеко я не напоминаю. Пришли другую дату или нажми «Отмена»." // docsbot.MaxExpiryYears

	// textReminderLeads asks when to remind: expiry date, time, zone.
	textReminderLeads = "<b>Когда напомнить?</b>\nСрок действия — %s\nНапомню в %s по %s."
	// textReminderLeadGone heads the choice again when the chosen moment has passed meanwhile.
	textReminderLeadGone = "Это время уже прошло — выбери другое."
	// textReminderLeadBefore is a lead button before its date: days, plural("день").
	textReminderLeadBefore = "За %d %s"
	textReminderLeadOnDay  = "В день срока"

	// The expiry on a card and on the reminder screen: a date that still holds,
	// or one that is over, and the reminder still to come: date, time, zone.
	textExpiryUntil  = "Действует до %s"
	textExpiryOver   = "Срок истёк %s"
	textFactReminder = "Напомню %s в %s (%s)"
	// textReminderDone: the reminder has been closed, or its time has come.
	textReminderDone = "Время напоминания прошло."

	// textReminderDue is the reminder itself, after iconBell. It names no
	// document: the notification preview shows it outside the bot.
	textReminderDue = "Подходит срок одного из документов. Открой, чтобы посмотреть."

	// The upcoming expiries: their catalog button (textCatalogCount) and headings.
	textUpcoming      = "Сроки"
	textUpcomingTitle = "<b>Ближайшие сроки</b>"
	textUpcomingEmpty = "<b>Ближайших сроков нет</b>"

	// textZoneAlmaty names the Asia/Almaty zone; a zone without a name is shown by its offset.
	textZoneAlmaty = "Алматы"
)

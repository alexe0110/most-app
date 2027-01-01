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
	// textStart greets a user without documents: emoji.Folder, emoji.Clip.
	textStart = "%s <b>Most Files</b>\n" +
		"Сохраняй документы в Telegram и находи их по названию.\n\n" +
		"<blockquote>%s <b>Пришли фото или файл</b>\n" +
		"Выбери категорию или сохрани во «Входящие» и разбери позже.</blockquote>\n\n" +
		"Облако для копий — /settings"
	// textStartInline answers ?start=inline when inline mode is already on: %s = bot username.
	textStartInline = "Набери @%s и слово из названия в любом чате — я покажу документы, выбери нужный, и он отправится в этот чат."
	// textStartToolsSave answers ?start=tools_save, the way here from Most Tools:
	// emoji.Inbox. The bot cannot see what the user has in the other chat.
	textStartToolsSave = "%s <b>Сохранить файл из Most Tools</b>\n\n" +
		"Сам я его не вижу: файлы между ботами не переходят.\n\n" +
		"Перешли готовый файл из чата с Most Tools сюда или пришли его заново. " +
		"Потом выбери категорию — и он сохранится в твоих документах."
	// textPrivacy closes /help and /settings: %s = URL of the privacy page.
	textPrivacy = `<a href="%s">Как я храню данные</a>`

	// textStorageBusy refuses a second cloud while the chosen one works:
	// new cloudName.Nom, chosen cloudName.Loc, chosen cloudName.Nom.
	textStorageBusy = "Не подключил %s: копии уже сохраняются %s. " +
		"Одновременно работает только одно облако — сначала отключи %s в /settings."
	// textStorageOtherAccount refuses a consent for another account of the
	// connected cloud: cloudName.Nom twice.
	textStorageOtherAccount = "Не подключил %s: не удалось подтвердить, что это тот же аккаунт. " +
		"Чтобы сменить аккаунт, сначала отключи %s — файлы в прежнем аккаунте останутся."
	// textAccountChanged follows textCloudOn when the cloud now belongs to
	// another account than before.
	textAccountChanged = "Это другой аккаунт. Копии в прежнем, если они там есть, остаются на месте: " +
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
	textFirstDoc = "Чтобы найти документ, напиши слово из названия или открой /list."

	// The question about a new file, after what the file is; for the photos of an
	// album saved one by one it is the whole screen.
	textChooseCategory       = "Куда сохранить документ?"
	textChooseCategoryGroup  = "Куда сохранить файлы?"
	textChooseCategoryPhotos = "Куда сохранить фотографии?"
	// textPendingTTL is the last line of a question about a file not saved yet:
	// docsbot.PendingTTL in hours, plural("час").
	textPendingTTL = "Жду выбора %d\u00A0%s, потом удалю из бота."
	// textPickerFile stands for a new file with neither a name nor a known type.
	textPickerFile = "Файл"
	// textAlbumHead is the new files of an album: count, plural("фотография") or
	// plural("файл"); the rest of the album is counted below it.
	textAlbumHead       = "<b>%d %s</b>"
	textAlbumDuplicates = "Уже есть в твоих документах: %d"
	textAlbumRefused    = "Не принял: %d" // the reason is a message of its own
	textAlbumFailed     = "Не сохранил из-за сбоя: %d. Пришли альбом ещё раз."
	textAlbumChoice     = "Собрать фото в один PDF или сохранить каждое как отдельный документ?"
	// textAlbumChoiceNew: some photos of the album were saved before; they are in
	// textAlbumDuplicates above.
	textAlbumChoiceNew = "Собрать новые фото в один PDF или сохранить каждое как отдельный документ? Уже сохранённые в PDF не войдут."
	// textPDFNamePrompt takes the place of the choice; the hints about an unusable name are
	// those of a rename. Title, docsbot.MaxTitleRunes.
	textPDFNamePrompt = "<b>Как назвать PDF?</b>\nСейчас — «%s».\n\nНапиши название без расширения, можно до %d\u00A0символов. Его увидят получатели файла."
	textGroupTooLarge = "Больше %d\u00A0МБ, остались только в Telegram: %d" // docsbot.MaxDriveBytes in MB, files
	textAlreadySaved  = "Уже есть в твоих документах."                      // heads the card of a file sent again

	textRenamePrompt = "<b>Сейчас — «%s». Пришли новое название. Можно до %d\u00A0символов.</b>" // title, docsbot.MaxTitleRunes
	// textRenameFileName follows the prompt for a file; a photo has no name of its own.
	textRenameFileName = "В Telegram имя самого файла останется прежним."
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
	// toastGone answers a press that left its message as it was: where to go on.
	toastGone = "Этого документа уже нет. Остальные — в /list"
	// toastNotRetryable: the upload is no longer failed (double tap or stale button).
	toastNotRetryable = "Уже в работе или готово"
	// toastNothingToRetry: the retry button has outlived the failed uploads.
	toastNothingToRetry = "Повторять нечего"
	// toastNothingToTransfer: every document is uploaded, on its way or not to
	// be uploaded.
	toastNothingToTransfer = "Загружать нечего"
	// toastCloudNotReady: no cloud is connected, its access is lost or its
	// account is not known; /settings tells which.
	toastCloudNotReady = "Не могу загрузить. Проверь облако в /settings"
	// A lost file that is not uploaded again under the connection: it was in
	// another cloud or account, or nobody knows whose it was.
	toastCopyElsewhere  = "Не могу загрузить: копия была в другом облаке или аккаунте"
	toastCopyUnverified = "Не могу загрузить: аккаунт копии не подтверждён"

	textSearchHint = "Напиши, что искать: часть названия документа."

	// textOfferDrive comes with a button per cloud the user can connect.
	textOfferDrive = "Куда сохранять копии документов? Подключи облако — " +
		"новые файлы будут попадать туда автоматически, а я увижу только то, что создам сам."

	textTransferOffer    = "Загрузить %s %d %s из Telegram?" // cloudName.Acc, count, plural("документ")
	textTransferDeclined = "Хорошо. Загрузить можно позже в /settings."
	textBackedUp         = "«%s» теперь %s."                                             // title, cloudName.Loc
	textBackupFailed     = "Не удалось загрузить «%s» %s. Документ в Telegram на месте." // title, cloudName.Acc
	// textReconnect: cloudName.Dat, cloudName.Nom.
	textReconnect = "Я потерял доступ %s — возможно, его отключили в настройках аккаунта. " +
		"Документы в Telegram на месте. Подключи %s заново — кнопкой ниже или в /settings."

	// Where a document lives, the last line of its card. HTML; %s is a cloudName
	// phrase, the case is in the comment.
	textStorageTelegramOnly = "Telegram"
	textStorageTooLarge     = "Telegram. Файлы больше %d\u00A0МБ в облако не загружаю." // docsbot.MaxDriveBytes in MB
	textStorageInDrive      = "Telegram · %s"                                           // Title
	textStoragePending      = "Загружаю %s…"                                            // Acc
	textStorageSyncing      = "Обновляю %s…"                                            // Loc
	textStorageFailed       = "Не удалось загрузить %s. Документ в Telegram на месте."
	// textRetryNeedsCloud stands in for a retry button the connection cannot
	// serve, for the reasons of toastCloudNotReady.
	textRetryNeedsCloud   = "Чтобы повторить загрузку, проверь облако в /settings."
	textStorageSyncFailed = "Не удалось обновить файл %s. Изменения сохранены в Telegram." // Loc
	textStorageMissing    = "Файла нет %s. Документ остался в Telegram."                   // Loc
	textStorageInOtherAcc = "Копия %s в другом аккаунте, я её не меняю. Документ в Telegram на месте."
	textStorageUnverified = "Не удалось подтвердить аккаунт копии %s. Проверь файл вручную. Документ в Telegram на месте."
	// textStorageSyncRevoked: Dat, then cloudName.Account.
	textStorageSyncRevoked = "Нет доступа %s. Файл можно получить в Telegram. Чтобы проверить копию, подключи тот же %s."
	// textStorageUploadUnclear: the upload may have landed or not, and a repeat
	// finds out: Acc.
	textStorageUploadUnclear = "Результат загрузки %s неизвестен: при повторе сначала поищу файл там. Документ в Telegram на месте."
	// textStorageUploadUnknown: the same, but the bot will not find out: Loc.
	textStorageUploadUnknown = "Не удалось проверить загрузку. Файл остался в Telegram. Проверь папку %s. Возможно, копия уже там."
	// textUploadOtherAccount goes with it, here and on the copy's screen, when
	// that was another account of the cloud.
	textUploadOtherAccount = "Загружал в другой аккаунт, не в подключённый."
	// textStorageSyncUnknown: the change may have landed or not: Loc.
	textStorageSyncUnknown = "Не удалось проверить изменение файла %s. В Telegram оно сохранено. Проверь копию вручную."
	// textStorageSyncManual: the bot does not change this file itself: Loc.
	textStorageSyncManual = "Файл %s не менял. Проверь копию вручную. Документ в Telegram на месте."

	// textYandexFile tells a person which file to look for before a deletion:
	// name, folder. Here and in textCopyFile the name is <code> so that a tap
	// copies it.
	textYandexFile = "Файл <code>%s</code> в папке «%s»."

	// The screen about a copy that the bot does not change, after emoji.Cloud: its
	// title, what is not certain, the file, what the bot leaves as it is.
	textCopyTitle        = "<b>Копия %s</b>"            // Loc
	textCopyTitleUnknown = "<b>Где искать копию %s</b>" // Loc; the upload may have landed or not
	textCopyMaybe        = "Возможно, копия уже там."
	// textCopyChangeUnknown: the last change of the file may have landed or not.
	textCopyChangeUnknown = "Последнее изменение файла не подтверждено. Проверь копию вручную."
	// textCopyUnmatched: the file at the path was not confirmed as the document's,
	// or a change was not applied to it; which of the two is not recorded.
	textCopyUnmatched = "Не удалось подтвердить, что файл совпадает с документом. Проверь его вручную."
	// textCopyUnverified claims no copy: the upload may be of unknown outcome.
	// textCopyCheck follows it unless a note above asks for the same.
	textCopyCheck        = "Проверь файл вручную."
	textCopyUnverified   = "Не удалось подтвердить аккаунт, в который загружал файл."
	textCopyOtherAccount = "Копия в другом аккаунте, не в подключённом."
	textCopyFile         = "Папка «%s»\nИмя файла\n<code>%s</code>"                                      // folder, name
	textCopyKept         = "Если изменишь или удалишь документ в боте, файл %s останется без изменений." // Loc
	textCopyKeptMaybe    = "Если копия там есть, изменения и удаление документа в боте её не затронут."

	// Notes under a card after a change that does not reach the cloud file: Loc.
	textSeparateCopyKept = "Изменение сохранено в Telegram. Копия %s осталась с прежним именем и в прежней папке."
	textManualCopyEdit   = "Изменение сохранено в Telegram. Если копия есть %s, измени её вручную." // the upload's outcome is unknown
	textDriveFileStayed  = "Файл остался %s в прежней папке — перенеси его вручную, если нужно."

	// textGroupNotice is sent once to a group the bot was added to, right before it leaves.
	textGroupNotice = "Я работаю только в личных сообщениях: документы не должны попадать в общий чат. Напиши мне в личку."
	textUnsupported = "Я принимаю фото и файлы. Видео или голосовое пришли как файл: 📎 → Файл."
	// Intake limits: a refused file is not stored.
	textTooManyPending = "Этот файл я не сохранил: сначала выбери категорию для файлов выше. Потом пришли его ещё раз."
	textRateLimited    = "Часть файлов я не сохранил — слишком много сразу. Подожди минуту и пришли их ещё раз."
	textQuotaExceeded  = "У тебя уже %d документов — это максимум. Удали ненужные в /list, и можно будет добавить новые." // %d = docsbot.MaxDocumentsPerUser
	textUnknown        = "Такой команды нет. Вот что есть: /list, /settings, /help."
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

	pluralHourOne  = "час"
	pluralHourFew  = "часа"
	pluralHourMany = "часов"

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
	cmdDescSettings = "Облако и мои данные"
	cmdDescHelp     = "Что умеет бот"
	cmdDescFeedback = "Написать разработчикам"
)

// Settings, disconnect, export and delete texts.
const (
	// textDisconnected: cloudName.Nom; the verb comes first, so «облако» fits too.
	textDisconnected = "Отключил %s. Файлы, которые уже там, остались на месте. " +
		"Новые документы будут храниться в Telegram. Подключить снова можно в /settings."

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
	textExportRefused      = "\nTelegram не принял документ «%s»." // title
	textExportSkipped      = "\n\nНе прислал:"                     // a line per title follows
	textExportNoMore       = "Больше присылать нечего — остальные документы уже удалены."

	// textDeleteDataPrompt comes after emoji.Trash: %s = confirmWord.
	textDeleteDataPrompt = "<b>Удалить все твои данные?</b>\n" +
		"Удалю документы, категории, сроки с напоминаниями и подключение к облаку.\n\n" +
		"Файлы, уже загруженные в облако, останутся у тебя. Сообщения в этом чате я удалить не могу.\n\n" +
		"Советую сначала забрать документы кнопкой ниже.\n\n" +
		"Чтобы подтвердить, пришли слово <b>%s</b>. Любой другой текст отменит удаление."
	// confirmWord is the word the user must type to delete all their data; the prompt
	// shows it, so the text and the check share this one value.
	confirmWord     = "УДАЛИТЬ"
	textDataDeleted = "Данные удалены. Файлы в облаке остались у тебя; сообщения в этом чате можно удалить вручную.\n\n" +
		"Напиши /start, чтобы начать заново."
	textDeleteWrongWord = "Удаление отменено, твои данные на месте."
	// textDeleteNotAsked: the word came and no confirmation waits for it. Whether one
	// did, the bot does not know.
	textDeleteNotAsked = "Сейчас удаление не ждёт подтверждения. Начать можно в /settings."
	// textDeleteWaitsForExport: the word came while the documents were being sent.
	textDeleteWaitsForExport = "Сейчас присылаю документы, поэтому ничего не удалил. Когда закончу, нажми кнопку ниже."
	textDeleteRunning        = "Удаляю твои данные — подожди немного."
	// textDisconnectConfirm: cloudName.Nom.
	textDisconnectConfirm = "Отключить %s? Файлы, которые уже там, останутся. " +
		"Новые документы будут храниться в Telegram."
)

// Inline button labels for the core flow.
const (
	btnConnectCloud   = "Подключить %s" // cloudName.Nom; one cloud per row
	btnCardSend       = "Прислать файл" // under emoji.Send
	btnCardOpenFolder = "Открыть папку" // the folder of a document on Yandex Disk
	btnCardMore       = "Ещё"
	btnFindCopy       = "Как найти копию"   // on a card that asks to check the copy by hand
	btnCopy           = "Копия в облаке"    // in «Ещё»
	btnBack           = "Назад"             // to the screen before
	btnPickCategory   = "Выбрать категорию" // on the card of a document in «Входящие»
	btnOpenFolder     = "Папка %s"          // cloudName.Loc, under emoji.Folder
	btnToList         = "К списку"
	btnToCard         = "К документу"
	btnRetryUpload    = "Повторить загрузку" // with a count for several documents
	btnUploadAll      = "Загрузить в облако" // with a count
	btnRetrySync      = "Повторить обновление"
	btnRename         = "Переименовать"
	btnChangeCat      = "Категория"
	btnToInbox        = "Во входящие" // under emoji.Inbox
	btnDelete         = "Удалить документ"
	btnDeleteYes      = "Да, удалить"
	btnCancel         = "Отмена"
	btnMyDocs         = "Мои документы"
	btnBackToCats     = "К категориям"
	btnTransferYes    = "Да, загрузить"
	btnTransferNo     = "Не сейчас"
	btnReupload       = "Загрузить заново"
	btnReconnect      = "Переподключить облако"
	btnDisconnect     = "Отключить %s" // cloudName.Nom
	btnDisconnectYes  = "Да, отключить"
	btnContinue       = "Продолжить"
	btnExportAll      = "Прислать все документы" // under emoji.Send, as the rest of the export
	btnExportRetry    = "Продолжить экспорт"
	btnExportSkip     = "Пропустить документ"
	btnExportMore     = "Прислать ещё %d"        // the next page's size
	btnDeleteData     = "Удалить мои данные"     // under emoji.Trash
	btnFeedback       = "Написать разработчикам" // under emoji.Chat
	btnReportProblem  = "Сообщить о проблеме"
)

// The sections of /settings, the topics of /help and the ways between them.
const (
	btnCloud         = "Облако"
	btnMyData        = "Мои данные"
	btnInline        = "Отправка в другие чаты"
	btnToSettings    = "К настройкам"
	btnToCloud       = "К облаку"
	btnTurnInlineOn  = "Включить отправку"
	btnTurnInlineOff = "Выключить отправку"

	btnHowItWorks = "Как это работает"
	btnHelpExpiry = "Сроки"
	btnHelpCloud  = "Копии в облаке"
	btnHelpPDF    = "Работа с PDF"
	btnHelpChats  = "Другие чаты"
	btnToHelp     = "К справке"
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
	textFeedbackFromHelp     = "справка"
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
	// textInlineTitled opens the description of a result whose title goes to the chat too.
	textInlineTitled = "С названием · "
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
	// textStatusEmpty: the documents of the batch have been deleted since, or
	// repeated from their cards, which took them out of it.
	textStatusEmpty    = "Документов из этой загрузки здесь уже нет."
	textStatusCategory = "%s · %d"  // category label (maybe a link), uploaded documents
	textStatusMore     = "и ещё %s" // count of the titles left out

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
	textReasonUnclear     = "Результат неизвестен: при повторе сначала поищу файл %s."                     // cloudName.Loc
	textReasonUnknown     = "Проверь папку %s. Возможно, копия уже там. Подробнее — в карточке документа." // cloudName.Loc
	textReasonTooLarge    = "Файлы больше %d\u00A0МБ в облако не загружаю."                                // docsbot.MaxDriveBytes in MB
)

// /help and its topics (HTML).
const (
	// textHelp: emoji.Help, emoji.Search, emoji.Inbox.
	textHelp = "%s <b>Помощь</b>\n\n" +
		"%s <b>Найти документ</b>\n" +
		"Напиши часть названия или категорию. Например, «полис» или «страховки».\n" +
		"Все документы — /list\n\n" +
		"%s <b>Сохранить документ</b>\n" +
		"Пришли файл и выбери категорию."

	// textHelpExpiry: emoji.Cal, an example date, the leads (textHelpLead*),
	// emoji.Bell, the time of a reminder and its zone.
	textHelpExpiry = "%s <b>Сроки и напоминания</b>\n\n" +
		"Открой документ и нажми «Ещё» → «Указать срок». Введи дату, например %s.\n\n" +
		"Могу напомнить %s.\n\n" +
		"%s Время напоминания — %s (%s)"
	textHelpLeadDays  = "за %d\u00A0%s" // days, plural("день")
	textHelpLeadWeek  = "за неделю"
	textHelpLeadDay   = "за день"
	textHelpLeadOnDay = "в день срока"
	textListOr        = " или " // before the last of a list

	// textHelpCloud: emoji.Cloud, the clouds one can connect (cloudName.Nom),
	// docsbot.MaxDriveBytes in MB.
	textHelpCloud = "%s <b>Копии в облаке</b>\n\n" +
		"Документы хранятся в Telegram. Если нужны ещё и копии, подключи %s: новые документы буду загружать туда сам.\n\n" +
		"Одновременно работает одно облако. Если его отключить, загруженные файлы останутся на месте.\n\n" +
		"Файлы больше %d\u00A0МБ в облако не загружаю."
	// textHelpPDF: emoji.File, maxAlbumFiles, fileop.MaxPhotosBytes in MB. One of the
	// lines below follows, by whether Most Tools is configured.
	textHelpPDF = "%s <b>Работа с PDF</b>\n\n" +
		"Пришли несколько новых фото альбомом — предложу собрать их в один PDF. " +
		"Страницы пойдут в том же порядке. В один PDF помещается до %d страниц и до %d\u00A0МБ фото.\n\n" +
		"Готовый PDF пришлю в чат и спрошу, в какую категорию его сохранить."
	textHelpPDFTools = "Для остальной работы с PDF и фото есть отдельный бот — Most Tools."
	textHelpPDFOnly  = "Других действий с PDF здесь нет."
	// textHelpChats: emoji.Send; inlineHow follows.
	textHelpChats = "%s <b>Отправка в другие чаты</b>"
)

// The offer of Most Tools in the help on PDFs, and the answer to /convert and to the
// buttons of the converter that was here (HTML).
const (
	btnTools      = "Обработать в Most Tools"
	btnToolsPhoto = "Фото"
	btnToolsPDF   = "PDF"
	btnToolsMeta  = "Метаданные"

	// textToolsAbout opens the offer in the help: emoji.File. textToolsHow follows.
	textToolsAbout = "%s <b>Most Tools</b>\n\n" +
		"Это отдельный бот для разовой работы с файлами: сохранять их в документы не нужно."
	// textConvertMoved opens the answer to /convert while Most Tools is configured:
	// emoji.File. textToolsHow follows. Which operations that bot has switched on, this
	// one does not know.
	textConvertMoved = "%s <b>Обработка файлов теперь в Most Tools</b>\n\n" +
		"Сжатие фото, действия с PDF и просмотр метаданных отсюда убрал. Для этого есть отдельный бот Most Tools: " +
		"что он сейчас умеет, он покажет сам. Собрать альбом фото в один PDF по-прежнему можно здесь."
	// textToolsHow: btnCardSend. The links below it only open the other bot.
	textToolsHow = "Файлы между ботами сами не переходят. Открой Most Tools кнопкой ниже и пришли файл туда. " +
		"Если он уже сохранён здесь, открой документ, нажми «%s» и перешли файл. " +
		"Не получается переслать — скачай его и пришли туда."
	// textConvertGone is the whole answer without Most Tools: emoji.File.
	textConvertGone = "%s <b>Файлы больше не преобразую</b>\n\n" +
		"Сжатие фото, действия с PDF и просмотр метаданных отсюда убрал. " +
		"Сохранять и искать документы можно по-прежнему, собрать альбом фото в один PDF — тоже."
	// toastButtonGone answers a button that has outlived what it did, where there is
	// no message to answer with.
	toastButtonGone = "Эта кнопка больше не работает. Подробнее — /convert"
	// textPDFButtonGone answers the buttons that older PDFs of albums have under them.
	textPDFButtonGone = "Эта кнопка уже не работает. Чтобы сохранить файл, перешли его сюда."
)

// /settings and its sections (HTML).
const (
	textSettings = "<b>Настройки</b>"

	// The state of the chosen cloud, after an icon.
	textCloudOn             = "<b>%s подключён</b>" // cloudName.Title of a known cloud
	textCloudOff            = "<b>Облако не подключено</b>"
	textCloudNoAccess       = "<b>Нет доступа %s</b>"                  // cloudName.Dat
	textCloudAccountUnknown = "<b>Не удалось проверить аккаунт %s</b>" // cloudName.Gen

	// What to do about it, the line below.
	textCloudConnect = "Подключи — документы будут копироваться в отдельную папку в твоём облаке. Я буду видеть только эту папку."
	// textCloudRegain: access lost: cloudName.Account.
	textCloudRegain = "Документы в Telegram на месте. Чтобы загружать и проверять копии, подключи тот же %s."
	// textCloudRenew: a new consent is refused while the account is unknown, so
	// the way out is through a disconnect.
	textCloudRenew = "Отключи облако и подключи его заново: пока аккаунт не проверен, повторить загрузку не получится. Документы в Telegram на месте."
	// textCloudSwitch: another cloud could be connected instead: cloudName.Loc.
	textCloudSwitch = "Чтобы сменить облако, отключи текущее. Файлы %s останутся."

	// How many documents there are and where: the total, then a line per place.
	textSettingsEmpty        = "<b>Документов пока нет</b>"
	textSettingsTotal        = "<b>%d %s</b>"                         // count, plural("документ")
	textSettingsCopies       = "• %s — %d"                            // cloudName.LocTitle, copies recorded there
	textSettingsOtherAccount = "• %s, в другом аккаунте — %d"         // cloudName.LocTitle, count
	textSettingsMissing      = "• Файла больше нет в облаке — %d"     // count
	textSettingsUnknown      = "• Результат загрузки неизвестен — %d" // count
	textSettingsTelegram     = "• Только в Telegram — %d"             // count

	// Uploads that have not reached the cloud, among those in Telegram only.
	textSettingsPending = "В очереди на загрузку — %d"
	textSettingsFailed  = "Не загрузились — %d"
	// textSettingsRetry: some of textSettingsFailed or textSettingsUnknown can be
	// repeated, where the retry button is not.
	textSettingsRetry = "Повторить загрузку можно в разделе «Облако»."
	// textSettingsRestore: some of textSettingsMissing can be uploaded again.
	textSettingsRestore = "Каких файлов нет, покажет «Проверить копии» в разделе «Облако». Загрузить заново можно из карточки."
	// textCloudUnknown: the uploads may have landed or not.
	textCloudUnknown = "Результат загрузки неизвестен — %d. Проверь папку в облаке: копии могут быть уже там."

	textInlineOn  = "Отправка в другие чаты включена"
	textInlineOff = "Отправка в другие чаты выключена"
	// textInlineHow holds whether the switch is on or off: bot username. A tap
	// on the <code> copies the example.
	textInlineHow = "Когда отправка включена, набери в любом чате <code>@%s полис</code> и выбери документ."
	textInlineWho = "Список документов видишь только ты. Выбранный файл увидят все участники чата."
	// textInlineTitleHow follows textInlineWho: bot username, titledPrefix.
	textInlineTitleHow = "Чтобы добавить под файлом название документа, начни запрос с плюса: <code>@%s %sполис</code>. " +
		"Название тоже увидят все участники чата. К фото его не добавляю."

	textMyData = "<b>Мои данные</b>\n" +
		"Могу прислать в этот чат все сохранённые документы.\n\n" +
		"Если удалить данные, исчезнут документы, категории, сроки и подключение к облаку. " +
		"Файлы в облаке и сообщения в этом чате останутся."
)

// The explicit copy check from the cloud section of /settings. The first line of
// its screen comes after an icon.
const (
	btnCheckCopies    = "Проверить копии"
	btnCheckMore      = "Проверить ещё %d" // the next page's size
	btnCheckRestart   = "Начать заново"
	btnCheckAgain     = "Проверить снова" // the cloud did not answer: retry from that copy
	btnCheckStop      = "Остановить"
	toastCheckRunning = "Уже проверяю"
	textCheckRunning  = "Проверяю копии…"
	// textCheckHead: checked, plural("копия", accusative), cloudName.Loc, time.
	textCheckHead         = "<b>Проверил %d %s %s в %s</b>"
	textCheckPresent      = "• На месте — %d"
	textCheckMissing      = "• Нет в облаке — %d"
	textCheckUnknown      = "• Не удалось проверить — %d"
	textCheckOtherAccount = "• В другом аккаунте — %d"
	textCheckSkipped      = "• Без проверки — %d. Почему, написано в карточке документа"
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

	// textReminderDue is the reminder itself, after emoji.Bell. It names no
	// document: the notification preview shows it outside the bot.
	textReminderDue = "Подходит срок одного из документов. Открой, чтобы посмотреть."

	// The upcoming expiries: their catalog button (textCatalogCount) and headings.
	textUpcoming      = "Сроки"
	textUpcomingTitle = "<b>Ближайшие сроки</b>"
	textUpcomingEmpty = "<b>Ближайших сроков нет</b>"

	// textZoneAlmaty names the Asia/Almaty zone; a zone without a name is shown by its offset.
	textZoneAlmaty = "Алматы"
)

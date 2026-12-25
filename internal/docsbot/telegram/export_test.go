package telegram

import (
	"log/slog"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Texts shared with the external tests: they assert on the same constants the bot
// renders, so a rewording does not break them.
const (
	BtnBack                  = btnBack
	BtnCancel                = btnCancel
	BtnConnectCloud          = btnConnectCloud
	BtnDisconnect            = btnDisconnect
	BtnExportAll             = btnExportAll
	BtnInlineOff             = btnInlineOff
	BtnInlineOn              = btnInlineOn
	BtnMyDocs                = btnMyDocs
	BtnReconnect             = btnReconnect
	BtnReupload              = btnReupload
	BtnCardOpenFolder        = btnCardOpenFolder
	BtnPickCategory          = btnPickCategory
	BtnCardSend              = btnCardSend
	BtnCardMore              = btnCardMore
	BtnToList                = btnToList
	BtnToCard                = btnToCard
	BtnRetryUpload           = btnRetryUpload
	BtnRetrySync             = btnRetrySync
	BtnToInbox               = btnToInbox
	BtnCheckCopies           = btnCheckCopies
	BtnCheckMore             = btnCheckMore
	BtnCheckRestart          = btnCheckRestart
	BtnCheckAgain            = btnCheckAgain
	TextCheckAllDone         = textCheckAllDone
	TextCheckChanged         = textCheckChanged
	TextCheckInterrupted     = textCheckInterrupted
	TextCheckNotConnected    = textCheckNotConnected
	TextCheckRunning         = textCheckRunning
	TextCheckUnknownHint     = textCheckUnknownHint
	ToastCheckRunning        = toastCheckRunning
	PluralDocumentFew        = pluralDocumentFew
	PluralDocumentMany       = pluralDocumentMany
	PluralDocumentOne        = pluralDocumentOne
	TextFeedbackAnswer       = textFeedbackAnswer
	TextFeedbackBlocked      = textFeedbackBlocked
	TextFeedbackCanceled     = textFeedbackCanceled
	TextFeedbackDelivered    = textFeedbackDelivered
	TextFeedbackFailed       = textFeedbackFailed
	TextFeedbackLimit        = textFeedbackLimit
	TextFeedbackNotDelivered = textFeedbackNotDelivered
	TextFeedbackNotFound     = textFeedbackNotFound
	TextFeedbackPrompt       = textFeedbackPrompt
	TextFeedbackSent         = textFeedbackSent
	TextFeedbackUnavailable  = textFeedbackUnavailable
	TextFeedbackUnsupported  = textFeedbackUnsupported
	BtnFeedback              = btnFeedback
	BtnReportProblem         = btnReportProblem
	TextAlbumDuplicates      = textAlbumDuplicates
	TextCatalogEmpty         = textCatalogEmpty
	TextCatalogTitle         = textCatalogTitle
	TextCategoryTitle        = textCategoryTitle
	TextConnectIntro         = textConnectIntro
	TextConnectLater         = textConnectLater
	TextDeletedRemoteKept    = textDeletedRemoteKept
	TextDeleteExpired        = textDeleteExpired
	TextDeleteWrongWord      = textDeleteWrongWord
	TextDriveConnected       = textDriveConnected
	TextFoundTitle           = textFoundTitle
	TextFoundMore            = textFoundMore
	TextFoundRange           = textFoundRange
	TextGone                 = textGone
	TextNoFailed             = textNoFailed
	TextNothingToTransfer    = textNothingToTransfer
	TextPrivacy              = textPrivacy
	TextRenamePrompt         = textRenamePrompt
	TextRetryQueued          = textRetryQueued
	TextSettingsOn           = textSettingsOn
	TextSettingsTotal        = textSettingsTotal
	TextStatusDone           = textStatusDone
	TextStatusProgress       = textStatusProgress
	TextSendFailed           = textSendFailed
	TextStorageMissing       = textStorageMissing
	TextStorageSyncing       = textStorageSyncing
	TextStorageTooLarge      = textStorageTooLarge
	TextUnsupported          = textUnsupported
	ToastNotRetryable        = toastNotRetryable
	BtnReminderAdd           = btnReminderAdd
	BtnReminderEdit          = btnReminderEdit
	BtnReminderOpenDoc       = btnReminderOpenDoc
	TextExpiryPrompt         = textExpiryPrompt
	TextExpiryFormat         = textExpiryFormat
	TextExpiryNoSuchDate     = textExpiryNoSuchDate
	TextExpiryPast           = textExpiryPast
	TextReminderLeadGone     = textReminderLeadGone
	TextReminderDue          = textReminderDue
	TextUpcomingTitle        = textUpcomingTitle
	TextUpcomingCount        = textUpcomingCount
)

// Cloud names by case, for the texts that take one through %s.
const (
	CloudGoogleNom = cloudGoogleNom
	CloudGoogleAcc = cloudGoogleAcc
	CloudGoogleLoc = cloudGoogleLoc
	CloudYandexNom = cloudYandexNom
	CloudYandexAcc = cloudYandexAcc
	CloudYandexLoc = cloudYandexLoc
)

// IconChatID and TagBell are icons as a screen carries them: the id on a button
// and the tag in a text.
var (
	IconChatID = mostEmoji[iconChat].id
	TagBell    = iconBell.tag()
)

// Screens is the adapter's way out on its own.
type Screens = screens

// NewScreens makes one over b.
func NewScreens(b *bot.Bot, log *slog.Logger, customEmoji bool) Screens {
	return screens{Sender: tg.NewSender(b, log), plain: !customEmoji}
}

// Glyphs is a screen's text with ordinary emoji in place of the custom ones.
func Glyphs(text string) string { return glyphs(text) }

// TextError is the generic error text.
const TextError = textError

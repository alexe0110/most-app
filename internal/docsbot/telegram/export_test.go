package telegram

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Texts shared with the external tests: they assert on the same constants the bot
// renders, so a rewording does not break them.
const (
	BtnCancel                = btnCancel
	BtnCloud                 = btnCloud
	BtnDeleteData            = btnDeleteData
	BtnHowItWorks            = btnHowItWorks
	BtnTurnInlineOff         = btnTurnInlineOff
	BtnTurnInlineOn          = btnTurnInlineOn
	BtnToCloud               = btnToCloud
	BtnToHelp                = btnToHelp
	BtnToSettings            = btnToSettings
	BtnUploadAll             = btnUploadAll
	TextCloudAccountUnknown  = textCloudAccountUnknown
	TextCloudConnect         = textCloudConnect
	TextCloudNoAccess        = textCloudNoAccess
	TextCloudOff             = textCloudOff
	TextCloudOn              = textCloudOn
	TextCloudRenew           = textCloudRenew
	TextFirstDoc             = textFirstDoc
	TextInlineOff            = textInlineOff
	TextInlineOn             = textInlineOn
	TextInlineWho            = textInlineWho
	TextMyData               = textMyData
	TextSettings             = textSettings
	ToastCopyElsewhere       = toastCopyElsewhere
	ToastCopyUnverified      = toastCopyUnverified
	ToastNothingToTransfer   = toastNothingToTransfer
	BtnConnectCloud          = btnConnectCloud
	BtnDisconnect            = btnDisconnect
	BtnExportAll             = btnExportAll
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
	TextCatalogCount         = textCatalogCount
	TextCatalogTitle         = textCatalogTitle
	TextCategoryEmpty        = textCategoryEmpty
	TextCategoryTitle        = textCategoryTitle
	TextConnectIntro         = textConnectIntro
	TextConnectLater         = textConnectLater
	TextDeletedRemoteKept    = textDeletedRemoteKept
	TextDeleteNotAsked       = textDeleteNotAsked
	TextDeleteWrongWord      = textDeleteWrongWord
	TextFoundTitle           = textFoundTitle
	TextFoundMore            = textFoundMore
	TextFoundRange           = textFoundRange
	TextGone                 = textGone
	TextPDFNamePrompt        = textPDFNamePrompt
	TextRenameFileName       = textRenameFileName
	TextRenamePrompt         = textRenamePrompt
	TextSettingsTotal        = textSettingsTotal
	TextStatusProgress       = textStatusProgress
	TextStatusRunning        = textStatusRunning
	TextSendFailed           = textSendFailed
	TextStorageMissing       = textStorageMissing
	TextStorageSyncing       = textStorageSyncing
	TextStorageTooLarge      = textStorageTooLarge
	TextUnsupported          = textUnsupported
	ToastNotRetryable        = toastNotRetryable
	ToastGone                = toastGone
	ToastDone                = toastDone
	ToastNothingToRetry      = toastNothingToRetry
	ToastCloudNotReady       = toastCloudNotReady
	BtnReminderAdd           = btnReminderAdd
	BtnReminderEdit          = btnReminderEdit
	BtnReminderOpenDoc       = btnReminderOpenDoc
	TextExpiryPrompt         = textExpiryPrompt
	TextExpiryFormat         = textExpiryFormat
	TextExpiryNoSuchDate     = textExpiryNoSuchDate
	TextExpiryPast           = textExpiryPast
	TextExpiryTooFar         = textExpiryTooFar
	TextReminderLeadGone     = textReminderLeadGone
	TextReminderDue          = textReminderDue
	TextUpcomingEmpty        = textUpcomingEmpty
	TextUpcomingTitle        = textUpcomingTitle
	TextUpcoming             = textUpcoming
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
	IconChatID = emoji.Chat.On(models.InlineKeyboardButton{}).IconCustomEmojiID
	TagBell    = emoji.Bell.Tag()
)

// WithWayBackClock sets the clock of what «К списку» needs.
func WithWayBackClock(now func() time.Time) Option {
	return func(d *docs) {
		d.origins = tg.NewTTLMap[originKey, string](originTTL, tg.MaxStoreEntries, now)
		d.searches = tg.NewTTLMap[originKey, string](originTTL, tg.MaxStoreEntries, now)
	}
}

// Glyphs is a screen's text with ordinary emoji in place of the custom ones.
func Glyphs(text string) string { return glyphs(text) }

// Labels are the button texts of a sent keyboard, with ordinary emoji in place
// of the custom ones.
func Labels(t *testing.T, markup string) []string {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(markup), &kb))
	return slices.Concat(labels(&kb)...)
}

// TextError is the generic error text.
const TextError = textError

// NewRenamesAt is NewRenames on a clock of the test.
func NewRenamesAt(now func() time.Time) *Renames {
	return &Renames{m: tg.NewTTLMap[int64, renameEntry](renameTTL, tg.MaxStoreEntries, now)}
}

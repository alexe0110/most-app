package docsbot

// FeedbackSource is where a feedback request started. Only these values reach the
// feedback_sent event.
type FeedbackSource string

// Feedback sources: the /feedback command, the /settings and /help buttons and
// the «Сообщить о проблеме» button under an error.
const (
	FeedbackCommand  FeedbackSource = "command"
	FeedbackSettings FeedbackSource = "settings"
	FeedbackHelp     FeedbackSource = "help"
	FeedbackError    FeedbackSource = "error"
)

// FeedbackRecord is one feedback request as it sits in the feedback chat: the
// header message and the copies of what the user wrote.
type FeedbackRecord struct {
	User       UserID
	ChatID     int64
	MessageIDs []int
}

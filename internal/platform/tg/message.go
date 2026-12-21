package tg

import "github.com/go-telegram/bot/models"

// IsPaymentService reports a service message about money already moved: a
// successful payment or a refund. m may be nil.
func IsPaymentService(m *models.Message) bool {
	return m != nil && (m.SuccessfulPayment != nil || m.RefundedPayment != nil)
}

// OtherMedia reports a message that carries media other than a photo or a
// file: voice, video, audio, a sticker, an animation, a contact, a location, a
// poll. An animation also carries a document, so a caller checks this before
// it takes a document for a file.
func OtherMedia(m *models.Message) bool {
	return m.Voice != nil || m.Video != nil || m.VideoNote != nil || m.Audio != nil ||
		m.Sticker != nil || m.Animation != nil || m.Contact != nil || m.Location != nil || m.Poll != nil
}

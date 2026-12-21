package tg

import (
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestOtherMedia(t *testing.T) {
	tests := []struct {
		name string
		m    models.Message
		want bool
	}{
		{"text", models.Message{Text: "hi"}, false},
		{"photo", models.Message{Photo: []models.PhotoSize{{FileID: "f"}}}, false},
		{"file", models.Message{Document: &models.Document{FileID: "d"}}, false},
		{"voice", models.Message{Voice: &models.Voice{FileID: "v"}}, true},
		{"video", models.Message{Video: &models.Video{FileID: "v"}}, true},
		{"video note", models.Message{VideoNote: &models.VideoNote{FileID: "v"}}, true},
		{"audio", models.Message{Audio: &models.Audio{FileID: "a"}}, true},
		{"sticker", models.Message{Sticker: &models.Sticker{FileID: "s"}}, true},
		{"animation, which also carries a document", models.Message{Animation: &models.Animation{FileID: "g"}, Document: &models.Document{FileID: "g"}}, true},
		{"contact", models.Message{Contact: &models.Contact{PhoneNumber: "1"}}, true},
		{"location", models.Message{Location: &models.Location{}}, true},
		{"poll", models.Message{Poll: &models.Poll{}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, OtherMedia(&tt.m))
		})
	}
}

func TestIsPaymentService(t *testing.T) {
	tests := []struct {
		name string
		m    *models.Message
		want bool
	}{
		{"no message", nil, false},
		{"text", &models.Message{Text: "hi"}, false},
		{"successful payment", &models.Message{SuccessfulPayment: &models.SuccessfulPayment{}}, true},
		{"refund", &models.Message{RefundedPayment: &models.RefundedPayment{}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, IsPaymentService(tt.m))
		})
	}
}

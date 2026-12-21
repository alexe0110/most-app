package telegram

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// The team reads only what the bot recorded about the picked payment.
func TestReceiptContext(t *testing.T) {
	paid := time.Date(2026, 12, 21, 23, 30, 0, 0, time.UTC)
	grant := stickerbot.Grant{Start: paid, End: paid.Add(stickerbot.ProPeriod)}
	pro := stickerbot.Receipt{ChargeID: "ch1", Product: stickerbot.ProProduct, Amount: 99, PaidAt: paid, Grant: grant}
	tests := []struct {
		name       string
		edit       func(*stickerbot.Receipt)
		wantLabel  string
		wantStatus string
	}{
		{name: "Pro granted", wantLabel: "Pro · 99 ⭐ · 21.12.2026", wantStatus: "Статус: Pro до 20.01.2027"},
		{
			name: "waiting for support", wantLabel: "Pro · 99 ⭐ · 21.12.2026", wantStatus: "Статус: ждёт поддержки (no_profile)",
			edit: func(r *stickerbot.Receipt) { r.Grant, r.Issue = stickerbot.Grant{}, stickerbot.IssueNoProfile },
		},
		{
			name: "refunded", wantLabel: "Pro · 99 ⭐ · 21.12.2026", wantStatus: "Статус: звёзды возвращены 25.12.2026",
			edit: func(r *stickerbot.Receipt) { r.RefundedAt = paid.Add(4 * 24 * time.Hour) },
		},
		{
			name: "a legacy charge", wantLabel: "99 ⭐ · 21.12.2026", wantStatus: "Статус: период Pro не записан",
			edit: func(r *stickerbot.Receipt) { r.Product, r.Grant = "", stickerbot.Grant{} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pro
			if tt.edit != nil {
				tt.edit(&r)
			}

			require.Equal(t, tt.wantLabel, receiptLabel(r))
			got := receiptContext(r)
			require.Contains(t, got, tt.wantStatus)
			require.Contains(t, got, "оплачен 21.12.2026")
			require.Contains(t, got, "Charge id: ch1")
		})
	}
}

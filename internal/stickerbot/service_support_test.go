package stickerbot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

const supportChat = int64(-1001)

var bystander = stickerbot.User{ID: "user-2", TgID: 202}

func TestService_RecordFeedback_retention(t *testing.T) {
	tests := []struct {
		name string
		user stickerbot.UserID
		age  time.Duration
		kept bool
	}{
		{"a link within the retention stays", alice.ID, stickerbot.FeedbackRetention - time.Hour, true},
		{"a link past the retention goes", alice.ID, stickerbot.FeedbackRetention + time.Hour, false},
		{"another user's old link goes too", bystander.ID, stickerbot.FeedbackRetention + time.Hour, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			e.repo.SeedFeedback(tt.user, e.clock().Add(-tt.age))

			require.NoError(t, e.svc.RecordFeedback(context.Background(), alice.ID, supportChat, []int{10, 11}))

			want := 1
			if tt.kept {
				want = 2
			}
			require.Len(t, e.repo.Feedbacks, want)
			last := e.repo.Feedbacks[len(e.repo.Feedbacks)-1]
			require.Equal(t, stickerbot.FeedbackRecord{User: alice.ID, ChatID: supportChat, MessageIDs: []int{10, 11}}, last.Record)
		})
	}
}

func TestService_CountFeedbackSince(t *testing.T) {
	ctx := context.Background()
	e := defaultEnv()
	e.repo.SeedFeedback(alice.ID, e.clock().Add(-2*time.Hour))
	require.NoError(t, e.svc.RecordFeedback(ctx, alice.ID, supportChat, []int{1, 2, 3}))
	require.NoError(t, e.svc.RecordFeedback(ctx, bystander.ID, supportChat, []int{4}))

	n, err := e.svc.CountFeedbackSince(ctx, alice.ID, e.clock().Add(-time.Hour))

	require.NoError(t, err)
	require.Equal(t, 1, n, "an album is one request; older and others' do not count")
}

func TestService_FeedbackAuthor(t *testing.T) {
	tests := []struct {
		name    string
		chat    int64
		msg     int
		deleted bool // alice deleted her data after writing
		want    int64
	}{
		{name: "the header leads to the author", chat: supportChat, msg: 10, want: alice.TgID},
		{name: "a copy leads to the author", chat: supportChat, msg: 11, want: alice.TgID},
		{name: "the same id in another chat is another message", chat: -7, msg: 10},
		{name: "an unknown message", chat: supportChat, msg: 99},
		{name: "a user who deleted their data is not found", chat: supportChat, msg: 10, deleted: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			e := defaultEnv()
			require.NoError(t, e.svc.RecordFeedback(ctx, alice.ID, supportChat, []int{10, 11}))
			if tt.deleted {
				deletedData(t, e)
			}

			got, err := e.svc.FeedbackAuthor(ctx, tt.chat, tt.msg)

			if tt.want == 0 {
				require.ErrorIs(t, err, stickerbot.ErrFeedbackNotFound)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestService_Receipts(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, e *env)
		want  []string // charge ids, newest first
	}{
		{name: "no payments", setup: func(*testing.T, *env) {}},
		{name: "newest first", setup: paidEach(alice, "a", "b", "c"), want: []string{"c", "b", "a"}},
		{
			name:  "at most MaxReceipts",
			setup: paidEach(alice, "a", "b", "c", "d", "e", "f"),
			want:  []string{"f", "e", "d", "c", "b"},
		},
		{name: "another user's are not listed", setup: paidEach(bystander, "b1"), want: nil},
		{
			name: "a deleted profile's stay unlinked",
			setup: func(t *testing.T, e *env) {
				paidEach(alice, "old")(t, e)
				deletedData(t, e)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			tt.setup(t, e)

			rs, err := e.svc.Receipts(context.Background(), alice)

			require.NoError(t, err)
			var got []string
			for _, r := range rs {
				got = append(got, r.ChargeID)
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func TestService_Receipt(t *testing.T) {
	pro := stickerbot.Receipt{
		ChargeID: "a", Product: stickerbot.ProProduct, Amount: stickerbot.ProPrice, PaidAt: clockStart,
		Grant: stickerbot.Grant{Start: clockStart, End: clockStart.Add(stickerbot.ProPeriod)},
	}
	five := stickerbot.Receipt{
		ChargeID: "a", Product: stickerbot.MosaicPackProduct, Amount: stickerbot.MosaicPackPrice, PaidAt: clockStart, Units: 5,
	}
	used, refund, unsettled := five, five, five
	used.Used = 2
	unsettled.Used, unsettled.Pending = 1, 1
	refund.Used, refund.RefundedAt = 1, clockStart
	tests := []struct {
		name    string
		setup   func(*testing.T, *env)
		user    stickerbot.User
		charge  string
		want    stickerbot.Receipt
		wantErr error
	}{
		{name: "the payer's own charge", setup: paidBy(alice, "a"), user: alice, charge: "a", want: pro},
		{name: "another user's charge", setup: paidBy(alice, "a"), user: bystander, charge: "a", wantErr: stickerbot.ErrNotFound},
		{name: "an unknown charge", setup: paidBy(alice, "a"), user: alice, charge: "zz", wantErr: stickerbot.ErrNotFound},
		{name: "mosaics, none used", setup: paidFive("a"), user: alice, charge: "a", want: five},
		{name: "mosaics, some used", setup: steps(paidFive("a"), mosaics(stickerbot.FreeMosaics+2)), user: alice, charge: "a", want: used},
		{
			name: "mosaics, one unsettled", setup: steps(paidFive("a"), mosaics(stickerbot.FreeMosaics+1), failed(context.DeadlineExceeded)),
			user: alice, charge: "a", want: unsettled,
		},
		{
			name: "mosaics, refunded", setup: steps(paidFive("a"), mosaics(stickerbot.FreeMosaics+1), refundedA),
			user: alice, charge: "a", want: refund,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			tt.setup(t, e)

			r, err := e.svc.Receipt(context.Background(), tt.user, tt.charge)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, r)
		})
	}
}

func TestService_supportStorageFails(t *testing.T) {
	down := errors.New("db down")
	tests := []struct {
		name   string
		method string
		call   func(e *env) error
	}{
		{"record", "RecordFeedback", func(e *env) error {
			return e.svc.RecordFeedback(context.Background(), alice.ID, supportChat, []int{1})
		}},
		{"count", "CountFeedbackSince", func(e *env) error {
			_, err := e.svc.CountFeedbackSince(context.Background(), alice.ID, clockStart)
			return err
		}},
		{"author", "FeedbackAuthor", func(e *env) error {
			_, err := e.svc.FeedbackAuthor(context.Background(), supportChat, 1)
			return err
		}},
		{"receipts", "Receipts", func(e *env) error {
			_, err := e.svc.Receipts(context.Background(), alice)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			e.repo.Fail(tt.method, down)

			require.ErrorIs(t, tt.call(e), down)
		})
	}
}

// paidEach settles a Pro charge of u for each id, a minute apart.
func paidEach(u stickerbot.User, charges ...string) func(t *testing.T, e *env) {
	return func(t *testing.T, e *env) {
		for _, c := range charges {
			paidBy(u, c)(t, e)
			e.advance(time.Minute)
		}
	}
}

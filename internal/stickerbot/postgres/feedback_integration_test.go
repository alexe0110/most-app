//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
)

const supportChat = int64(-100500)

// supportFixture is the stores of payment support over one database.
type supportFixture struct {
	fixture
	pool *pgxpool.Pool
	fb   *postgres.Feedback
}

func newSupportFixture(t *testing.T) supportFixture {
	t.Helper()
	pool := newPool(t)
	return supportFixture{
		fixture: fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)},
		pool:    pool, fb: postgres.NewFeedback(pool),
	}
}

// member makes a user and returns their id and Telegram id.
func (f supportFixture) member(t *testing.T) (stickerbot.UserID, int64) {
	t.Helper()
	tg := newTgID()
	id, err := f.users.Ensure(t.Context(), tg, "")
	require.NoError(t, err)
	return stickerbot.UserID(id), tg
}

// record stores a request of user with the retention cut far in the past.
func (f supportFixture) record(t *testing.T, user stickerbot.UserID, chat int64, ids ...int) error {
	t.Helper()
	rec := stickerbot.FeedbackRecord{User: user, ChatID: chat, MessageIDs: ids}
	return f.fb.RecordFeedback(t.Context(), rec, time.Now().Add(-10*stickerbot.FeedbackRetention))
}

// insertFeedbackAt stores a link made age ago.
func (f supportFixture) insertFeedbackAt(t *testing.T, user stickerbot.UserID, msgID int, age time.Duration) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(),
		`insert into stickers.feedback_messages (feedback_id, user_id, chat_id, chat_message_id, created_at)
		 values (gen_random_uuid(), $1, $2, $3, now() - make_interval(secs => $4))`,
		string(user), supportChat, msgID, age.Seconds())
	require.NoError(t, err)
}

func TestFeedback_authorByMessage(t *testing.T) {
	f := newSupportFixture(t)
	ctx := t.Context()
	u, tg := f.member(t)
	require.NoError(t, f.record(t, u, supportChat, 10, 11, 12))

	for _, id := range []int{10, 11, 12} {
		got, err := f.fb.FeedbackAuthor(ctx, supportChat, id)
		require.NoError(t, err)
		require.Equal(t, tg, got, "the header and the copies all lead to the author")
	}
	_, err := f.fb.FeedbackAuthor(ctx, supportChat, 99)
	require.ErrorIs(t, err, stickerbot.ErrFeedbackNotFound)
	_, err = f.fb.FeedbackAuthor(ctx, -1, 10)
	require.ErrorIs(t, err, stickerbot.ErrFeedbackNotFound, "the same id in another chat is another message")
}

func TestFeedback_messageIDIsUniquePerChat(t *testing.T) {
	f := newSupportFixture(t)
	a, _ := f.member(t)
	b, _ := f.member(t)
	require.NoError(t, f.record(t, a, supportChat, 1))

	require.Error(t, f.record(t, b, supportChat, 1), "a taken message id cannot point at another user")
	require.NoError(t, f.record(t, b, -7, 1), "the same id in another chat is free")
}

func TestFeedback_countRequestsNotMessages(t *testing.T) {
	f := newSupportFixture(t)
	user, _ := f.member(t)
	other, _ := f.member(t)
	require.NoError(t, f.record(t, user, supportChat, 1, 2, 3, 4))
	require.NoError(t, f.record(t, user, supportChat, 5, 6))
	require.NoError(t, f.record(t, other, supportChat, 7, 8))
	f.insertFeedbackAt(t, user, 9, 2*time.Hour)

	got, err := f.fb.CountFeedbackSince(t.Context(), user, time.Now().Add(-time.Hour))

	require.NoError(t, err)
	require.Equal(t, 2, got, "an album is one request; older and others' do not count")
}

// Deleting the user's data drops their links: a staff reply finds nobody, and
// looking does not bring the profile back.
func TestFeedback_deletedUser(t *testing.T) {
	f := newSupportFixture(t)
	ctx := t.Context()
	u, tg := f.member(t)
	require.NoError(t, f.record(t, u, supportChat, 10))

	require.NoError(t, f.repo.DeleteUserData(ctx, u))

	_, err := f.fb.FeedbackAuthor(ctx, supportChat, 10)
	require.ErrorIs(t, err, stickerbot.ErrFeedbackNotFound)
	var links int
	require.NoError(t, f.pool.QueryRow(ctx, `select count(*) from stickers.feedback_messages`).Scan(&links))
	require.Zero(t, links)
	_, found, err := f.users.Lookup(ctx, tg)
	require.NoError(t, err)
	require.False(t, found, "no profile is recreated")
}

// Each request deletes the links past the retention, anyone's, in its own
// transaction; a failed insert deletes nothing.
func TestFeedback_retention(t *testing.T) {
	f := newSupportFixture(t)
	ctx := t.Context()
	user, _ := f.member(t)
	other, _ := f.member(t)
	f.insertFeedbackAt(t, user, 1, stickerbot.FeedbackRetention+time.Hour)
	f.insertFeedbackAt(t, other, 2, stickerbot.FeedbackRetention+time.Hour)
	f.insertFeedbackAt(t, user, 3, stickerbot.FeedbackRetention-time.Hour)
	expired := time.Now().Add(-stickerbot.FeedbackRetention)
	ids := func() []int {
		rows, err := f.pool.Query(ctx, `select chat_message_id::int from stickers.feedback_messages order by 1`)
		require.NoError(t, err)
		defer rows.Close()
		var out []int
		for rows.Next() {
			var id int
			require.NoError(t, rows.Scan(&id))
			out = append(out, id)
		}
		require.NoError(t, rows.Err())
		return out
	}

	err := f.fb.RecordFeedback(ctx, stickerbot.FeedbackRecord{User: user, ChatID: supportChat, MessageIDs: []int{3}}, expired)
	require.Error(t, err, "the id is taken")
	require.Equal(t, []int{1, 2, 3}, ids(), "a failed request purges nothing")

	err = f.fb.RecordFeedback(ctx, stickerbot.FeedbackRecord{User: user, ChatID: supportChat, MessageIDs: []int{4}}, expired)
	require.NoError(t, err)
	require.Equal(t, []int{3, 4}, ids())
}

// Payment support lists only the payments linked to the user; a deleted
// profile's stay unlinked and never show to a later one.
func TestReceipts_scopedToUser(t *testing.T) {
	f := newSupportFixture(t)
	ctx := t.Context()
	u, tg := f.member(t)
	other, otherTg := f.member(t)
	pay := func(user stickerbot.UserID, payer int64, charge string, daysAgo int) {
		_, err := f.repo.AddPayment(ctx, stickerbot.Payment{
			User: user, TgUserID: payer, ChargeID: charge, Payload: "p",
			Amount: stickerbot.ProPrice, Product: stickerbot.ProProduct,
		}, stickerbot.ProPeriod, time.Now())
		require.NoError(t, err)
		_, err = f.pool.Exec(ctx, `update stickers.payments set created_at = now() - make_interval(days => $2) where charge_id = $1`,
			charge, daysAgo)
		require.NoError(t, err)
	}
	charge := uniqueName("ch")
	for i := range 6 {
		pay(u, tg, charge+string(rune('a'+i)), 10-i)
	}
	pay(other, otherTg, charge+"x", 0)

	rs, err := f.repo.Receipts(ctx, u, stickerbot.MaxReceipts)
	require.NoError(t, err)
	var got []string
	for _, r := range rs {
		got = append(got, r.ChargeID)
	}
	require.Equal(t, []string{charge + "f", charge + "e", charge + "d", charge + "c", charge + "b"}, got, "newest first, at most 5")
	require.Equal(t, stickerbot.ProProduct, rs[0].Product)
	require.Equal(t, stickerbot.ProPrice, rs[0].Amount)
	require.WithinDuration(t, time.Now().AddDate(0, 0, -5), rs[0].PaidAt, time.Minute)
	require.False(t, rs[0].Grant.IsZero())

	r, err := f.repo.Receipt(ctx, u, charge+"a")
	require.NoError(t, err)
	require.Equal(t, charge+"a", r.ChargeID)
	_, err = f.repo.Receipt(ctx, u, charge+"x")
	require.ErrorIs(t, err, stickerbot.ErrNotFound, "another user's charge")

	require.NoError(t, f.repo.DeleteUserData(ctx, u))
	again, err := f.users.Ensure(ctx, tg, "")
	require.NoError(t, err)
	rs, err = f.repo.Receipts(ctx, stickerbot.UserID(again), stickerbot.MaxReceipts)
	require.NoError(t, err)
	require.Empty(t, rs, "the deleted profile's payments do not reattach")
	_, err = f.repo.Receipt(ctx, stickerbot.UserID(again), charge+"a")
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

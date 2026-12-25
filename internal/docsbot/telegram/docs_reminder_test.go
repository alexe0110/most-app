package telegram_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// serviceToday is today in the zone the service uses by default; the harness
// runs on the real clock, so the dates of these tests are relative to it.
func serviceToday() time.Time {
	loc, err := time.LoadLocation("Asia/Almaty")
	if err != nil {
		loc = time.FixedZone("UTC+5", 5*60*60)
	}
	y, m, d := time.Now().In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// leapAhead is 29 February of the next leap year after this one, and a common
// year after this one.
func leapAhead() (leap, common int) {
	y := serviceToday().Year() + 1
	for ; ; y++ {
		if time.Date(y, time.February, 29, 0, 0, 0, 0, time.UTC).Day() == 29 {
			leap = y
			break
		}
		common = y
	}
	if common == 0 {
		common = leap + 1
	}
	return leap, common
}

// reminderBot is the harness with one saved document whose card is message 7.
func reminderBot(t *testing.T) (*bot.Bot, *capture, *docsbottest.FakeRepo, docsbot.Document) {
	t.Helper()
	b, sent, repo := newBot(t)
	doc := seedPassport(repo, "Паспорт", "u1")
	return b, sent, repo, doc
}

// exampleDate is the date the prompts show the format with.
func exampleDate() string { return fmt.Sprintf("31.12.%d", serviceToday().Year()+1) }

// The whole path: «Указать срок» asks for the date, wrong dates get their hint
// and the prompt keeps waiting, a good one offers the leads, a lead saves the
// reminder and the card shows it; «Срок и напоминание» then opens the reminder
// screen, where the lead and the date can change and the reminder can go.
func TestReminder_addInspectChangeRemove(t *testing.T) {
	b, sent, repo, doc := reminderBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	id := string(doc.ID)
	today := serviceToday()
	leap, common := leapAhead()
	leapDay := fmt.Sprintf("29.02.%d", leap)

	b.ProcessUpdate(ctx, dataCallback("d:m:"+id))
	require.Contains(t, last(sent.editMarkups), telegram.BtnReminderAdd)
	require.Contains(t, last(sent.editMarkups), "d:rm:"+id)

	b.ProcessUpdate(ctx, dataCallback("d:rm:"+id))
	require.Equal(t, fmt.Sprintf(telegram.TextExpiryPrompt, exampleDate()), last(sent.edits))
	require.Contains(t, last(sent.editMarkups), "d:rnc:"+id, "«Отмена»")

	for _, tt := range []struct{ text, hint string }{
		{"завтра", fmt.Sprintf(telegram.TextExpiryFormat, exampleDate())},
		{fmt.Sprintf("31.02.%d", common), telegram.TextExpiryNoSuchDate},
		{fmt.Sprintf("29.02.%d", common), telegram.TextExpiryNoSuchDate},
		{today.Format("02.01.2006"), telegram.TextExpiryPast},
		{today.AddDate(0, 0, -1).Format("02.01.2006"), telegram.TextExpiryPast},
		{today.AddDate(docsbot.MaxExpiryYears, 0, 1).Format("02.01.2006"), fmt.Sprintf(telegram.TextExpiryTooFar, docsbot.MaxExpiryYears)},
	} {
		b.ProcessUpdate(ctx, textUpdateID(50, tt.text))
		require.Equal(t, tt.hint, last(sent.edits), tt.text)
		require.Equal(t, 7, sent.editIDs[len(sent.editIDs)-1], "the prompt message shows the hint")
	}
	require.Empty(t, repo.Reminders.Scheduled(), "nothing saved yet")

	b.ProcessUpdate(ctx, textUpdateID(51, leapDay))
	require.Equal(t, "🔔 <b>Когда напомнить?</b>\nСрок действия — "+leapDay+"\nНапомню в 10:00 по Алматы.", telegram.Glyphs(last(sent.edits)))
	leads := last(sent.editMarkups)
	require.Contains(t, leads, fmt.Sprintf("За 30 дней · 30.01.%d", leap))
	require.Contains(t, leads, "В день срока · "+leapDay)
	require.Contains(t, leads, fmt.Sprintf("d:rms:%s:%d0229:30", id, leap))

	b.ProcessUpdate(ctx, dataCallback(fmt.Sprintf("d:rms:%s:%d0229:30", id, leap)))
	quote := "<blockquote>📅 <b>Действует до " + leapDay + "</b>\n🔔 Напомню %s в 10:00 (Алматы)</blockquote>"
	require.Equal(t, "🪪 <b>Паспорт</b>\nПаспорт и ID\n\n"+fmt.Sprintf(quote, fmt.Sprintf("30.01.%d", leap))+"\n\n☁️ Telegram", telegram.Glyphs(last(sent.edits)))
	first, ok := repo.Reminders.Get(doc.ID)
	require.True(t, ok)
	require.Equal(t, 30, first.LeadDays)

	b.ProcessUpdate(ctx, dataCallback("d:m:"+id))
	require.Contains(t, last(sent.editMarkups), telegram.BtnReminderEdit)
	b.ProcessUpdate(ctx, dataCallback("d:rm:"+id))
	require.Equal(t, "🪪 <b>Паспорт</b>\n\n"+fmt.Sprintf(quote, fmt.Sprintf("30.01.%d", leap)), telegram.Glyphs(last(sent.edits)))
	screen := last(sent.editMarkups)
	for _, data := range []string{"d:rmd:" + id, fmt.Sprintf("d:rml:%s:%d0229", id, leap), "d:rmx:" + id, "d:cb:" + id} {
		require.Contains(t, screen, data)
	}

	b.ProcessUpdate(ctx, dataCallback(fmt.Sprintf("d:rml:%s:%d0229", id, leap)))
	b.ProcessUpdate(ctx, dataCallback(fmt.Sprintf("d:rms:%s:%d0229:7", id, leap)))
	require.Contains(t, telegram.Glyphs(last(sent.edits)), fmt.Sprintf(quote, fmt.Sprintf("22.02.%d", leap)))
	second, _ := repo.Reminders.Get(doc.ID)
	require.Greater(t, second.Version, first.Version, "an edit is a new version")

	b.ProcessUpdate(ctx, dataCallback("d:rmd:"+id))
	require.Equal(t, fmt.Sprintf(telegram.TextExpiryPrompt, exampleDate()), last(sent.edits))
	b.ProcessUpdate(ctx, textUpdateID(52, fmt.Sprintf("31.12.%d", leap)))
	b.ProcessUpdate(ctx, dataCallback("d:cb:"+id)) // «Отмена» on the leads
	require.Contains(t, telegram.Glyphs(last(sent.edits)), fmt.Sprintf(quote, fmt.Sprintf("22.02.%d", leap)), "cancel keeps the reminder")

	b.ProcessUpdate(ctx, dataCallback("d:rmx:"+id))
	require.Equal(t, "🪪 <b>Паспорт</b>\nПаспорт и ID\n\n☁️ Telegram", telegram.Glyphs(last(sent.edits)))
	_, ok = repo.Reminders.Get(doc.ID)
	require.False(t, ok)
}

// «Отмена» on the date prompt puts the card back and the next text is a search.
func TestReminder_cancelPrompt(t *testing.T) {
	b, sent, repo, doc := reminderBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:rm:"+string(doc.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:rnc:"+string(doc.ID)))
	require.Equal(t, "🪪 <b>Паспорт</b>\nПаспорт и ID\n\n☁️ Telegram", telegram.Glyphs(last(sent.edits)))

	b.ProcessUpdate(ctx, textUpdate(fmt.Sprintf("31.12.%d", serviceToday().Year()+1)))
	require.Empty(t, repo.Reminders.Scheduled())
	require.Contains(t, last(sent.texts), "Ничего не нашёл", "a search")
}

// One text prompt at a time: arming the date prompt ends a rename and back.
func TestReminder_promptAndRenameDoNotMix(t *testing.T) {
	date := fmt.Sprintf("31.12.%d", serviceToday().Year()+1)
	tests := []struct {
		name      string
		presses   []string
		wantTitle string
		wantLeads bool
	}{
		{"rename after the date prompt", []string{"d:rm:", "d:rn:"}, date, false},
		{"date prompt after rename", []string{"d:rn:", "d:rm:"}, "Паспорт", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo, doc := reminderBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for _, p := range tt.presses {
				b.ProcessUpdate(ctx, dataCallback(p+string(doc.ID)))
			}

			b.ProcessUpdate(ctx, textUpdateID(50, date))

			require.Equal(t, tt.wantTitle, repo.Docs[doc.ID].Title)
			require.Equal(t, tt.wantLeads, has(sent.edits, "Когда напомнить?"))
		})
	}
}

// Old buttons carry everything they need, so they work after a restart; time
// that passed since they were drawn is checked again.
func TestReminder_staleButtons(t *testing.T) {
	tomorrow := serviceToday().AddDate(0, 0, 1)
	yesterday := serviceToday().AddDate(0, 0, -1)
	tests := []struct {
		name string
		data func(repo *docsbottest.FakeRepo, id string) string
		want string
	}{
		{"a month ahead of tomorrow has passed", func(_ *docsbottest.FakeRepo, id string) string {
			return "d:rms:" + id + ":" + tomorrow.Format("20060102") + ":30"
		}, telegram.TextReminderLeadGone},
		{"a lead nobody offers", func(_ *docsbottest.FakeRepo, id string) string {
			return "d:rms:" + id + ":" + tomorrow.Format("20060102") + ":5"
		}, telegram.TextReminderLeadGone},
		{"the date is past now", func(_ *docsbottest.FakeRepo, id string) string {
			return "d:rms:" + id + ":" + yesterday.Format("20060102") + ":0"
		}, telegram.TextExpiryPast},
		{"the leads of a past date", func(_ *docsbottest.FakeRepo, id string) string {
			return "d:rml:" + id + ":" + yesterday.Format("20060102")
		}, telegram.TextExpiryPast},
		{"a deleted document", func(*docsbottest.FakeRepo, string) string {
			return "d:rms:missing:" + tomorrow.Format("20060102") + ":0"
		}, telegram.TextGone},
		{"the reminder of a deleted document", func(*docsbottest.FakeRepo, string) string { return "d:rm:missing" }, telegram.TextGone},
		{"the reminder's button for someone else's document", func(repo *docsbottest.FakeRepo, _ string) string {
			foreign := repo.Seed(docsbot.Document{UserID: "someone-else", Status: docsbot.StatusSaved, Title: "Чужой"})
			return "d:oc:" + string(foreign.ID)
		}, telegram.TextGone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo, doc := reminderBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, dataCallback(tt.data(repo, string(doc.ID))))

			require.Contains(t, last(sent.edits), tt.want)
			require.Empty(t, repo.Reminders.Scheduled())
		})
	}
}

// /list shows «Сроки · N»; the page lists the expiries with their dates and
// opens a card that leads back to it.
func TestReminder_upcomingList(t *testing.T) {
	b, sent, repo, doc := reminderBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	expires := serviceToday().AddDate(1, 0, 0)

	b.ProcessUpdate(ctx, commandUpdate("list"))
	require.NotContains(t, last(sent.markups), "d:rmu", "no expiries, no row")
	b.ProcessUpdate(ctx, dataCallback("d:rmu")) // the button of an older catalog
	require.Contains(t, last(sent.edits), telegram.TextUpcomingEmpty)
	require.Equal(t, []string{"d:lb"}, buttonDatas(t, last(sent.editMarkups)))

	b.ProcessUpdate(ctx, dataCallback("d:rms:"+string(doc.ID)+":"+expires.Format("20060102")+":0"))
	require.Len(t, repo.Reminders.Scheduled(), 1)
	b.ProcessUpdate(ctx, commandUpdate("list"))
	require.Contains(t, last(sent.markups), fmt.Sprintf(telegram.TextCatalogCount, telegram.TextUpcoming, 1))
	require.Contains(t, last(sent.markups), "d:rmu")

	b.ProcessUpdate(ctx, dataCallback("d:rmu"))
	require.Equal(t, "📅 "+telegram.TextUpcomingTitle, telegram.Glyphs(last(sent.edits)))
	require.Contains(t, last(sent.editMarkups), expires.Format("02.01.2006")+" · Паспорт")
	require.Contains(t, last(sent.editMarkups), "d:oc:"+string(doc.ID)+":u")

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":u"))
	require.Contains(t, last(sent.editMarkups), `"callback_data":"d:rmu"`, "back to the expiries")
}

func TestReminder_closedDoesNotClaimDelivery(t *testing.T) {
	b, sent, repo, doc := reminderBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	date := serviceToday().AddDate(1, 0, 0).Format("20060102")
	b.ProcessUpdate(ctx, dataCallback("d:rms:"+string(doc.ID)+":"+date+":0"))
	r, ok := repo.Reminders.Get(doc.ID)
	require.True(t, ok)
	closed, err := repo.Reminders.MarkReminderSent(ctx, doc.UserID, doc.ID, r.Version, time.Now())
	require.NoError(t, err)
	require.True(t, closed)

	b.ProcessUpdate(ctx, dataCallback("d:rm:"+string(doc.ID)))
	require.Contains(t, last(sent.edits), "Время напоминания прошло.")
	require.Contains(t, last(sent.editMarkups), "d:rml:"+string(doc.ID))

	b.ProcessUpdate(ctx, dataCallback("d:rmu"))
	require.Equal(t, []string{"d:oc:" + string(doc.ID) + ":u"}, listed(last(sent.editMarkups)), "its expiry is still ahead")
}

// A title is user text: the reminder screen escapes it, so its tags are not
// read, and the upcoming list shows it as a bounded button label.
func TestReminder_titleWithMarkupIsEscaped(t *testing.T) {
	b, sent, repo := newBot(t)
	title := "<b>Паспорт</b> & <i>\x07" + strings.Repeat("я", 300)
	doc := seedPassport(repo, title, "u1")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	expires := serviceToday().AddDate(1, 0, 0)

	b.ProcessUpdate(ctx, dataCallback("d:rms:"+string(doc.ID)+":"+expires.Format("20060102")+":0"))
	b.ProcessUpdate(ctx, dataCallback("d:rm:"+string(doc.ID)))
	require.Contains(t, last(sent.edits), "<b>&lt;b&gt;Паспорт&lt;/b&gt; &amp; &lt;i&gt;")
	require.Equal(t, "HTML", last(sent.editModes))

	b.ProcessUpdate(ctx, dataCallback("d:rmu"))
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(last(sent.editMarkups)), &kb))
	require.LessOrEqual(t, len([]rune(kb.InlineKeyboard[0][0].Text)), 35)
	require.True(t, strings.Contains(kb.InlineKeyboard[0][0].Text, "<b>Паспорт"), "a label is plain text")
}

// Pressing a leads button twice, or one for a document deleted meanwhile,
// schedules once and never fails the chat.
func TestReminder_doublePressSchedulesOnce(t *testing.T) {
	b, sent, repo, doc := reminderBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	expires := serviceToday().AddDate(1, 0, 0)
	set := "d:rms:" + string(doc.ID) + ":" + expires.Format("20060102") + ":30"

	b.ProcessUpdate(ctx, dataCallback(set))
	b.ProcessUpdate(ctx, dataCallback(set))

	first, ok := repo.Reminders.Get(doc.ID)
	require.True(t, ok)
	require.Equal(t, expires.Day(), first.ExpiresOn.Day)
	require.NotEmpty(t, sent.edits)
	require.NotContains(t, last(sent.edits), "Что-то пошло не так")
}

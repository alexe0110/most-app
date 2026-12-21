package feedback

import (
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestAccepts(t *testing.T) {
	tests := []struct {
		name string
		m    models.Message
		want bool
	}{
		{"text", models.Message{Text: "hi"}, true},
		{"photo", models.Message{Photo: []models.PhotoSize{{FileID: "f"}}}, true},
		{"photo with a caption", models.Message{Photo: []models.PhotoSize{{FileID: "f"}}, Caption: "look"}, true},
		{"file", models.Message{Document: &models.Document{FileID: "d"}}, true},
		{"voice", models.Message{Voice: &models.Voice{FileID: "v"}}, false},
		{"video", models.Message{Video: &models.Video{FileID: "v"}}, false},
		{"video note", models.Message{VideoNote: &models.VideoNote{FileID: "v"}}, false},
		{"audio", models.Message{Audio: &models.Audio{FileID: "a"}}, false},
		{"sticker", models.Message{Sticker: &models.Sticker{FileID: "s"}}, false},
		{"animation, which also carries a document", models.Message{Animation: &models.Animation{FileID: "g"}, Document: &models.Document{FileID: "g"}}, false},
		{"contact", models.Message{Contact: &models.Contact{PhoneNumber: "1"}}, false},
		{"location", models.Message{Location: &models.Location{}}, false},
		{"poll", models.Message{Poll: &models.Poll{}}, false},
		{"nothing to read", models.Message{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, accepts(&tt.m))
		})
	}
}

func TestDesk_OnMessage_refusalKeepsTheMode(t *testing.T) {
	e := newEnv(t, supportChat)
	e.start()

	e.message(userVoice(70, ""))
	require.Equal(t, []string{"100: prompt", "100: unsupported"}, e.api.sent())
	require.Empty(t, e.api.copies())

	e.message(userText(71, "in words then"))
	require.Equal(t, []string{"-1001<-100:71"}, e.api.copies(), "the mode survived the refusal")
	require.False(t, e.message(userText(72, "and again")), "one request per prompt")
}

func TestDesk_album(t *testing.T) {
	photo := func(id int) *models.Update { return userPhoto(id, "alb", "") }
	tests := []struct {
		name       string
		parts      []*models.Update
		wantCopies []string
		wantSent   string // the last message to the user
		wantIDs    []int  // the links recorded for the request
		wantMode   bool   // the mode is given back
	}{
		{
			name:  "parts out of order are one request, ids ascending",
			parts: []*models.Update{photo(63), photo(61), photo(62)}, wantCopies: []string{"-1001<-100:[61,62,63]"},
			wantSent: "100: sent", wantIDs: []int{headerID, copyID, copyID + 1, copyID + 2},
		},
		{
			name: "parts beyond the size of an album are left out",
			parts: []*models.Update{
				photo(1), photo(2), photo(3), photo(4), photo(5), photo(6), photo(7), photo(8), photo(9), photo(10), photo(11), photo(12),
			},
			wantCopies: []string{"-1001<-100:[1,2,3,4,5,6,7,8,9,10]"}, wantSent: "100: sent",
			wantIDs: []int{headerID, copyID, copyID + 1, copyID + 2, copyID + 3, copyID + 4, copyID + 5, copyID + 6, copyID + 7, copyID + 8, copyID + 9},
		},
		{
			name:  "a part the desk does not take refuses the whole album",
			parts: []*models.Update{photo(80), userVoice(81, "alb")}, wantSent: "100: unsupported", wantMode: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, supportChat)
			e.start()

			for _, u := range tt.parts {
				require.True(t, e.message(u))
			}
			require.Empty(t, e.api.copies(), "nothing goes before the parts stop coming")
			e.timer.fire()

			require.Equal(t, tt.wantCopies, e.api.copies())
			sent := e.api.sent()
			require.Equal(t, tt.wantSent, sent[len(sent)-1])
			require.Equal(t, 1, strings.Count(strings.Join(sent, "\n"), tt.wantSent), "answered once: %q", sent)
			require.Equal(t, len(tt.wantCopies), strings.Count(strings.Join(sent, "\n"), "-1001: header"), "a header per request")
			var ids [][]int
			for _, r := range e.store.snapshot() {
				ids = append(ids, r.ids)
			}
			if tt.wantIDs == nil {
				require.Empty(t, ids)
			} else {
				require.Equal(t, [][]int{tt.wantIDs}, ids, "one request")
			}
			require.Equal(t, tt.wantMode, e.desk.Owns(userText(90, "next")))
		})
	}
}

func TestDesk_albumParts(t *testing.T) {
	t.Run("parts handled concurrently are one request", func(t *testing.T) {
		e := newEnv(t, supportChat)
		e.start()

		var wg sync.WaitGroup
		for _, id := range []int{64, 61, 63, 62, 65} {
			wg.Go(func() { e.message(userPhoto(id, "alb", "")) })
		}
		wg.Wait()
		e.timer.fire()

		require.Equal(t, []string{"-1001<-100:[61,62,63,64,65]"}, e.api.copies())
		require.Len(t, e.store.snapshot(), 1)
		require.Equal(t, []string{testUser + ":command"}, e.tracker.snapshot())
	})
	t.Run("a late part reaches the team as its own request", func(t *testing.T) {
		e := newEnv(t, supportChat)
		e.start()
		e.message(userPhoto(61, "alb", ""))
		e.timer.fire()

		require.True(t, e.message(userPhoto(62, "alb", "")), "the album still owns it")
		e.timer.fire()

		require.Equal(t, []string{"-1001<-100:61", "-1001<-100:62"}, e.api.copies())
	})
	t.Run("a second album needs a new prompt", func(t *testing.T) {
		e := newEnv(t, supportChat)
		e.start()
		e.message(userPhoto(61, "one", ""))
		e.timer.fire()

		require.False(t, e.message(userPhoto(70, "two", "")), "the bot handles it as usual")
	})
}

func TestDesk_claimGroup(t *testing.T) {
	e := newEnv(t, supportChat)

	_, ok := e.desk.claimGroup(userChat, "alb")
	require.False(t, ok, "no mode, no album")

	e.start()
	first, ok := e.desk.claimGroup(userChat, "alb")
	require.True(t, ok)
	require.Equal(t, "command", first.Source)
	require.Zero(t, e.desk.pending.Len(), "the album took the mode from the user")

	again, ok := e.desk.claimGroup(userChat, "alb")
	require.True(t, ok, "a later part finds the album")
	require.Equal(t, first, again)
	_, ok = e.desk.claimGroup(userChat, "other")
	require.False(t, ok, "another album of the user finds nothing")
}

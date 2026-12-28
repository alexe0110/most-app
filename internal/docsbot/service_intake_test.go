package docsbot_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

func TestService_Receive_normalizesTitle(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	in := incoming("norm")
	in.Title = " a\nb\t"
	reply, err := svc.Receive(t.Context(), in)
	require.NoError(t, err)
	require.Equal(t, "a b", reply.(docsbot.NeedCategory).Doc.Title)

	in = incoming("blank")
	in.Title = "\n \n"
	reply, err = svc.Receive(t.Context(), in)
	require.NoError(t, err)
	require.Empty(t, reply.(docsbot.NeedCategory).Doc.Title, "blank stays empty: the default title is set on save")
}

func TestService_Receive_capsLongTitle(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	in := incoming("long")
	in.Title = strings.Repeat("я", docsbot.MaxTitleRunes+50)
	reply, err := svc.Receive(t.Context(), in)
	require.NoError(t, err)
	require.Len(t, []rune(reply.(docsbot.NeedCategory).Doc.Title), docsbot.MaxTitleRunes)
}

func TestService_TitleAlbum(t *testing.T) {
	tests := []struct {
		name    string
		caption string
		want    []string // titles in arrival order; the numbers follow the given one: c, a, b
		other   string   // title of the document of another album
	}{
		{"numbered in the given order", "Отпуск", []string{"Отпуск (2)", "Отпуск (3)", "Отпуск (1)"}, "keep"},
		{"caption is normalized", "  Отпуск\n2026 ", []string{"Отпуск 2026 (2)", "Отпуск 2026 (3)", "Отпуск 2026 (1)"}, "keep"},
		{"blank caption changes nothing", " \n ", []string{"a", "b", "c"}, "keep"},
		{
			"long caption leaves room for the number",
			strings.Repeat("я", docsbot.MaxTitleRunes+10),
			[]string{
				strings.Repeat("я", docsbot.MaxTitleRunes-5) + " (2)",
				strings.Repeat("я", docsbot.MaxTitleRunes-5) + " (3)",
				strings.Repeat("я", docsbot.MaxTitleRunes-5) + " (1)",
			},
			"keep",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			var docs []docsbot.Document
			for _, title := range []string{"a", "b", "c"} {
				docs = append(docs, repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", Title: title}))
			}
			other := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "other", Title: tt.other})
			saved := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, MediaGroupID: "alb", Title: "saved"})
			svc, _ := edgeService(repo, docsbottest.FakeStorage{})

			require.NoError(t, svc.TitleAlbum(t.Context(), user, "alb", tt.caption, []docsbot.Document{other, docs[2], saved, docs[0], docs[1]}))

			var got []string
			for _, d := range docs {
				got = append(got, repo.Docs[d.ID].Title)
			}
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.other, repo.Docs[other.ID].Title, "another album is untouched")
			require.Equal(t, "saved", repo.Docs[saved.ID].Title, "a saved document is untouched")
		})
	}
}

// A scan without a caption is dated by the user's day, not by that of UTC.
func TestService_AlbumPDFTitle(t *testing.T) {
	lateEvening := time.Date(2026, 11, 9, 22, 30, 0, 0, time.UTC)
	almaty := time.FixedZone("UTC+5", 5*60*60)
	tests := []struct {
		name, caption string
		loc           *time.Location
		want          string
	}{
		{"no caption, the next day by the service's clock", "", almaty, "Скан 10.11.2026"},
		{"no caption, UTC", "", time.UTC, "Скан 09.11.2026"},
		{"a blank caption", " \n\t", almaty, "Скан 10.11.2026"},
		{"a caption", " Договор  аренды\n", almaty, "Договор аренды"},
		{"a long caption", strings.Repeat("я", 300), almaty, strings.Repeat("я", docsbot.MaxTitleRunes)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := docsbottest.NewService(docsbottest.NewFakeRepo(), docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, nil, nil, nil, nil,
				docsbot.WithClock(func() time.Time { return lateEvening }), docsbot.WithLocation(tt.loc))

			require.Equal(t, tt.want, svc.AlbumPDFTitle(tt.caption))
		})
	}
}

func TestService_TitleAlbum_failureIsReturned(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.NumberErr = errors.New("db down")
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	require.ErrorIs(t, svc.TitleAlbum(t.Context(), user, "alb", "Отпуск", []docsbot.Document{{ID: "a"}}), repo.NumberErr)
}

// The numbered titles keep the extensions that nothing else tells.
func TestService_TitleAlbum_keepsExtensions(t *testing.T) {
	const unknown = "application/octet-stream"
	repo := docsbottest.NewFakeRepo()
	var docs []docsbot.Document
	for _, d := range []docsbot.Document{
		{Title: "Письмо.p7s", MIME: unknown}, {Title: "Договор", MIME: "application/pdf"}, {Title: "Выписка.csv", MIME: "text/plain"}, {Title: "backup.tar.gz", MIME: "application/gzip"},
	} {
		d.UserID, d.Status, d.MediaGroupID, d.Kind = user, docsbot.StatusPending, "alb", docsbot.KindDocument
		docs = append(docs, repo.Seed(d))
	}
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})
	long := strings.Repeat("я", docsbot.MaxTitleRunes)

	for caption, base := range map[string]string{"Сделка": "Сделка", long: long[:2*(docsbot.MaxTitleRunes-5-len(".tar.gz"))]} {
		require.NoError(t, svc.TitleAlbum(t.Context(), user, "alb", caption, docs))
		for i, want := range []string{" (1).p7s", " (2)", " (3).csv", " (4).tar.gz"} {
			require.Equal(t, base+want, repo.Docs[docs[i].ID].Title)
		}
	}
}

func TestService_ChooseCategoryGroup_parallelTapsSaveOnce(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	var first docsbot.DocumentID
	for _, uid := range []string{"p1", "p2", "p3"} {
		d := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: uid})
		first = d.ID
	}
	svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})

	var mu sync.Mutex
	saved := 0
	runParallel(8, func(int) error {
		got, err := svc.ChooseCategoryGroup(t.Context(), user, first, docsbot.CatReceipts)
		mu.Lock()
		defer mu.Unlock()
		saved += len(got.Docs)
		return err
	})

	require.Equal(t, 3, saved, "every document is saved by exactly one tap")
	require.Len(t, uploads.Calls, 3, "and queued once")
	titles := map[string]bool{}
	for _, d := range repo.SavedFor(user) {
		titles[d.Title] = true
	}
	require.Len(t, titles, 3, "every automatic title is distinct")
}

func TestService_Receive(t *testing.T) {
	saved := docsbot.Document{
		ID: "d-saved", UserID: user, Status: docsbot.StatusSaved,
		Category: docsbot.CatPassport, Title: "Паспорт", TgFileUniqueID: "dup-saved",
	}
	pending := docsbot.Document{
		ID: "d-pending", UserID: user, Status: docsbot.StatusPending,
		Title: "Паспорт", TgFileUniqueID: "dup-pending",
	}

	tests := []struct {
		name   string
		seed   *docsbot.Document
		unique string
		assert func(t *testing.T, rep docsbot.Reply, repo *docsbottest.FakeRepo)
	}{
		{
			name:   "new file is created and needs a category",
			unique: "fresh",
			assert: func(t *testing.T, rep docsbot.Reply, repo *docsbottest.FakeRepo) {
				nc, ok := rep.(docsbot.NeedCategory)
				require.True(t, ok)
				require.Equal(t, docsbot.StatusPending, nc.Doc.Status)
				require.Len(t, repo.Docs, 1)
			},
		},
		{
			name:   "pending duplicate re-asks the category",
			seed:   &pending,
			unique: "dup-pending",
			assert: func(t *testing.T, rep docsbot.Reply, repo *docsbottest.FakeRepo) {
				nc, ok := rep.(docsbot.NeedCategory)
				require.True(t, ok)
				require.Equal(t, docsbot.DocumentID("d-pending"), nc.Doc.ID)
				require.Len(t, repo.Docs, 1, "no new row")
			},
		},
		{
			name:   "saved duplicate reports already saved",
			seed:   &saved,
			unique: "dup-saved",
			assert: func(t *testing.T, rep docsbot.Reply, _ *docsbottest.FakeRepo) {
				as, ok := rep.(docsbot.AlreadySaved)
				require.True(t, ok)
				require.Equal(t, docsbot.DocumentID("d-saved"), as.Doc.ID)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			if tt.seed != nil {
				repo.Seed(*tt.seed)
			}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})
			rep, err := svc.Receive(t.Context(), incoming(tt.unique))
			require.NoError(t, err)
			tt.assert(t, rep, repo)
		})
	}
}

func intakeFile(uid string) docsbot.IncomingFile {
	return docsbot.IncomingFile{UserID: user, Kind: docsbot.KindPhoto, FileID: "f-" + uid, FileUniqueID: uid}
}

// seedMany stores n documents of the user with the given status and age.
func seedMany(repo *docsbottest.FakeRepo, n int, status docsbot.Status, createdAt time.Time) {
	for i := range n {
		repo.Seed(docsbot.Document{
			UserID: user, Status: status, TgFileUniqueID: fmt.Sprintf("seed-%s-%d-%d", status, createdAt.Unix(), i),
			CreatedAt: createdAt,
		})
	}
}

func TestService_Receive_albumPhotosBecomeSeparateDocuments(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	for _, uid := range []string{"p1", "p2", "p3"} {
		in := intakeFile(uid)
		in.MediaGroupID = "album-1"
		rep, err := svc.Receive(t.Context(), in)
		require.NoError(t, err)
		require.IsType(t, docsbot.NeedCategory{}, rep)
	}

	pending, err := repo.PendingByMediaGroup(t.Context(), user, "album-1")
	require.NoError(t, err)
	require.Len(t, pending, 3)
}

func TestService_Receive_albumWithDuplicate(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, TgFileUniqueID: "p2", Category: docsbot.CatOther})
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	var kinds []string
	for _, uid := range []string{"p1", "p2", "p3"} {
		in := intakeFile(uid)
		in.MediaGroupID = "album-1"
		rep, err := svc.Receive(t.Context(), in)
		require.NoError(t, err)
		kinds = append(kinds, fmt.Sprintf("%T", rep))
	}

	require.Equal(t, []string{"docsbot.NeedCategory", "docsbot.AlreadySaved", "docsbot.NeedCategory"}, kinds)
	pending, err := repo.PendingByMediaGroup(t.Context(), user, "album-1")
	require.NoError(t, err)
	require.Len(t, pending, 2, "the duplicate must not create a document")
}

func TestService_ChooseCategoryGroup_savesWholeAlbum(t *testing.T) {
	tests := []struct {
		name      string
		connected bool
		cat       docsbot.Category
		wantQueue int
	}{
		{"drive off", false, docsbot.CatReceipts, 0},
		{"drive on", true, docsbot.CatReceipts, 3},
		{"Inbox, drive off", false, docsbot.CatInbox, 0},
		{"Inbox, drive on", true, docsbot.CatInbox, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: tt.connected})
			var docs []docsbot.Document
			for _, uid := range []string{"p1", "p2", "p3"} {
				in := intakeFile(uid)
				in.MediaGroupID = "album-1"
				rep, err := svc.Receive(t.Context(), in)
				require.NoError(t, err)
				docs = append(docs, rep.(docsbot.NeedCategory).Doc)
			}
			first := docs[0].ID
			require.NoError(t, svc.TitleAlbum(t.Context(), user, "album-1", "Отпуск", docs))
			// A pending document of another album and of another user stay untouched.
			other := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "album-2", TgFileUniqueID: "x"})
			foreign := repo.Seed(docsbot.Document{UserID: stranger, Status: docsbot.StatusPending, MediaGroupID: "album-1", TgFileUniqueID: "y"})

			got, err := svc.ChooseCategoryGroup(t.Context(), user, first, tt.cat)
			require.NoError(t, err)

			require.False(t, got.Already)
			require.Len(t, got.Docs, 3)
			for i, d := range got.Docs {
				require.Equal(t, docsbot.StatusSaved, repo.Docs[d.ID].Status)
				require.Equal(t, tt.cat, repo.Docs[d.ID].Category)
				want := fmt.Sprintf("Отпуск (%d)", i+1)
				require.Equal(t, want, d.Title, "arrival order and the album titles are kept")
				require.Equal(t, want, repo.Docs[d.ID].Title)
			}
			require.Len(t, uploads.Calls, tt.wantQueue)
			require.Equal(t, docsbot.StatusPending, repo.Docs[other.ID].Status)
			require.Equal(t, docsbot.StatusPending, repo.Docs[foreign.ID].Status)

			// A second tap is a no-op, flagged so the handler does not redraw.
			again, err := svc.ChooseCategoryGroup(t.Context(), user, first, tt.cat)
			require.NoError(t, err)
			require.True(t, again.Already)
			require.Empty(t, again.Docs)
			require.Len(t, uploads.Calls, tt.wantQueue)
		})
	}
}

func TestService_ChooseCategoryGroup_rejectsBadInput(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, TgFileUniqueID: "a"})
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	_, err := svc.ChooseCategoryGroup(t.Context(), user, doc.ID, "nope")
	require.ErrorIs(t, err, docsbot.ErrUnknownCategory)
	_, err = svc.ChooseCategoryGroup(t.Context(), stranger, doc.ID, docsbot.CatOther)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
}

func TestService_ChooseCategory_tooLargeStaysInTelegram(t *testing.T) {
	tests := []struct {
		name       string
		size       int64
		wantStatus docsbot.BackupStatus
		wantQueued int
	}{
		{"above limit", docsbot.MaxDriveBytes + 1, docsbot.BackupTooLarge, 0},
		{"at limit", docsbot.MaxDriveBytes, docsbot.BackupPending, 1},
		{"unknown size goes to the worker", 0, docsbot.BackupPending, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, FileSize: tt.size, TgFileUniqueID: "a"})
			svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})

			saved, err := svc.ChooseCategory(t.Context(), user, doc.ID, docsbot.CatOther)

			require.NoError(t, err)
			require.Equal(t, tt.wantStatus, saved.Doc.BackupStatus)
			require.Equal(t, tt.wantStatus, repo.Docs[doc.ID].BackupStatus)
			require.Len(t, uploads.Calls, tt.wantQueued)
		})
	}
}

func TestService_ChooseCategory_bigFileWithoutDriveIsPlainSaved(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, FileSize: docsbot.MaxDriveBytes * 2, TgFileUniqueID: "a"})
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	saved, err := svc.ChooseCategory(t.Context(), user, doc.ID, docsbot.CatOther)

	require.NoError(t, err)
	require.Equal(t, docsbot.BackupNone, saved.Doc.BackupStatus)
}

func TestService_ChooseCategoryGroup_tooLargeInAlbum(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})
	small := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "g", FileSize: 10, TgFileUniqueID: "a"})
	big := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "g", FileSize: docsbot.MaxDriveBytes + 1, TgFileUniqueID: "b"})

	_, err := svc.ChooseCategoryGroup(t.Context(), user, small.ID, docsbot.CatOther)

	require.NoError(t, err)
	require.Equal(t, docsbot.BackupTooLarge, repo.Docs[big.ID].BackupStatus)
	require.Equal(t, []docsbot.DocumentID{small.ID}, uploads.Calls)
}

func TestService_Receive_duplicateAndDeleteSemantics(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})
	ctx := t.Context()

	first, err := svc.Receive(ctx, intakeFile("dup"))
	require.NoError(t, err)
	pending := first.(docsbot.NeedCategory).Doc

	again, err := svc.Receive(ctx, intakeFile("dup"))
	require.NoError(t, err)
	require.Equal(t, pending.ID, again.(docsbot.NeedCategory).Doc.ID, "pending file re-asks the category")
	require.True(t, again.(docsbot.NeedCategory).Doc.CreatedAt.After(pending.CreatedAt), "and its wait starts over")

	_, err = svc.ChooseCategory(ctx, user, pending.ID, docsbot.CatOther)
	require.NoError(t, err)
	saved, err := svc.Receive(ctx, intakeFile("dup"))
	require.NoError(t, err)
	require.IsType(t, docsbot.AlreadySaved{}, saved)

	_, err = svc.Delete(ctx, user, pending.ID)
	require.NoError(t, err)
	fresh, err := svc.Receive(ctx, intakeFile("dup"))
	require.NoError(t, err)
	need, ok := fresh.(docsbot.NeedCategory)
	require.True(t, ok, "deletion is hard: the same file can be saved again")
	require.NotEqual(t, pending.ID, need.Doc.ID)
}

func TestService_Receive_multiPagePDFIsOneDocument(t *testing.T) {
	// Not reproducible: Telegram delivers a multi-page PDF as one document
	// message, and Receive stores exactly one document per message.
	repo := docsbottest.NewFakeRepo()
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	rep, err := svc.Receive(t.Context(), docsbot.IncomingFile{
		UserID: user, Kind: docsbot.KindDocument, FileID: "pdf", FileUniqueID: "pdf-u",
		Title: "scan.pdf", FileSize: 5 << 20, MIME: "application/pdf",
	})

	require.NoError(t, err)
	require.IsType(t, docsbot.NeedCategory{}, rep)
	require.Len(t, repo.Docs, 1)
}

func TestService_Receive_limits(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	old, recent := now.Add(-time.Hour), now.Add(-10*time.Second)
	// withKnown seeds n documents, the last of them the file "known", so sending
	// "known" again is a duplicate at exactly the same counts.
	withKnown := func(n int, status docsbot.Status, at time.Time) func(*docsbottest.FakeRepo) {
		return func(r *docsbottest.FakeRepo) {
			seedMany(r, n-1, status, at)
			r.Seed(docsbot.Document{UserID: user, Status: status, TgFileUniqueID: "known", CreatedAt: at})
		}
	}
	tests := []struct {
		name    string
		setup   func(*docsbottest.FakeRepo)
		file    string // "known" is the user's file, anything else is new
		want    docsbot.Reply
		wantErr error
	}{
		{"19 pending", func(r *docsbottest.FakeRepo) { seedMany(r, 19, docsbot.StatusPending, old) }, "new", docsbot.NeedCategory{}, nil},
		{"20 pending", func(r *docsbottest.FakeRepo) { seedMany(r, 20, docsbot.StatusPending, old) }, "new", docsbot.TooManyPending{}, nil},
		{"20 pending, duplicate re-asks", withKnown(20, docsbot.StatusPending, old), "known", docsbot.NeedCategory{}, nil},
		{"29 in the last minute", func(r *docsbottest.FakeRepo) { seedMany(r, 29, docsbot.StatusSaved, recent) }, "new", docsbot.NeedCategory{}, nil},
		{"30 in the last minute", func(r *docsbottest.FakeRepo) { seedMany(r, 30, docsbot.StatusSaved, recent) }, "new", docsbot.RateLimited{}, nil},
		{"30 in the last minute, duplicate", withKnown(30, docsbot.StatusSaved, recent), "known", docsbot.AlreadySaved{}, nil},
		{"30 exactly a minute ago are out of the window", func(r *docsbottest.FakeRepo) { seedMany(r, 30, docsbot.StatusSaved, now.Add(-time.Minute)) }, "new", docsbot.NeedCategory{}, nil},
		{"30 but older than a minute", func(r *docsbottest.FakeRepo) { seedMany(r, 30, docsbot.StatusSaved, now.Add(-2*time.Minute)) }, "new", docsbot.NeedCategory{}, nil},
		{"4999 total", func(r *docsbottest.FakeRepo) { seedMany(r, 4999, docsbot.StatusSaved, old) }, "new", docsbot.NeedCategory{}, nil},
		{"5000 total", func(r *docsbottest.FakeRepo) { seedMany(r, 5000, docsbot.StatusSaved, old) }, "new", docsbot.QuotaExceeded{}, nil},
		{"5000 total, duplicate", withKnown(5000, docsbot.StatusSaved, old), "known", docsbot.AlreadySaved{}, nil},
		{"user row gone", func(r *docsbottest.FakeRepo) { r.GoneUsers = map[docsbot.UserID]bool{user: true} }, "new", nil, docsbot.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			tt.setup(repo)
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo}, docsbot.WithClock(func() time.Time { return now }))
			before := len(repo.Docs)

			rep, err := svc.Receive(t.Context(), intakeFile(tt.file))

			require.ErrorIs(t, err, tt.wantErr)
			require.IsType(t, tt.want, rep)
			if nc, ok := rep.(docsbot.NeedCategory); ok && tt.file != "known" {
				require.Len(t, repo.Docs, before+1)
				require.Equal(t, docsbot.StatusPending, nc.Doc.Status)
				return
			}
			require.Len(t, repo.Docs, before, "a refused or duplicate file is not stored again")
			if tt.file == "known" {
				require.Equal(t, "known", replyDoc(rep).TgFileUniqueID, "answered by the existing document")
			}
		})
	}
}

// replyDoc is the document a NeedCategory or AlreadySaved reply carries.
func replyDoc(rep docsbot.Reply) docsbot.Document {
	switch r := rep.(type) {
	case docsbot.NeedCategory:
		return r.Doc
	case docsbot.AlreadySaved:
		return r.Doc
	}
	return docsbot.Document{}
}

// bogusAdmissionRepo answers Admit with an outcome Receive does not know.
type bogusAdmissionRepo struct{ *docsbottest.FakeRepo }

func (bogusAdmissionRepo) Admit(context.Context, docsbot.IncomingFile, docsbot.IntakeLimits) (docsbot.Admission, error) {
	return docsbot.Admission{Outcome: "bogus"}, nil
}

func TestService_Receive_unknownAdmissionIsAnError(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	svc := docsbottest.NewService(bogusAdmissionRepo{repo}, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	rep, err := svc.Receive(t.Context(), intakeFile("new"))

	require.ErrorContains(t, err, `unknown outcome "bogus"`)
	require.Nil(t, rep, "no reply for an outcome nobody renders")
}

// failingPurgeRepo fails the pending-documents purge.
type failingPurgeRepo struct {
	*docsbottest.FakeRepo
	err error
}

func (r failingPurgeRepo) PurgeStalePending(context.Context, time.Time) (int, error) { return 0, r.err }

// failingPurgeStatus fails the closed-status-messages purge and records that it ran.
type failingPurgeStatus struct {
	*docsbottest.FakeStatus
	err    error
	called *bool
}

func (s failingPurgeStatus) PurgeClosed(context.Context, time.Time) (int, error) {
	*s.called = true
	return 0, s.err
}

func TestService_PurgeStalePending_errors(t *testing.T) {
	boom := errors.New("db down")
	tests := []struct {
		name          string
		failRepo      bool
		wantRes       docsbot.PurgeResult
		wantPurgeSeen bool
	}{
		{"documents step fails: status messages are not purged", true, docsbot.PurgeResult{}, false},
		{"status step fails: the result keeps the documents purged", false, docsbot.PurgeResult{Pending: 1}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
			repo := docsbottest.NewFakeRepo()
			repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, TgFileUniqueID: "a", CreatedAt: now.Add(-25 * time.Hour)})
			var purgeSeen bool
			var r interface {
				docsbot.Repo
				docsbot.Events
				docsbot.Feedback
			} = repo
			var st docsbot.StatusMessages = failingPurgeStatus{FakeStatus: docsbottest.NewFakeStatus(repo), err: boom, called: &purgeSeen}
			if tt.failRepo {
				r = failingPurgeRepo{FakeRepo: repo, err: boom}
			}
			svc := docsbottest.NewService(r, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, st, &docsbottest.FakeSyncs{Repo: repo}, docsbot.WithClock(func() time.Time { return now }))

			res, err := svc.PurgeStalePending(t.Context())

			require.ErrorIs(t, err, boom)
			require.Equal(t, tt.wantRes, res)
			require.Equal(t, tt.wantPurgeSeen, purgeSeen)
		})
	}
}

func TestService_PurgeStalePending(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	repo := docsbottest.NewFakeRepo()
	stale := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, TgFileUniqueID: "a", CreatedAt: now.Add(-25 * time.Hour)})
	fresh := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, TgFileUniqueID: "b", CreatedAt: now.Add(-23 * time.Hour)})
	oldSaved := repo.Seed(docsbot.Document{UserID: stranger, Status: docsbot.StatusSaved, TgFileUniqueID: "c", CreatedAt: now.Add(-48 * time.Hour)})
	oldInbox := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatInbox, TgFileUniqueID: "d", CreatedAt: now.Add(-48 * time.Hour)})
	status := docsbottest.NewFakeStatus(repo)
	status.Msgs["old-closed"] = docsbot.StatusMessage{ID: "old-closed", UserID: user, Closed: true, CreatedAt: now.Add(-48 * time.Hour)}
	status.Msgs["old-open"] = docsbot.StatusMessage{ID: "old-open", UserID: user, CreatedAt: now.Add(-48 * time.Hour)}
	status.Msgs["new-closed"] = docsbot.StatusMessage{ID: "new-closed", UserID: user, Closed: true, CreatedAt: now.Add(-time.Hour)}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, status, &docsbottest.FakeSyncs{Repo: repo}, docsbot.WithClock(func() time.Time { return now }))

	res, err := svc.PurgeStalePending(t.Context())

	require.NoError(t, err)
	require.Equal(t, docsbot.PurgeResult{Pending: 1, StatusMessages: 1}, res)
	require.NotContains(t, status.Msgs, docsbot.StatusMessageID("old-closed"))
	require.Contains(t, status.Msgs, docsbot.StatusMessageID("old-open"), "an open message is never purged")
	require.Contains(t, status.Msgs, docsbot.StatusMessageID("new-closed"))
	require.NotContains(t, repo.Docs, stale.ID)
	require.Contains(t, repo.Docs, fresh.ID)
	require.Contains(t, repo.Docs, oldSaved.ID, "saved documents are never purged")
	require.Contains(t, repo.Docs, oldInbox.ID, "a document saved to Inbox is saved, not pending")
}

func TestService_DiscardAlbum_preservesConcurrentCategorySave(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	original := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: "p1"})
	svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})
	racing := &repoBeforeDiscard{Repo: repo, before: func() {
		saved, err := svc.ChooseCategoryGroup(t.Context(), user, original.ID, docsbot.CatReceipts)
		require.NoError(t, err)
		require.Len(t, saved.Docs, 1)
	}}
	discard := docsbot.NewService(docsbot.Ports{Repo: racing})

	n, err := discard.DiscardAlbum(t.Context(), user, "alb", []docsbot.DocumentID{original.ID})
	require.NoError(t, err)
	require.Zero(t, n, "the category save committed before the delete")
	require.Equal(t, docsbot.StatusSaved, repo.Docs[original.ID].Status)
	require.Equal(t, []docsbot.DocumentID{original.ID}, uploads.Calls)
}

type repoBeforeDiscard struct {
	docsbot.Repo
	before func()
}

func (r *repoBeforeDiscard) DeletePendingAlbumDocuments(ctx context.Context, user docsbot.UserID, group string, offered []docsbot.DocumentID) (int, error) {
	r.before()
	return r.Repo.DeletePendingAlbumDocuments(ctx, user, group, offered)
}

func TestService_ChooseCategoryGroup_discardWinsDuringSave(t *testing.T) {
	tests := []struct {
		name    string
		discard int
		wantErr error
	}{
		{"only another original survives", 1, nil},
		{"all selected originals are gone", 2, docsbot.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			first := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: "p1"})
			second := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending, MediaGroupID: "alb", TgFileUniqueID: "p2"})
			ids := []docsbot.DocumentID{first.ID, second.ID}
			discard := docsbot.NewService(docsbot.Ports{Repo: repo})
			var once sync.Once
			uploads := &docsbottest.FakeUploads{Repo: repo}
			racing := racingUploads{FakeUploads: uploads, beforeSave: func() {
				once.Do(func() {
					n, err := discard.DiscardAlbum(t.Context(), user, "alb", ids[:tt.discard])
					require.NoError(t, err)
					require.Equal(t, tt.discard, n)
				})
			}}
			svc := docsbottest.NewCloudsService(repo, docsbottest.Google(docsbottest.FakeStorage{IsConnected: true}), docsbottest.Ports{Uploads: racing})

			got, err := svc.ChooseCategoryGroup(t.Context(), user, first.ID, docsbot.CatReceipts)

			require.ErrorIs(t, err, tt.wantErr)
			require.False(t, got.Already)
			require.Equal(t, ids[tt.discard:], append([]docsbot.DocumentID{}, uploads.Calls...))
			require.Len(t, got.Docs, len(ids)-tt.discard)
			if tt.wantErr == nil {
				require.Equal(t, second.ID, got.Docs[0].ID)
				require.Equal(t, docsbot.StatusSaved, repo.Docs[second.ID].Status)
			}
		})
	}
}

package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// The fault tests of both clouds run the real client and service over a cloud
// kept in memory, so a synctest bubble can play minutes of attempts at once.

// answerFault is how the answer to a request goes wrong.
type answerFault struct {
	name   string
	status int   // the answer; 0 for none
	err    error // the transport error without an answer
}

var (
	fault429     = answerFault{name: "429", status: http.StatusTooManyRequests}
	fault401     = answerFault{name: "401", status: http.StatusUnauthorized}
	fault503     = answerFault{name: "503", status: http.StatusServiceUnavailable}
	faultTimeout = answerFault{name: "timeout", err: errors.New("deadline exceeded while awaiting headers")}
	faultBroken  = answerFault{name: "broken connection", err: errors.New("connection reset by peer")}
)

// refuses reports that the answer means the request was not carried out.
func (f answerFault) refuses() bool { return f.status >= 400 && f.status < 500 }

// spoiledCloud is an http.RoundTripper to an in-memory cloud that spoils the
// answers to the matching requests, the first times of them. With landed the
// request is carried out all the same.
type spoiledCloud struct {
	cloud  http.Handler
	match  func(*http.Request) bool
	fault  answerFault
	landed bool
	times  int
}

func (c *spoiledCloud) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body == nil {
		r = r.Clone(r.Context())
		r.Body = http.NoBody // a server always has a body to read
	}
	spoil := c.times > 0 && c.match(r)
	rec := httptest.NewRecorder()
	if !spoil || c.landed {
		c.cloud.ServeHTTP(rec, r)
	}
	if spoil {
		c.times--
		if c.fault.err != nil {
			return nil, c.fault.err
		}
		rec = httptest.NewRecorder()
		rec.WriteHeader(c.fault.status)
	}
	return rec.Result(), nil
}

const (
	jobAttempts = 5 // platform/jobs' MaxAttempts
	always      = 1000
)

// attempts runs work as the queue does: again after an error, at the queue's
// pace, until the last attempt. It returns the last error. Waiting for an earlier
// upload to turn up is no attempt.
func attempts(work func() error) error {
	var policy river.DefaultClientRetryPolicy
	for n := 1; ; n++ {
		err := work()
		for errors.Is(err, docsbot.ErrUploadSettling) {
			time.Sleep(docsbot.UploadSettleTime)
			err = work()
		}
		if err == nil || n == jobAttempts {
			return err
		}
		job := &rivertype.JobRow{Attempt: n, Errors: make([]rivertype.AttemptError, n-1)}
		time.Sleep(time.Until(policy.NextRetry(job)))
	}
}

// faultEnv is a user of one cloud with one document.
type faultEnv struct {
	repo *docsbottest.FakeRepo
	svc  *docsbot.Service
	id   docsbot.DocumentID
}

func newFaultEnv(provider docsbot.Provider, storage docsbot.Storage, mod func(*docsbot.Document)) faultEnv {
	repo := docsbottest.NewFakeRepo()
	repo.Chosen = provider
	doc := docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatPassport,
		Title: "scan", MIME: "application/pdf", TgFileID: "tg", BackupStatus: docsbot.BackupPending,
	}
	if mod != nil {
		mod(&doc)
	}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{provider: storage}, docsbottest.Ports{
		Files: docsbottest.FakeFiles{Data: []byte(fileBytes), MIME: doc.MIME}, Uploads: &docsbottest.FakeUploads{Repo: repo},
		Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: &docsbottest.FakeSyncs{Repo: repo},
	})
	// The connection is a row of its own, which the real storage does not tell.
	repo.LinkClouds(docsbot.Storages{provider: docsbottest.FakeStorage{IsConnected: true}})
	return faultEnv{repo: repo, svc: svc, id: repo.Seed(doc).ID}
}

const fileBytes = "document"

func (e faultEnv) doc() docsbot.Document { return e.repo.Docs[e.id] }

// upload runs the document's upload job to its end.
func (e faultEnv) upload(t *testing.T) {
	t.Helper()
	var res docsbot.BackupResult
	fail := func(cause docsbot.BackupReason) error {
		reason := docsbot.GiveUpReason(res.Doc, res.Binding.Provider, cause)
		return e.svc.MarkBackupFailed(t.Context(), docsbottest.TestUserID, e.id, reason)
	}
	err := attempts(func() (err error) {
		res, err = e.svc.Backup(t.Context(), docsbottest.TestUserID, e.id)
		switch { // the ends the worker does not repeat after
		case errors.Is(err, docsbot.ErrStorageManual):
			return fail(docsbot.BackupReasonManual)
		case errors.Is(err, docsbot.ErrStorageRevoked):
			return fail(docsbot.BackupReasonRevoked)
		case errors.Is(err, docsbot.ErrStorageFull):
			return fail(docsbot.BackupReasonQuota)
		}
		return err
	})
	if err != nil {
		require.NoError(t, fail(docsbot.BackupReasonUnavailable))
	}
}

// sync runs the document's sync job to its end.
func (e faultEnv) sync(t *testing.T) {
	t.Helper()
	var res docsbot.SyncResult
	err := attempts(func() (err error) {
		res, err = e.svc.SyncRemote(t.Context(), docsbottest.TestUserID, e.id)
		return err
	})
	if err != nil {
		ctx := docsbot.WithSyncSnapshot(docsbot.WithBinding(t.Context(), *res.Binding), res.Doc)
		require.NoError(t, e.svc.MarkSyncFailed(ctx, docsbottest.TestUserID, e.id, ""))
	}
}

package docsbottest

import (
	"context"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// TestUserID is a user id in the UUID form the database uses, for tests that
// seed documents of one user.
const TestUserID = "11111111-1111-1111-1111-111111111111"

// Google wires storage as the only cloud, Google Drive, as production does.
func Google(storage docsbot.Storage) docsbot.Storages {
	return docsbot.Storages{docsbot.ProviderGoogle: storage}
}

// Untouched is a cloud the code under test must not call: its Storage is nil, so
// any call panics and fails the test.
type Untouched struct{ docsbot.Storage }

// TwoClouds wires Google Drive and Yandex for tests of a user with documents in both.
func TwoClouds(google, yandex docsbot.Storage) docsbot.Storages {
	return docsbot.Storages{docsbot.ProviderGoogle: google, docsbot.ProviderYandex: yandex}
}

// NewService is the one place tests build a Service from fakes, with storage as
// the only cloud (Google). uploads doubles as the JobCanceler when it is one
// (FakeUploads records the cancels); repo doubles as the Events and Feedback ports
// too (FakeRepo records the events and the feedback).
func NewService(repo repoWithPorts, storage docsbot.Storage, files docsbot.FileSource, uploads docsbot.Uploads, folders docsbot.Folders, status docsbot.StatusMessages, syncs docsbot.Syncs, opts ...docsbot.Option) *docsbot.Service {
	return NewCloudsService(repo, Google(storage), Ports{Files: files, Uploads: uploads, Folders: folders, Status: status, Syncs: syncs}, opts...)
}

// Ports are the ports NewCloudsService takes besides the repository and the
// clouds. Reminders may be nil: the service then keeps them in a FakeReminders
// over the repository.
type Ports struct {
	Files     docsbot.FileSource
	Uploads   docsbot.Uploads
	Folders   docsbot.Folders
	Status    docsbot.StatusMessages
	Syncs     docsbot.Syncs
	Reminders docsbot.Reminders
}

// NewCloudsService is NewService with several clouds.
func NewCloudsService(repo repoWithPorts, storages docsbot.Storages, p Ports, opts ...docsbot.Option) *docsbot.Service {
	jobs, ok := p.Uploads.(docsbot.JobCanceler)
	if !ok {
		jobs = NoJobs{}
	}
	// A FakeRepo, or a test type embedding one, reads the connection from storages.
	if r, ok := repo.(interface{ LinkClouds(docsbot.Storages) }); ok {
		r.LinkClouds(storages)
	}
	// A grouped upload opens its status message where the service reads it.
	if u, ok := p.Uploads.(*FakeUploads); ok && u.Status == nil {
		if st, ok := p.Status.(*FakeStatus); ok {
			u.Status = st
		}
	}
	if p.Reminders == nil {
		p.Reminders = NewFakeReminders(repo)
	}
	return docsbot.NewService(docsbot.Ports{
		Repo: repo, Storages: storages, Files: p.Files, Uploads: p.Uploads, Jobs: jobs,
		Folders: p.Folders, Status: p.Status, Syncs: p.Syncs, Events: repo, Feedback: repo, Reminders: p.Reminders,
	}, opts...)
}

// repoWithPorts is the repository fake with the events and feedback ports next to
// it, as FakeRepo is.
type repoWithPorts interface {
	docsbot.Repo
	docsbot.Events
	docsbot.Feedback
}

// NewDeps builds a Service over fresh fakes with the chosen storage state and
// returns the repository behind it. Files are never reached and uploads accept
// every choice without a queue.
func NewDeps(storage FakeStorage) (*docsbot.Service, *FakeRepo) {
	return NewCloudsDeps(Google(storage))
}

// NewCloudsDeps is NewDeps with several clouds.
func NewCloudsDeps(storages docsbot.Storages) (*docsbot.Service, *FakeRepo) {
	repo := NewFakeRepo()
	repo.Status = NewFakeStatus(repo)
	repo.Reminders = NewFakeReminders(repo)
	uploads := &FakeUploads{Repo: repo}
	return NewCloudsService(repo, storages, Ports{
		Files: NoFiles{}, Uploads: uploads, Folders: repo, Status: repo.Status, Syncs: &FakeSyncs{Repo: repo}, Reminders: repo.Reminders,
	}), repo
}

// NoEvents is an Events port that records nothing.
type NoEvents struct{}

func (NoEvents) Record(context.Context, docsbot.Event) error { return nil }
func (NoEvents) RecordStart(context.Context, docsbot.UserID, string) (bool, error) {
	return false, nil
}

// NoJobs is a JobCanceler that cancels nothing.
type NoJobs struct{}

func (NoJobs) CancelUserJobs(context.Context, docsbot.UserID) error { return nil }

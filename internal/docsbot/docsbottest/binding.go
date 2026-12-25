package docsbottest

import (
	"context"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// AccountA is the account NewFakeRepo connects the chosen cloud to, and the
// owner FakeStorage reports by default.
const AccountA docsbot.AccountKey = "account-a"

// CloudBinding is Chosen with its connection: Account and Generation, active
// while the chosen cloud's storage fake says it is connected (FakeStorage.
// IsConnected), as the integration row says in production. ChosenErr fails it.
func (r *FakeRepo) CloudBinding(context.Context, docsbot.UserID) (docsbot.Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ChosenErr != nil {
		return docsbot.Binding{}, r.ChosenErr
	}
	if r.Chosen == "" {
		return docsbot.Binding{}, nil
	}
	active := false
	if st, ok := r.clouds[r.Chosen].(interface{ connected() bool }); ok {
		active = st.connected()
	}
	return docsbot.Binding{Provider: r.Chosen, Active: active, Account: r.Account, Generation: r.Generation}, nil
}

// UnreadyCloud is a connection under which no upload can start.
type UnreadyCloud struct {
	Name string
	Set  func(*FakeRepo) // Reconnect undoes it
}

// UnreadyClouds lists them all.
func UnreadyClouds() []UnreadyCloud {
	return []UnreadyCloud{
		{"disconnected", func(r *FakeRepo) { r.Chosen = "" }},
		{"access lost", func(r *FakeRepo) { r.LinkClouds(Google(FakeStorage{})) }},
		{"account unknown", func(r *FakeRepo) { r.Account = "" }},
	}
}

// Reconnect connects Google to AccountA, as NewFakeRepo and a connected
// FakeStorage do.
func (r *FakeRepo) Reconnect() {
	r.Chosen, r.Account = docsbot.ProviderGoogle, AccountA
	r.LinkClouds(Google(FakeStorage{IsConnected: true}))
}

// BindCopy mirrors BindDocumentAccount: the same unverified copy, the current
// generation.
func (r *FakeRepo) BindCopy(_ context.Context, user docsbot.UserID, id docsbot.DocumentID, b docsbot.CopyBinding) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.Docs[id]
	if !ok || d.UserID != user || d.RemoteID != b.RemoteID || d.BackupProvider != b.Provider ||
		d.BackupAccount != "" || b.Generation != r.Generation {
		return false, nil
	}
	d.BackupAccount = b.Account
	r.Docs[id] = d
	return true, nil
}

// SeedUnverified is Seed for a copy made before accounts were known: its
// account stays unknown.
func (r *FakeRepo) SeedUnverified(d docsbot.Document) docsbot.Document {
	r.mu.Lock()
	defer r.mu.Unlock()
	d = r.seedLocked(d)
	d.BackupAccount = ""
	r.Docs[d.ID] = d
	return d
}

// LinkClouds lets CloudBinding read whether the chosen cloud is connected.
// NewCloudsService calls it; a test that builds its Service by hand calls it too.
func (r *FakeRepo) LinkClouds(clouds docsbot.Storages) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clouds = clouds
}

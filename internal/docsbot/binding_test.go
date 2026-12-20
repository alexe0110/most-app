package docsbot_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestBinding_Copy(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	connected := docsbot.Binding{Provider: google, Active: true, Account: "a", Generation: 2}
	tests := []struct {
		name     string
		binding  docsbot.Binding
		provider docsbot.Provider
		account  docsbot.AccountKey
		want     docsbot.CopyClass
		acts     bool
	}{
		{"no copy, whatever its stale account", connected, "", "b", docsbot.CopyNone, false},
		{"the connection's own", connected, google, "a", docsbot.CopyOwn, true},
		{"another account", connected, google, "b", docsbot.CopyOtherAccount, false},
		{"unverified copy", connected, google, "", docsbot.CopyUnverified, true},
		{"unknown connection proves nothing", docsbot.Binding{Provider: google, Active: true}, google, "b", docsbot.CopyUnverified, true},
		{"another cloud", connected, yandex, "a", docsbot.CopyOtherCloud, false},
		{"no cloud chosen", docsbot.Binding{}, google, "a", docsbot.CopyOtherCloud, false},
		{"own copy of a revoked connection is not acted on", docsbot.Binding{Provider: google, Account: "a"}, google, "a", docsbot.CopyOwn, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := docsbot.Document{BackupProvider: tt.provider, BackupAccount: tt.account}
			if tt.provider != "" {
				doc.RemoteID = "remote-1"
			}
			require.Equal(t, tt.want, tt.binding.Copy(doc))
			require.Equal(t, tt.acts, tt.binding.Acts(doc))
		})
	}
}

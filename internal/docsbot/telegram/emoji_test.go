package telegram

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

func TestCategoryIcon(t *testing.T) {
	want := map[docsbot.Category]emoji.Icon{
		docsbot.CatInbox:        emoji.Inbox,
		docsbot.CatPassport:     emoji.ID,
		docsbot.CatCertificates: emoji.Certificate,
		docsbot.CatInsurance:    emoji.Shield,
		docsbot.CatRealty:       emoji.Home,
		docsbot.CatReceipts:     emoji.Receipt,
		docsbot.CatAuto:         emoji.Car,
		docsbot.CatMedical:      emoji.Health,
		docsbot.CatTravel:       emoji.Plane,
		docsbot.CatEducation:    emoji.Study,
		docsbot.CatWork:         emoji.Work,
		docsbot.CatOther:        emoji.Other,
	}
	for _, c := range docsbot.KnownCategories() {
		require.Contains(t, want, c, "a new category needs an icon")
		require.Equal(t, want[c], categoryIcon(c), c)
	}
	for _, c := range []docsbot.Category{"", "retired"} {
		require.Equal(t, emoji.Other, categoryIcon(c), "unknown %q", c)
	}
}

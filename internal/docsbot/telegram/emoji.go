package telegram

import (
	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// categoryIcon is the icon of a document category; one the bot does not know
// looks like «Другое», as its label does.
func categoryIcon(c docsbot.Category) emoji.Icon {
	switch c {
	case docsbot.CatInbox:
		return emoji.Inbox
	case docsbot.CatPassport:
		return emoji.ID
	case docsbot.CatCertificates:
		return emoji.Certificate
	case docsbot.CatInsurance:
		return emoji.Shield
	case docsbot.CatRealty:
		return emoji.Home
	case docsbot.CatReceipts:
		return emoji.Receipt
	case docsbot.CatAuto:
		return emoji.Car
	case docsbot.CatMedical:
		return emoji.Health
	case docsbot.CatTravel:
		return emoji.Plane
	case docsbot.CatEducation:
		return emoji.Study
	case docsbot.CatWork:
		return emoji.Work
	}
	return emoji.Other
}

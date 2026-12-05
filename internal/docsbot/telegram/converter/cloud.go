package converter

import "github.com/alexe0110/most-app/internal/docsbot"

// cloudLoc names where a file of provider is, preposition included: «на Google
// Диске»; an empty or unknown provider is «в облаке».
func cloudLoc(p docsbot.Provider) string {
	switch p {
	case docsbot.ProviderGoogle:
		return cloudGoogleLoc
	case docsbot.ProviderYandex:
		return cloudYandexLoc
	}
	return cloudAnyLoc
}

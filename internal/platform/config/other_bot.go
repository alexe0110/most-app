package config

import (
	"fmt"
	"regexp"
	"strings"
)

// otherBot reads the username of another bot of the series, which the links lead
// to: the shape of a Telegram username, with or without the leading @. Empty means
// there are no links. Whether such a bot exists cannot be checked here: getMe
// knows only the bot of the token.
func otherBot(key, raw string) (string, error) {
	name := strings.TrimPrefix(raw, "@")
	if raw != "" && !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{4,31}$`).MatchString(name) {
		return "", fmt.Errorf("%s: %q is not a Telegram username", key, raw)
	}
	return name, nil
}

// notItself refuses a link that would lead the user back to the same bot. Telegram
// usernames are case-insensitive.
func notItself(key, other, own string) error {
	if other != "" && strings.EqualFold(other, strings.TrimPrefix(own, "@")) {
		return fmt.Errorf("%s: %q is this bot itself", key, other)
	}
	return nil
}

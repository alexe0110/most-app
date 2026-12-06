// Package migrations embeds the goose SQL migration files so they can be applied
// at startup and from integration tests without depending on the working
// directory. The SQL itself is the source of truth; embed.go only exposes it.
package migrations

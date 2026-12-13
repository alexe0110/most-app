// Package migrations embeds each bot's goose SQL migrations (docsbot/,
// stickerbot/) so they can be applied at startup and from integration tests
// without depending on the working directory. The SQL itself is the source of
// truth; embed.go only exposes it.
package migrations

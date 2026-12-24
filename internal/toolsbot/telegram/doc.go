// Package telegram is the Telegram adapter of Most Tools, a bot with file
// utilities that keeps no database and no accounts. It answers commands and says
// honestly that it does not process files yet: there is no use case behind it,
// so the bot has no domain package. Register sets up the routing, texts.go holds
// the user-facing strings. It never downloads a file and never logs who wrote.
package telegram

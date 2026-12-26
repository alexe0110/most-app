// Package telegram is the Telegram adapter of Most Tools, a bot with file
// utilities that keeps no database and no accounts. Register sets up the routing
// and texts.go holds the user-facing strings.
//
// The conversation starts with a file: it opens the user's draft (drafts.go) and
// gets a message with the actions that fit it; a tap runs toolsbot.Service and
// the result comes as a new file. Drafts live in memory and hold file ids, never
// bytes. With no operations allowed the bot only answers that it does not process
// files. It never logs who wrote.
package telegram

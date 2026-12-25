// Package tg is the shared Telegram entry point for every bot: it builds the
// client, wires the common middleware, and runs polling or webhook mode. Sender
// is the one way bots send messages, Stars the one way to the Stars account
// (refunds, the ledger, subscriptions), TTLMap bounds in-memory state, Groups
// collects messages that belong together (albums), Download fetches files within
// the Bot API limit, DownloadAdmitted and DownloadAllAdmitted do it for an
// operation that holds a media slot (platform/admission), and VerifyUsername
// checks at startup that the token belongs to the configured bot. An optional
// IntakeLock lets only one replica of a bot take updates at a time.
package tg

// Package telegram is the Telegram adapter of Most Stickers: the inbound
// handlers that turn updates into stickerbot.Service calls, the outbound
// adapters (Files, Sets, Payments) over the Bot API, and the periodic passes
// that settle what the handlers missed (Payments.Watch, MosaicRecovery).
// Register sets up the routing, texts.go holds the user-facing strings.
package telegram

// Command stickerbot runs Most Stickers, the Telegram bot that turns pictures
// into stickers in the user's own packs and cuts a picture into a custom-emoji
// mosaic. main.go wires every dependency by hand: config, Postgres with the bot's
// own goose migrations, the Telegram adapter and one HTTP server for the webhook
// and health probes. Its data, users included, lives in its own schema, stickers; it
// has no job queue.
package main

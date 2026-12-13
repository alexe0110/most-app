// Command stickerbot runs Most Stickers, the Telegram bot that turns pictures
// into stickers in the user's own packs and cuts a picture into a custom-emoji
// mosaic. main.go wires every dependency by hand: config, Postgres with the goose
// migrations, the Telegram adapter and one HTTP server for the webhook and
// /healthz. It shares the database and the users table with the other bots of
// the series and has no job queue.
package main

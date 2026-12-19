// Command docsbot runs Most Files, the Telegram bot that keeps the user's
// documents in Telegram and, once a cloud is connected, in their Google Drive or
// Yandex Disk. main.go wires every dependency by hand: config, Postgres with the
// goose and River migrations, the clouds, the Telegram adapter, the River workers
// and one HTTP server for the webhook, OAuth callbacks, public pages and health probes.
package main

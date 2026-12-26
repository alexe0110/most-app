// Command toolsbot runs Most Tools, the Telegram bot with file utilities. main.go
// wires it by hand: config, the allowed file operations, the Telegram adapter and
// one HTTP server for the webhook and health probes. With no operation allowed the
// bot only answers commands. It has no database, no accounts and no job queue, so
// there is nothing to migrate and no migrate command.
package main

// Command toolsbot runs Most Tools, the Telegram bot with file utilities. For now
// it only answers commands and says that it cannot process files yet. main.go
// wires it by hand: config, the Telegram adapter and one HTTP server for the
// webhook and health probes. The bot has no database, no accounts and no job
// queue, so there is nothing to migrate and no migrate command.
package main

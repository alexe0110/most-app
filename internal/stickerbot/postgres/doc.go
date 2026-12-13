// Package postgres is the outbound adapter that persists stickerbot users,
// packs, settings and payments in the bot's own schema, stickers. It
// combines sqlc-generated query code (*.sql.go: do not edit, run `make sqlc`)
// with hand-written adapters that translate pgx errors into domain errors.
// Multi-write methods run in one transaction opened by inTx.
package postgres

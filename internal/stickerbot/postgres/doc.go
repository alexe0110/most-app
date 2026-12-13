// Package postgres is the outbound adapter that persists stickerbot packs,
// settings and payments, and the shared users rows for the tg middleware. It
// combines sqlc-generated query code (*.sql.go: do not edit, run `make sqlc`)
// with hand-written adapters that translate pgx errors into domain errors.
// Multi-write methods run in one transaction opened by inTx.
package postgres

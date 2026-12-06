// Package jobs wraps the Postgres-backed River job queue shared by every bot.
// Jobs survive restarts and can be enqueued in the same transaction as the
// change that triggers them. It also runs the shared daily purges of deleted
// users and expired OAuth states.
package jobs

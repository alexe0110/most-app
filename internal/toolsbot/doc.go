// Package toolsbot is the domain of Most Tools: one-off file operations without
// accounts, a catalog or a database. Service runs one allowed operation on files
// the user has sent: it takes a media slot, downloads, converts and hands the
// bytes over together with the slot, which the caller frees once the result is
// sent. Nothing is kept after that. ports.go lists what it needs from outside.
package toolsbot

// Package gdrive is a minimal Google Drive client (scope drive.file) built on the
// REST API — no SDK. It creates the user's "<root>/<category>" folders and
// caches their ids, uploads a file from memory and returns its id, and moves,
// renames, replaces, checks and trashes files for the sync worker.
package gdrive

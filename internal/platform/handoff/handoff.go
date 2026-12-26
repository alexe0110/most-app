// Package handoff holds the links between the bots of the series: the /start
// payloads that the bots agree on and the address that carries one. The bots
// cannot import each other, and a payload spelled in two places would drift.
//
// A payload names where the user comes from and what for, and nothing else: no
// file, document or user id, no name and no address. A file never travels with a
// link. A file_id is of use only to the bot that got it, so the user sends or
// forwards the file themselves, and an opened link says nothing about that.
//
// What a payload does, and whether its task is on, is for the bot that receives it.
// The username of the other bot is configuration (platform/config).
package handoff

// The payloads, "<sender>_<task>". Telegram takes up to 64 characters of A-Z, a-z,
// 0-9, "_" and "-".
const (
	// From Most Files to Most Tools, by task.
	FilesPhoto = "files_photo"
	FilesPDF   = "files_pdf"
	FilesMeta  = "files_meta"

	// ToolsSave is from Most Tools to Most Files: a result to keep.
	ToolsSave = "tools_save"
)

// Link opens the chat with the bot and hands it the payload on /start.
func Link(username, payload string) string {
	return "https://t.me/" + username + "?start=" + payload
}

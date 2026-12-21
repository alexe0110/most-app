// Package feedback is the support desk the bots share: a user writes to the
// team from their private chat, and the team answers by replying in the support
// chat. Desk holds what works the same in every bot: the in-memory mode that
// takes the user's next message (an album is one request), what it accepts, the
// header the team reads, the copy to the support chat, the hourly limit and the
// delivery of a staff reply to its author.
//
// Each bot keeps what is its own: routing (commands, buttons and the order of
// its handlers, ending its other dialogues), the storage of the links behind
// Store, the texts, the sources and the context line of the header, tracking,
// and the deletion policy (a deleted user's links resolve to ErrNotFound; a
// reply never recreates anyone).
//
// Nothing the user or the team writes passes through the bot or its logs:
// Telegram copies the messages (copyMessage, never a forward, so no staff
// account shows), and the bot keeps message ids only.
package feedback

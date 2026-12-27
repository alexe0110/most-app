package telegram

import (
	"context"
	"errors"
	"fmt"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// SyncDone redraws the document's card that says its cloud copy is being updated
// (UpdatingCards), once it is. It never sends a message: a card the user has left,
// or one the bot does not remember, stays as it is.
func (n *Notifier) SyncDone(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) error {
	if _, ok := n.updating.Get(doc); !ok {
		return nil
	}
	card, err := n.svc.Card(ctx, user, doc)
	if errors.Is(err, docsbot.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load card: %w", err)
	}
	if !card.Doc.InDrive() || card.Doc.SyncStatus != docsbot.SyncOK {
		return nil // changed again meanwhile: what comes of that is told in its turn
	}
	at, ok := n.updating.Get(doc)
	if !ok {
		return nil
	}
	text, kb := cardText(card), cardView{card: card, orig: n.origin(at), yandexFolder: n.yandexFolder}.keyboard()
	err = n.out.TryEdit(ctx, at.chat, at.msg, text, kb)
	if shown, ok := n.updating.Get(doc); !ok || shown != at {
		// The user pressed a button of the card during the edit, which may have
		// overwritten a rename prompt: a text typed now must not become the title.
		n.dropRename(at.chat, at.msg)
	}
	if err = n.out.IgnoreBlocked(ctx, err); err != nil && !tg.IsMessageGone(err) {
		return fmt.Errorf("edit card: %w", err)
	}
	return nil
}

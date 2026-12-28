package telegram

import (
	"context"
	"strconv"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// list shows the catalog of categories.
func (d *docs) list(ctx context.Context, b *bot.Bot, u *models.Update) {
	user, ok := userID(ctx)
	if !ok {
		return
	}
	cat, err := d.svc.Catalog(ctx, user)
	if err != nil {
		d.fail(ctx, b, u.Message.Chat.ID, "catalog", err)
		return
	}
	text, kb := renderCatalog(cat)
	d.out(b).Send(ctx, u.Message.Chat.ID, text, kb)
}

// runSearch answers a typed query. It records the search here, not in Service.Search:
// that is also used to redraw the results on "back", and only this entry point
// knows the user asked a new question.
func (d *docs) runSearch(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, query string) {
	found, err := d.svc.Search(ctx, user, query, 1)
	if err != nil {
		d.fail(ctx, b, chatID, "search", err)
		return
	}
	if !found.BlankQuery {
		empty := len(found.Docs) == 0
		d.svc.Track(ctx, user, docsbot.EventSearch, docsbot.EventProps{Empty: &empty})
	}
	text, kb := renderFound(found)
	if id := d.out(b).Send(ctx, chatID, text, kb); id != 0 && !found.BlankQuery {
		d.searches.Set(originKey{chatID, id}, query)
	}
}

// onInlineSwitch applies the wanted inline-mode state from d:inl:<1|0> and
// shows its section of the settings in place of the message.
func (d *docs) onInlineSwitch(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg || len(p.data.args) < 1 || (p.data.args[0] != "1" && p.data.args[0] != "0") {
		return // the callback is already answered; a malformed payload changes nothing
	}
	on := p.data.args[0] == "1"
	if err := d.svc.SetInlineEnabled(ctx, p.user, on); err != nil {
		d.fail(ctx, b, p.chatID, "set inline enabled", err)
		return
	}
	d.log.InfoContext(ctx, "inline mode switched", "user_id", p.user, "enabled", on)
	d.showSettings(ctx, b, p, settingsInline)
}

// myDocsKeyboard is a single "Мои документы" button back to the catalog.
func myDocsKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: btnMyDocs, CallbackData: docCB(actListBack, "")},
	}}}
}

// editCatalog replaces a message with the category catalog.
func (d *docs) editCatalog(ctx context.Context, b *bot.Bot, user docsbot.UserID, chatID int64, msgID int) {
	cat, err := d.svc.Catalog(ctx, user)
	if err != nil {
		d.fail(ctx, b, chatID, "catalog", err)
		return
	}
	text, kb := renderCatalog(cat)
	d.out(b).Edit(ctx, chatID, msgID, text, kb)
}

// onListCat opens (or pages) a category, editing the list message in place.
func (d *docs) onListCat(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	user, chatID, msgID := p.user, p.chatID, p.msgID
	cat, ok := p.data.category()
	if !ok { // a retired category or a garbled button
		d.editCatalog(ctx, b, user, chatID, msgID)
		return
	}
	page := 1
	if len(p.data.args) > 1 {
		page, _ = strconv.Atoi(p.data.args[1]) // garbled: CategoryPage shows the first page
	}
	cp, err := d.svc.CategoryPage(ctx, user, cat, page)
	if err != nil {
		d.fail(ctx, b, chatID, "category page", err)
		return
	}
	text, kb := renderCategoryPage(cp)
	d.out(b).Edit(ctx, chatID, msgID, text, kb)
}

func (d *docs) onListBack(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	cat, err := d.svc.Catalog(ctx, user)
	if err != nil {
		d.fail(ctx, b, chatID, "catalog", err)
		return
	}
	text, kb := renderCatalog(cat)
	d.out(b).Edit(ctx, chatID, msgID, text, kb)
}

// onSearchBack shows a page of the message's own search in its place: the pager of
// the results and «К списку» of a card opened from them.
func (d *docs) onSearchBack(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	page := 1
	if len(p.data.args) > 0 {
		page, _ = strconv.Atoi(p.data.args[0]) // garbled: Search shows the first page
	}
	d.editSearch(ctx, b, p, page)
}

// editSearch re-runs at page the search the pressed message answers; without a
// remembered query it shows the catalog.
func (d *docs) editSearch(ctx context.Context, b *bot.Bot, p press, page int) {
	q, ok := d.searches.Get(p.at())
	if !ok {
		d.editCatalog(ctx, b, p.user, p.chatID, p.msgID)
		return
	}
	found, err := d.svc.Search(ctx, p.user, q, page)
	if err != nil {
		d.fail(ctx, b, p.chatID, "search", err)
		return
	}
	d.searches.Set(p.at(), q) // paging keeps the results alive
	text, kb := renderFound(found)
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, kb)
}

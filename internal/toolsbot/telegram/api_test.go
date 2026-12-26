package telegram_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/go-telegram/bot/models"
)

// call is one request the bot made to Telegram; text is a caption too.
type call struct{ method, chat, text string }

// posted is a message of the bot as the user sees it now.
type posted struct {
	id      int
	text    string // or the caption
	name    string // of the file, "" if there is none
	data    []byte
	buttons []models.InlineKeyboardButton
	html    bool
	preview bool // of a link in the text
	deleted bool
}

// api is the Bot API without a network, so a test may run it on a fake clock.
type api struct {
	mu      sync.Mutex // guards the fields: album answers come from timers
	calls   []call
	chat    []*posted
	answers map[string]string              // by method; "": ok
	down    bool                           // no request gets through
	on      map[string]func(*http.Request) // runs before the answer to a method, unlocked
}

func (a *api) Do(r *http.Request) (*http.Response, error) {
	if err := r.ParseMultipartForm(64 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return nil, err
	}
	method := path.Base(r.URL.Path)
	a.mu.Lock()
	act := a.on[method]
	a.mu.Unlock()
	if act != nil {
		act(r)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, call{method: method, chat: r.FormValue("chat_id"), text: r.FormValue("text") + r.FormValue("caption")})
	if a.down { // as http.Client fails: the error carries the URL, token and all
		return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: errors.New("connection refused")}
	}
	if err := r.Context().Err(); err != nil {
		return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: err}
	}
	body := a.answers[method]
	if body == "" {
		var err error
		if body, err = a.apply(method, r); err != nil {
			return nil, err
		}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// The HTML Telegram takes, as far as the bot uses it.
var (
	knownTag    = regexp.MustCompile(`</?(b|i|code|blockquote|tg-emoji)>|<blockquote expandable>|<tg-emoji emoji-id="\d+">|<a href="[^"<>]*">|</a>`)
	knownEntity = regexp.MustCompile(`&(lt|gt|amp|quot|#\d+);`)
)

// apply changes the chat as Telegram would and returns the answer.
func (a *api) apply(method string, r *http.Request) (string, error) {
	const ok = `{"ok":true,"result":true}`
	if r.FormValue("parse_mode") == string(models.ParseModeHTML) {
		rest := knownEntity.ReplaceAllString(knownTag.ReplaceAllString(r.FormValue("text")+r.FormValue("caption"), ""), "")
		if strings.ContainsAny(rest, "<>&") {
			return `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`, nil
		}
	}
	switch method {
	case "sendMessage", "sendDocument":
		m := &posted{id: 100 + len(a.chat), text: r.FormValue("text") + r.FormValue("caption"), buttons: buttonsOf(r),
			html: r.FormValue("parse_mode") == string(models.ParseModeHTML), preview: !strings.Contains(r.FormValue("link_preview_options"), `"is_disabled":true`)}
		if method == "sendDocument" {
			for _, part := range r.MultipartForm.File {
				f, err := part[0].Open()
				if err != nil {
					return "", err
				}
				if m.data, err = io.ReadAll(f); err != nil {
					return "", err
				}
				m.name = part[0].Filename
			}
		}
		a.chat = append(a.chat, m)
		return fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, m.id), nil
	case "editMessageText", "editMessageReplyMarkup", "deleteMessage":
		for _, m := range a.chat {
			if strconv.Itoa(m.id) != r.FormValue("message_id") || m.deleted {
				continue
			}
			switch method {
			case "deleteMessage":
				m.deleted = true
				return ok, nil
			case "editMessageText":
				m.text, m.html = r.FormValue("text"), r.FormValue("parse_mode") == string(models.ParseModeHTML)
			}
			m.buttons = buttonsOf(r)
			return ok, nil
		}
		return `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`, nil
	}
	return ok, nil
}

func buttonsOf(r *http.Request) []models.InlineKeyboardButton {
	var kb models.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(r.FormValue("reply_markup")), &kb); err != nil {
		return nil
	}
	return slices.Concat(kb.InlineKeyboard...)
}

// all returns the calls so far.
func (a *api) all() []call {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]call(nil), a.calls...)
}

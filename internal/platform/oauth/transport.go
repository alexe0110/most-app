package oauth

import (
	"context"
	"io"
	"net/http"
	"sync"

	"golang.org/x/oauth2"
)

// maxDrain bounds the part of a refused answer read so its connection can be reused.
const maxDrain = 2 << 10

// userTransport sends requests with the user's access token. A token the provider
// refuses is replaced and the request sent once more: a provider may withdraw a
// token before its expiry, and that alone does not mean the grant is gone. The
// second answer is final. It keeps ctx because it carries the connection the
// caller works under (WithGeneration), which a request's own ctx does not; it
// lives only as long as the client built for that ctx.
type userTransport struct {
	ctx         context.Context
	s           *Service
	userID, bot string

	mu  sync.Mutex
	tok *oauth2.Token
}

// RoundTrip implements http.RoundTripper.
func (t *userTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tok, err := t.token("")
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close() // nothing was read from it
		}
		return nil, err
	}
	resp, err := send(req, req.Body, tok)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	body, ok := bodyAgain(req)
	if !ok {
		return resp, nil
	}
	// Best effort, for the connection only: the answer is known.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrain))
	_ = resp.Body.Close()
	if tok, err = t.token(tok.AccessToken); err != nil {
		if body != nil {
			_ = body.Close() // nothing was read from it
		}
		return nil, err
	}
	return send(req, body, tok)
}

// token returns the token to send, a new one if the last was rejected or expired.
func (t *userTransport) token(rejected string) (*oauth2.Token, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tok.Valid() && t.tok.AccessToken != rejected {
		return t.tok, nil
	}
	tok, err := t.s.token(t.ctx, t.userID, t.bot, rejected)
	if err != nil {
		return nil, err
	}
	t.tok = tok
	return tok, nil
}

// send sends a copy of req, which a RoundTripper must not change.
func send(req *http.Request, body io.ReadCloser, tok *oauth2.Token) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Body = body
	tok.SetAuthHeader(out)
	return http.DefaultTransport.RoundTrip(out)
}

// bodyAgain returns req's body from the start; ok is false if it can be read only once.
func bodyAgain(req *http.Request) (body io.ReadCloser, ok bool) {
	if req.Body == nil || req.Body == http.NoBody {
		return req.Body, true
	}
	if req.GetBody == nil {
		return nil, false
	}
	body, err := req.GetBody()
	return body, err == nil
}

package oauth

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/oauth2"
)

// accountKeyInfo separates the account key from the token cipher, which uses
// the same TOKEN_ENC_KEY. Changing it changes every account key.
const accountKeyInfo = "most-app account key v1"

// accountKeyer turns a provider's account id into an opaque local key: a keyed
// hash, so the database never holds the provider's id. The same account always
// gets the same key under one TOKEN_ENC_KEY.
type accountKeyer struct {
	secret []byte
}

// newAccountKeyer derives the hashing key from the base64 TOKEN_ENC_KEY.
func newAccountKeyer(keyB64 string) (accountKeyer, error) {
	key, err := decodeKey(keyB64)
	if err != nil {
		return accountKeyer{}, err
	}
	secret, err := hkdf.Key(sha256.New, key, nil, accountKeyInfo, sha256.Size)
	if err != nil {
		return accountKeyer{}, fmt.Errorf("derive account key: %w", err)
	}
	return accountKeyer{secret: secret}, nil
}

// key returns the account key of subject at provider. The provider is part of
// the hash, so equal ids at two providers never collide.
func (k accountKeyer) key(provider, subject string) string {
	mac := hmac.New(sha256.New, k.secret)
	mac.Write([]byte(provider))
	mac.Write([]byte{0})
	mac.Write([]byte(subject))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Admission is what a new grant may do to the stored integration of its
// provider.
type Admission struct {
	// OtherAccount refuses the grant: the provider is active for another account.
	OtherAccount bool
	// AccountChanged reports a grant for another account than the provider's
	// previous, inactive one.
	AccountChanged bool
}

// Admit compares a new grant's account with the provider's stored integration
// (the zero Integration when there is none). An active grant can only be
// replaced by a verified consent for the same account.
func Admit(stored Integration, accountKey string) Admission {
	if stored.Status == StatusActive {
		return Admission{OtherAccount: stored.AccountKey == "" || accountKey == "" || stored.AccountKey != accountKey}
	}
	return Admission{AccountChanged: stored.AccountKey != "" && accountKey != "" && stored.AccountKey != accountKey}
}

// AccountKeyOf returns the account key of subject, the provider's id of an
// account (such as a file owner's), as a grant by that account would get it.
// "" stays "": an unknown id names no account.
func (s *Service) AccountKeyOf(subject string) string {
	if subject == "" {
		return ""
	}
	return s.keys.key(s.provider.Name, subject)
}

// errNoSubject means the provider answered without an account id.
var errNoSubject = errors.New("oauth provider: no account id")

// accountKey asks the provider which account granted tok and returns its key;
// "" with a nil error when the provider has no lookup.
func (s *Service) accountKey(ctx context.Context, tok *oauth2.Token) (string, error) {
	if s.provider.Subject == nil {
		return "", nil
	}
	subject, err := s.provider.Subject(ctx, s.httpClient, tok)
	if err != nil {
		return "", err
	}
	if subject == "" {
		return "", errNoSubject
	}
	return s.AccountKeyOf(subject), nil
}

// grantAccount is the account key of a fresh consent. A failed lookup refuses
// the consent unless the provider's lookup is optional; then the account stays
// unknown. The logged error carries a status at most, never the answer.
func (s *Service) grantAccount(ctx context.Context, tok *oauth2.Token) (string, bool) {
	key, err := s.accountKey(ctx, tok)
	if err == nil {
		return key, true
	}
	if s.provider.SubjectOptional {
		s.log.WarnContext(ctx, "oauth account lookup failed, account unknown", "provider", s.provider.Name, "err", err)
		return "", true
	}
	s.log.InfoContext(ctx, "oauth account lookup failed", "provider", s.provider.Name, "err", err)
	return "", false
}

// fillAccount records the account of a grant stored before accounts were
// known, once its token was refreshed. Best effort: a failure keeps the account
// unknown until the next refresh. An optional lookup is not repeated here: it
// may never work, and every refresh would pay for it. The caller holds the
// per-user lock.
func (s *Service) fillAccount(ctx context.Context, userID, bot string, ig Integration, tok *oauth2.Token) {
	if ig.AccountKey != "" || ig.Status != StatusActive || s.provider.Subject == nil || s.provider.SubjectOptional {
		return
	}
	key, err := s.accountKey(ctx, tok)
	if err != nil {
		s.log.WarnContext(ctx, "oauth account lookup failed", "provider", s.provider.Name, "user_id", userID, "err", err)
		return
	}
	if err := s.store.SetAccountKey(ctx, userID, bot, s.provider.Name, key, ig); err != nil {
		s.log.WarnContext(ctx, "store oauth account failed", "provider", s.provider.Name, "user_id", userID, "err", err)
	}
}

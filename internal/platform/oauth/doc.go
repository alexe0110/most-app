// Package oauth runs an OAuth flow for one provider per Service (Google or
// Yandex, see Provider): build the consent URL (one-time state + PKCE), handle the
// callback, store an encrypted refresh token, hand out authenticated HTTP clients
// and revoke access. Storage is via the Store port, which a bot's postgres
// adapter implements, so platform never imports a bot.
package oauth

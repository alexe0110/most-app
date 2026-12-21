// Package stars is the Telegram Stars payment protocol the bots share, with no
// I/O: the one currency, versioned order references (OrderRef) that bind an
// invoice to a bot, a product, a payer and an expiry, the checks before a
// charge (Catalog.Check), and the facts of a charge with what they mean
// (Charge, Classify, Subscription).
//
// Shared: the transport (platform/tg: invoices, subscription links, the
// ledger, refunds), order references and classification. Per bot: what a
// charge buys (a time grant, credits), free quotas, settings, its own payments
// table and writes, what a refund takes back, and the deletion policy. There is
// no shared user, wallet or payments table: each bot settles its own charges in
// its own schema, and treats a reference as opaque: only this package splits
// one.
//
// Bot domains may import it (depguard: stickerdomain), so it imports neither
// the Telegram SDK nor I/O. Test fixtures over the SDK models: starstest.
package stars

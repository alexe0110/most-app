package docsbot

import "context"

// AccountKey is the opaque key of a cloud account (platform/oauth derives it
// from the provider's account id); "" while the account is unknown. The domain
// only compares keys, never reads them.
type AccountKey string

// Binding is the user's chosen cloud as one read sees it: the provider, whether
// its connection works, the account it is connected to and the connection's
// generation, which grows with every consent. Work that starts under a binding
// records its outcome only while the generation is still the same.
type Binding struct {
	Provider   Provider // the chosen cloud, "" for none
	Active     bool     // the connection to Provider works
	Account    AccountKey
	Generation int64
}

// Cloud is the active cloud: Provider while its connection works, else "".
func (b Binding) Cloud() Provider {
	if !b.Active {
		return ""
	}
	return b.Provider
}

// CanUpload reports that an upload can start under the binding: the connection
// works and it is known whose account the file would go to.
func (b Binding) CanUpload() bool { return b.Active && b.Account != "" }

// CopyClass is where a document's cloud copy lives relative to a Binding.
type CopyClass int

// Copy classes.
const (
	// CopyNone: the document has no cloud copy.
	CopyNone CopyClass = iota
	// CopyOwn: in the chosen cloud, in the account it is connected to.
	CopyOwn
	// CopyUnverified: in the chosen cloud, but the copy's or the connection's
	// account is unknown. It is shown as the connection's own; changing it on
	// Google Drive needs proof of its owner first.
	CopyUnverified
	// CopyOtherAccount: in the chosen cloud, in another account. The bot never
	// changes it.
	CopyOtherAccount
	// CopyOtherCloud: in another cloud, or no cloud is chosen.
	CopyOtherCloud
)

// Copy classifies the document's cloud copy. A document without one (no
// provider: the remote id and the provider go together) has none, whatever
// its stale account says.
func (b Binding) Copy(d Document) CopyClass {
	if d.BackupProvider == "" {
		return CopyNone
	}
	return b.Classify(d.BackupProvider, d.BackupAccount)
}

// Classify places a copy in provider, held by account ("" unknown), relative
// to the binding. Only two known, different accounts differ.
func (b Binding) Classify(provider Provider, account AccountKey) CopyClass {
	switch {
	case b.Provider == "" || provider != b.Provider:
		return CopyOtherCloud
	case account == "" || b.Account == "":
		return CopyUnverified
	case account == b.Account:
		return CopyOwn
	default:
		return CopyOtherAccount
	}
}

// Acts reports whether the bot may follow edits on the copy: an active
// connection, and the copy is its own or not proven to be another's.
func (b Binding) Acts(d Document) bool {
	c := b.Copy(d)
	return !d.BackupReason.Manual() && b.Active && (c == CopyOwn || (c == CopyUnverified && b.Provider == ProviderGoogle))
}

// CopyBinding records which account holds a copy, proven under the binding of
// Generation. It applies only to the same copy (Provider, RemoteID) while it is
// still unverified and the generation still current.
type CopyBinding struct {
	Provider   Provider
	RemoteID   string
	Account    AccountKey
	Generation int64
}

type bindingKey struct{}

// WithBinding carries the connection expected by an operation to its adapters.
func WithBinding(ctx context.Context, binding Binding) context.Context {
	return context.WithValue(ctx, bindingKey{}, binding)
}

// ExpectedBinding reads the connection that a cloud operation started under.
func ExpectedBinding(ctx context.Context) (Binding, bool) {
	binding, ok := ctx.Value(bindingKey{}).(Binding)
	return binding, ok
}

// CloudTarget carries the provider and generation of a queued operation,
// without storing account keys in retained job arguments.
type CloudTarget struct {
	Provider   Provider
	Generation int64
}
type queuedCloudKey struct{}

// WithQueuedCloud carries the queued upload's intended cloud/account. A nil
// target is a job written before account bindings were introduced.
func WithQueuedCloud(ctx context.Context, target *CloudTarget) context.Context {
	return context.WithValue(ctx, queuedCloudKey{}, target)
}

func matchesQueuedCloud(ctx context.Context, current Binding) bool {
	target, exists := ctx.Value(queuedCloudKey{}).(*CloudTarget)
	if !exists {
		return true
	}
	if target == nil {
		return false
	}
	return target.Provider == current.Provider && target.Generation == current.Generation
}

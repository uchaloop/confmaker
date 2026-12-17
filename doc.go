// Package confmaker loads typed application configuration from environment variables.
//
// Use [Load] for one configuration. For several, use [MakeLoader], register
// each struct with [Loader.Register], call [Loader.Load], then read [Handle.Value].
// The loader calls root SetDefaults methods before decoding and root Validate
// methods after successful decoding. All handles publish together on success.
// Treat returned maps, slices and pointers as read-only.
//
// # ENV declarations
//
// A leaf tagged env:"SERVICE_HOST" reads SERVICE_HOST for an unnamed
// registration or PRIMARY_SERVICE_HOST for registration "primary".
// An env:"prefix=POOL_" tag on a nested struct prepends POOL_ to its leaves.
// [WithPrefix] replaces the instance prefix. [WithSharedFields] omits the
// instance prefix for leaves and prefix subtrees marked shared. Registration
// identity is the Go type and original name. Separate registrations may share
// keys. Only declared keys are read. [WithEnv] supplies a replacement ENV map.
//
// Missing optional variables preserve defaults. The required flag requires
// presence and nonempty requires both presence and nonempty raw text. Scalars and whole-field
// text decoders take text input. Collections normally take JSON and present
// values replace their defaults. Use envDoc on a leaf to describe its input.
//
// # Errors and diagnostics
//
// [ConfigErrors] extracts structural problems from a load error. Use
// [ConfigError.Kind] to classify failures. Message text may change.
// Ordinary parse errors preserve their causes for errors.Is and errors.As.
// [WithDiagnostics] enables independent [Loader.Report] snapshots, including
// field outcomes. Reports omit values, messages and causes. The secret flag
// and [SensitiveValue] mark the final key sensitive across the loader. Secret
// parse errors omit decoder causes. Root validation errors preserve all their
// causes, so validators must keep secrets out of the entire error chain.
//
// [Loader.LoadContext] supports cooperative cancellation. The initiating
// caller controls the load. Other callers can cancel their own wait.
// Subsequent calls return the published outcome.
//
// # Manifests
//
// [Loader.Manifest] describes the registered set. [Manifest] describes one
// type in isolation. [IncludeDefaults] enables evaluation of fresh defaults.
// Secret defaults are redacted before rendering. Package confexport writes
// JSON, Markdown and ENV examples. Package confcli supplies a describe flag.
package confmaker

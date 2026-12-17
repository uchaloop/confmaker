# confmaker

<p align="center"><img src="logo.png" alt="confmaker" width="240"></p>

[![Go Reference](https://pkg.go.dev/badge/github.com/uchaloop/confmaker/v3.svg)](https://pkg.go.dev/github.com/uchaloop/confmaker/v3) [![CI](https://github.com/uchaloop/confmaker/actions/workflows/ci.yml/badge.svg)](https://github.com/uchaloop/confmaker/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/tag/uchaloop/confmaker?label=release)](https://github.com/uchaloop/confmaker/tags) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Load typed Go configuration from environment variables.** Declare fields on ordinary structs, register them at startup and use the same schema to describe the ENV keys your application reads. The runtime package uses only the Go standard library.

[Install](#installation) · [Quick start](#quick-start) · [Lifecycle](#how-it-works) · [Names and instances](#names-and-instances) · [Declarations](#env-declarations) · [Diagnostics](#errors-and-diagnostics) · [Manifest](#manifest-and-exports) · [Sensitive fields](#sensitive-fields) · [Testing](#testing) · [Reference](#reference)

confmaker v3 requires Go 1.27.0 or later. For production builds, use the
latest security patch of a supported Go release. On Go 1.27, use at least
1.27.5 for the [JSON decoding fix](https://pkg.go.dev/vuln/GO-2026-7038).

## Installation

```sh
go get github.com/uchaloop/confmaker/v3
```

## Quick start

```go
package main

import (
	"fmt"
	"log"
	"time"

	"github.com/uchaloop/confmaker/v3"
)

type StoreConfig struct {
	Host    string        `env:"HOST,nonempty"`
	Timeout time.Duration `env:"TIMEOUT"`
}

func (c *StoreConfig) SetDefaults() {
	c.Timeout = 30 * time.Second
}

func (c StoreConfig) Validate() error {
	if c.Timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}

	return nil
}

func main() {
	cfg, err := confmaker.Load[StoreConfig]("store")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println(cfg.Host, cfg.Timeout)
}
```

Run with `STORE_HOST=db:5432 go run .`. The result is `db:5432 30s`.
Configuration types need no confmaker import; defaults and validation are ordinary
Go methods. The loader calls these two hooks on the root configuration. Fields
can implement their own decoding methods.

## How it works

For one configuration, use `Load[T]`. For several, create a `MakeLoader()`,
register every configuration, call `Load()`, then read each handle's `Value()`.

1. Check all declarations and conflicts. Any error here stops the load before ENV lookup, `SetDefaults()`, field decoding or `Validate()`. A configured diagnostic handler still receives the failure report.
2. Snapshot the declared ENV keys, then create fresh configurations and call root `SetDefaults()` methods.
3. Decode each present value, checking for cancellation between fields.
4. Run root `Validate()` after successful parsing of that configuration.
5. Publish values only if the whole set succeeds.

Loading is one-shot: subsequent calls return the same result. `Value()` never
starts loading. A registration made after loading starts is rejected.

Missing optional variables retain their defaults. Present values replace entire
fields, including collections.
`LoadContext` supports cooperative cancellation; see [Loader.LoadContext] for
ownership and waiting rules. Configuration maps, slices and pointers are shared:
treat loaded configurations as read-only.

## Names and instances

Register the same type under distinct names:

```go
loader := confmaker.MakeLoader()

primary := loader.Register[StoreConfig]("primary")
replica := loader.Register[StoreConfig]("replica", confmaker.WithPrefix("READ_DB_"))

if err := loader.Load(); err != nil {
	return err
}

primaryConfig, err := primary.Value()
if err != nil {
	return err
}

replicaConfig, err := replica.Value()
if err != nil {
	return err
}

fmt.Println(primaryConfig.Host, replicaConfig.Host)
```

This fragment reuses `StoreConfig` from the quick start and runs inside a function
returning an error. It reads `PRIMARY_HOST` and `READ_DB_HOST`.
Registration identity consists of the Go type and the original name. Different
types may use the same name, including the empty name. An unnamed registration
has no instance prefix by default. Named registrations accept lowercase ASCII letters,
digits and interior `_`, `-` and `.`. The name `read-replica` produces
`READ_REPLICA_`. Use `WithPrefix("EU_")` to replace the instance prefix or
`WithPrefix("")` to disable it. The handle retains the original name.

## ENV declarations

| Field tag | Behavior |
| --- | --- |
| `env:"HOST"` | Read the resolved key. An absent optional variable retains its default. |
| `env:"PORT,required"` | Require presence, then decode the raw text, including an empty string. |
| `env:"HOST,nonempty"` | Require presence and nonempty raw text. |
| `env:"TOKEN,secret"` | Mark the resolved key sensitive throughout this loader. |
| `env:"USER,shared"` | Omit the instance prefix when the registration uses `WithSharedFields()`. |
| `env:"prefix=POOL_,shared"` | Apply a nested prefix to a struct held by value. Sharing applies throughout the subtree. |
| `env:"-"` | Skip the field and its subtree. |
| `envDoc:"Service host"` | Supply a literal description on a declared leaf. |

For example, a field tagged `env:"LIMIT"` inside `env:"prefix=POOL_,shared"`
reads `REPLICA_POOL_LIMIT` for registration `replica`. With
`WithSharedFields()`, it reads `POOL_LIMIT`. Each field reads exactly one
key. Undeclared variables are ignored. Duplicate keys within a registration
are errors, while separate registrations may consume the same key.

After applying nested prefixes and the instance prefix selected by the shared
field rules, confmaker checks the final ENV key against `^[A-Z_][A-Z0-9_]*$` at
registration. For example, a root field tagged `env:"2FA_TOKEN"` in registration
`app` resolves to `APP_2FA_TOKEN`. With `WithPrefix("")`, the final key is
`2FA_TOKEN`, so registration fails because the key starts with a digit.
Uppercase ASCII is confmaker's naming convention. For the POSIX environment
variable naming rules, see [POSIX.1-2024, §8.1](https://pubs.opengroup.org/onlinepubs/9799919799/basedefs/V1_chap08.html).

Scalars, durations and whole-field text decoders accept raw text. Supported arrays
and slices use JSON arrays by default, and maps use JSON objects. For example, set
`PORTS='[8080,9090]'` for a slice of integers. Ordinary fixed arrays require
their exact length. For ordinary maps and slices, JSON `null` clears the
field. A present collection replaces its default, including when empty.
Custom text decoding takes precedence over custom JSON decoding. Supported
collection types may implement their own JSON decoder.

A struct held by value normally groups nested ENV fields. To bind a struct
directly to one ENV key, implement `encoding.TextUnmarshaler`. A JSON decoder
alone does not make a standalone struct an ENV field.

JSON collections such as `[]Server` and `map[string]Server` can contain
ordinary or recursive structs. Use JSON tags for their members. Only the
collection declares an ENV variable. Byte slices and byte arrays use base64
JSON strings by default. Pointer elements may be `null`. Pointer keys and
nested pointers are unsupported. See [Sensitive fields](#sensitive-fields)
for redaction across a collection.

## Errors and diagnostics

`Load` aggregates problems. `ConfigErrors(err)` extracts structured kinds and
configuration/field names; also handle the original error, since not every error
is a `ConfigError`. Ordinary causes support `errors.Is` and `errors.As`.
Error messages may change between releases. Use `ConfigErrors` and the `Kind`
field for control flow. For ordinary JSON fields, `errors.AsType` can also
extract a native JSON error and its JSON pointer.

Sensitive parse errors retain `ErrorParse` and the variable name but discard
the decoder cause. This applies to every registration reading the same key,
including when a nested member makes the collection sensitive.

```go
loader := confmaker.MakeLoader(confmaker.WithDiagnostics())
loader.Register[StoreConfig]("store")

err := loader.Load()
report := loader.Report() // Available even when loading fails.
```

Reports contain no values, defaults, error messages or panic payloads. Each registration reports its Go type, original name and field outcomes.
Report snapshots are independent. See [Loader.Report] for states and [LoadReport]
for fields. A successful field does not imply that the entire configuration passed.

`WithDiagnosticHandler` enables collection and invokes a callback after the result
is published, on success or ordinary failure. Loading panic skips the callback,
propagates to the caller and leaves later load calls returning `ErrLoadPanicked`.
See [WithDiagnosticHandler] for callback and concurrency guarantees.

## Manifest and exports

`loader.Manifest()` describes all registrations without reading ENV. Each v3 JSON entry identifies the Go type and original instance name. Variables include the final key, relative field path and input format (`text` or `json`). Add
`IncludeDefaults()` to evaluate fresh defaults explicitly. It never uses loaded
values. Use `Manifest[T](name, opts...)` for an isolated type. Select an entry from a loader manifest to preserve sensitivity shared with its other registrations.

### Prepare once, export in several formats

```go
document, err := loader.Manifest(confmaker.IncludeDefaults())
if err != nil {
	return err
}

if err := confexport.WriteMarkdown(writer, document); err != nil {
	return err
}
```

Import `github.com/uchaloop/confmaker/v3/confexport`. Its `WriteJSON`,
`WriteMarkdown` and `WriteEnvExample` functions accept a prepared manifest and
never load configuration or run user methods. The caller owns the writer and files.
The ENV template emits an assignment for a shared key only when every reader
has the same safe rendered default. Otherwise it emits a commented placeholder.
Writer errors may leave partial output.

Schema errors return no manifest. Default-render failures stay in
`document.Problems`; inspect them when every default must render. Sensitive fields
are always redacted and are never marshaled. See [DefaultInfo] for default states
and [ManifestResult] for the result contract.

JSON defaults with custom JSON or text encoders but no corresponding decoder are
marked `unrenderable`. Custom JSON decoders without an encoder are also
`unrenderable`; their ENV loading remains supported.
For types with a text decoder, confmaker renders scalar and JSON defaults
with `encoding.TextAppender` when available. If `AppendText` fails, rendering
fails without retrying `MarshalText`. Types that implement both methods
should produce the same text and errors with either method.
For paired custom codecs, the application owns their round-trip consistency;
manifest generation does not execute decoders to verify it.

### Optional application flag

Import `github.com/uchaloop/confmaker/v3/confcli` to add
`-describe=env|markdown|json` to your application:

```go
isHandled, err := confcli.Describe(loader, args, writer, confmaker.IncludeDefaults())
if err != nil {
	return err
}

if isHandled {
	return nil
}

return loader.Load()
```

Register configurations before this fragment. `args` contains command-line
arguments without the executable name, and `writer` is an `io.Writer`.
`Describe` accepts a loader or another `ManifestSource`, such as `*confx.App`.
With a loader, defaults are evaluated only with explicit `IncludeDefaults()`.
Other sources receive the supplied manifest options and control their own default policy.

The helper uses a private flag set. `-help` prints usage and returns `true, nil`;
unknown flags and positional arguments return errors. Handle errors before deciding
whether to continue startup. For applications with their own flags, use
`MakeDescribeFlag` on your `*flag.FlagSet`, then `Requested` and `Write`.
`confcli` does not load ENV, manage files or exit the process.

## Sensitive fields

Mark a leaf with `env:"TOKEN,secret"` or implement `interface { IsSensitive() }`
on its type. The loader recognizes value and pointer receivers without calling
the method. For nested configuration structs, mark each sensitive leaf
explicitly. Child fields do not inherit the parent marker.

Inside a JSON collection, a sensitive element, map key, map value or member
tagged `env:",secret"` marks the entire ENV key sensitive for every registration
in the loader. For custom codecs the check includes private and JSON-ignored
fields. Mark the key explicitly when a codec obtains secrets outside its
declared fields.

With `github.com/uchaloop/secret/v2` v2.2.0, declare a secret directly in the field type:

```go
type Config struct {
	Password secret.Secret `env:"PASSWORD"`
}
```

The manifest marks `PASSWORD` as secret and redacts its default. See the
[runnable example](example_test.go).

Tags only protect confmaker operations, not a returned ordinary string. Dedicated
secret types protect later formatting separately. Validate errors remain the
application's responsibility. Keep secrets out of validation messages and all wrapped or joined causes.

## Testing

Use `WithEnv` for isolated tests. It copies a complete replacement environment;
`WithEnv(nil)` means an empty environment, not a fallback to process ENV.

```go
cfg, err := confmaker.Load[struct {
	Port int `env:"PORT,required"`
}]("server", confmaker.WithEnv(map[string]string{
	"SERVER_PORT": "8080",
}))
if err != nil {
	t.Fatal(err)
}

if cfg.Port != 8080 {
	t.Fatalf("port = %d, want 8080", cfg.Port)
}
```

## Reference

- [Core API and runnable examples](https://pkg.go.dev/github.com/uchaloop/confmaker/v3)
- [Manifest exporters](https://pkg.go.dev/github.com/uchaloop/confmaker/v3/confexport)
- [Application describe flag](https://pkg.go.dev/github.com/uchaloop/confmaker/v3/confcli)
- [Fx adapter](https://github.com/uchaloop/confx)
- [Changelog](CHANGELOG.md), [contributing](CONTRIBUTING.md), [security policy](SECURITY.md)
- [MIT license](LICENSE)

[Loader.LoadContext]: https://pkg.go.dev/github.com/uchaloop/confmaker/v3#Loader.LoadContext
[Loader.Report]: https://pkg.go.dev/github.com/uchaloop/confmaker/v3#Loader.Report
[LoadReport]: https://pkg.go.dev/github.com/uchaloop/confmaker/v3#LoadReport
[WithDiagnosticHandler]: https://pkg.go.dev/github.com/uchaloop/confmaker/v3#WithDiagnosticHandler
[DefaultInfo]: https://pkg.go.dev/github.com/uchaloop/confmaker/v3#DefaultInfo
[ManifestResult]: https://pkg.go.dev/github.com/uchaloop/confmaker/v3#ManifestResult

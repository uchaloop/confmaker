# Contributing

Bug fixes, documentation improvements and focused feature proposals are welcome.
Discuss new features and incompatible changes in an issue before implementing them.
For bug reports, include a minimal reproduction, the Go and confmaker versions,
and the expected and actual behavior. Use synthetic configuration values.
For suspected vulnerabilities, follow [SECURITY.md](SECURITY.md) instead of
opening a public issue with disclosure details.

## Project scope

confmaker centralizes explicit application configuration through ENV. It owns
configuration registration, declaration checks, defaults, parsing, validation,
manifest generation and load diagnostics. Applications receive a prepared
environment at startup; deployment infrastructure can populate it from Vault
or other systems without confmaker knowing where the values originated.

Reading configuration files, fetching secrets from external systems and managing
application lifecycle are outside this library's responsibility. `WithEnv`
accepts an explicit set of variables, particularly for isolated tests; it does
not introduce source discovery or merging. Uber Fx integration belongs in
[confx](https://github.com/uchaloop/confx), while configuration rules remain here.

## Source map

The root package keeps configuration policy in one package. Files group related
stages; they are not separate APIs or layers requiring additional abstractions.

| File | Responsibility |
| --- | --- |
| [doc.go](doc.go) | Package overview and public usage contracts. |
| [loader.go](loader.go) | Registration, handles, load lifecycle, default construction and publication. |
| [options.go](options.go) | Loader settings, configuration names and ENV prefixes. |
| [schema.go](schema.go) | Field and tag discovery, supported types, registration errors, identity conflicts and shared-key sensitivity. |
| [env.go](env.go) | ENV snapshots, field assignment and configuration validation callbacks. |
| [codec.go](codec.go) | Plain and text codecs, field codec selection and default rendering. |
| [json.go](json.go) | JSON codecs, shape hints and JSON-specific checks. |
| [manifest.go](manifest.go) | Manifest schema, inspection and default evaluation. |
| [diagnostics.go](diagnostics.go) | Load reports and diagnostic publication. |
| [error.go](error.go) | Error categories, wrapping and safe parse-error descriptions. |

Start with `doc.go`, then follow `loader.go` -> `schema.go` -> `env.go` ->
`codec.go` / `json.go`. Read `manifest.go` and `diagnostics.go` for inspection
and reporting.

Tests are grouped by behavior. [env_test.go](env_test.go) covers ENV snapshots, declared and ignored keys, and shared fields across registrations. `codec_text_test.go`,
`codec_render_test.go` and `json_render_test.go` cover custom codecs and rendering;
`secret_test.go` covers sensitivity. Loader lifecycle, cancellation and manifest
checks stay in separate test files. Shared manifest helpers live at the end of
`manifest_test.go`; benchmarks and fuzz targets have their own files.

The public package [confcli](confcli/describe.go) documents and implements the describe flag.
[confexport/example_test.go](confexport/example_test.go) shows how to write ENV,
JSON and Markdown from a prepared manifest using the public API.
[confexport/manifest_export_test.go](confexport/manifest_export_test.go) covers prepared manifests and JSON and Markdown output. The root test suite includes `integration/secret`.

## Branches and commits

Start a short-lived branch from an up-to-date `main` and target `main` in
this repository, including when contributing from a fork. Use a short
English branch name such as `fix/json-text-defaults`, `feat/manifest-option`,
`docs/default-config-example`, `refactor/field-parser` or `ci/release-checks`.

Start the commit subject with the full source branch name and a short
description of the change. Keep that prefix when squashing a PR.

```text
fix/json-text-defaults: reject defaults without a text encoder
feat/manifest-option: add manifest export option
chore/prepare-v3.1.0: prepare v3.1.0
```

## Release versions

Follow [Semantic Versioning](https://semver.org/). Use a patch for compatible
fixes, a minor release for compatible features and a new major version for
incompatible changes. Check the [Go module path requirements](https://go.dev/doc/modules/version-numbers)
when changing the major version.

Prepare the next release on `chore/prepare-vX.Y.Z` and merge it into `main`.
After push CI succeeds, sign the annotated `vX.Y.Z` tag on the verified
commit. Pushing the tag starts the Release workflow. Never move or replace
a published tag. Reserve temporary `release/X.Y.Z` branches for maintenance
of an older line.

## Development

Use the Go version required by [go.mod](go.mod) or a compatible newer version.
Format changed Go files with `gofmt`, then run:

```sh
go test -race ./...
go vet ./...
```

CI checks formatting and module files, builds the packages, runs vet,
Staticcheck and race tests, and compares each public package with the
stable baseline using `apidiff`. Review behavioral changes separately.

Tests should verify behavior useful to callers. Add a regression test for a bug
fix and cover changed public behavior. Keep internal tests when they protect
meaningful properties such as concurrency, secret handling or codec correctness;
avoid tests that merely mirror implementation details. Support performance claims
with relevant benchmarks and before/after results.

## Test scenarios

Describe behavior in English in `tests/<area>/*_test_cases.scenarios`.
Place the top-level Go test names on one comma-separated comment line
above each scenario. Use Given for the initial state, When for the action
and Then for the observable result. Keep assertions and table cases in Go.
Update the scenario and its tests together when behavior changes.

Include secret integration tests under `tests/integration`. Examples,
benchmarks, fuzz targets and individual subtests need no separate entry.

## Coverage

CI runs `go test -count=1 -race -cover -timeout=3m ./...` and prints coverage
for each package in the test log. Test failures block CI and releases.
Coverage has no minimum threshold.

To inspect uncovered lines locally, run the following commands from the module root.

```sh
go test -count=1 -race -coverprofile=coverage.out ./...
go tool cover -html=coverage.out
```

## Code style

- Choose names that explain purpose. Use `Make…` / `make…` for constructors.
- Prefer early returns or loop continuation when they reduce nesting; do not
  replace straightforward control flow with `goto` for speculative optimization.
- Handle errors explicitly before returning successful results. Preserve partial
  results only where the function's contract requires them.
- Separate logical steps with blank lines, keeping a call and its error check
  together. Use `len(value)` for string emptiness checks.
- Use anonymous structs for one-use internal data shapes; retain named types when
  they are reused, carry methods, or form a public contract. Apply the same code
  style to README and GoDoc examples.
- Write GoDoc for callers: describe behavior, guarantees and relevant limits.
  Keep implementation code self-explanatory and omit inline commentary.
  Retain required compiler directives and tool annotations.

## Public naming exceptions

Preserve the v3 names `Variable.Required`, `Variable.NotEmpty`,
`Variable.Secret`, `Handle.BelongsTo` and `confcli.DescribeFlag.Requested`.
Keep ENV tags and exported JSON keys stable.

## Compatibility and pull requests

Keep each pull request focused. Explain the problem, resulting behavior and
validation performed. Update examples and documentation when behavior changes,
and add a concise entry under the current unreleased version in [CHANGELOG.md](CHANGELOG.md).

Review ENV names and tags, parsing, default semantics, error categories and
the exported manifest schema alongside Go signatures. Explain any changes
to these contracts in the PR.

Never include real credentials in code, examples, fixtures or issue reports.
Preserve secret handling and the absence of values from diagnostic reports.
Manifest exports may contain non-secret defaults, so those must be safe to share.

## Changelog style

- Add user-visible changes under `## [Unreleased]`. Use short English entries
  in the past tense. Explain how to migrate from any `**Breaking:**` change.
- Group entries under `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed` and
  `Security`, in that order. Omit empty categories.
- During release preparation, move the entries under a dated heading such as
  `## [3.1.0] - 2026-12-17`. Keep `## [Unreleased]` at the top. The Release
  workflow uses the dated section as its release notes.
- Put link definitions at the end, starting with `[Unreleased]` comparing
  the newest version tag with `HEAD`. List versions in descending order.
  Compare each version with its predecessor and link the first release to
  its tag page. Preserve documented exceptions for retracted tags.

## Secret integration tests

Use `secret.Secret` from `github.com/uchaloop/secret/v2` in tests, benchmarks and
examples. The runtime package uses only the standard library. Tests in
[secret_test.go](secret_test.go) also exercise a user-defined `IsSensitive()`
marker. See the [integration tests](integration/secret/README.md) for cross-registration
redaction and export coverage.

# Secret integration tests

This package tests confmaker against `github.com/uchaloop/secret/v2`.
It checks loading into `secret.Secret` and `*secret.Secret`, redaction in all three
manifest exports, and value-free diagnostics. When a secret and an ordinary field
read the same ENV key, the tests verify redaction and the parse error chain in
both registration orders.

Run `go test -race ./...` from the repository root to include these tests.

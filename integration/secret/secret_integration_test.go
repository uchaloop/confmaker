package confmaker_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confexport"
	"github.com/uchaloop/secret/v2"
)

type secretConfig struct {
	Password secret.Secret  `env:"PASSWORD"`
	Empty    secret.Secret  `env:"EMPTY"`
	Pointer  *secret.Secret `env:"POINTER"`
}

type rejectedSecret struct{ secret.Secret }

type secretDecodeError struct{ input string }

type secretListConfig struct {
	Password []*secret.Secret `env:"PASSWORD"`
}

type numericConfig struct {
	Password int `env:"PASSWORD"`
}

func (c *secretConfig) SetDefaults() {
	c.Password = secret.New("private-default")
	c.Empty = secret.New("")
}

func (e *secretDecodeError) Error() string { return "decoder rejected " + e.input }

func (*rejectedSecret) UnmarshalText(raw []byte) error {
	return &secretDecodeError{input: string(raw)}
}

func (c *numericConfig) SetDefaults() { c.Password = 12345 }

func TestSecretLoadAndDescription(t *testing.T) {
	tests := []struct {
		name               string
		isPasswordProvided bool
	}{
		{name: "default"},
		{name: "environment", isPasswordProvided: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"APP_POINTER": "private-pointer"}
			if tt.isPasswordProvided {
				env["APP_PASSWORD"] = "private-env"
			}

			loader := confmaker.MakeLoader(confmaker.WithEnv(env), confmaker.WithDiagnostics())
			handle := loader.Register[secretConfig]("app")
			manifest, err := loader.Manifest(confmaker.IncludeDefaults())
			if err != nil {
				t.Fatal(err)
			}
			for _, write := range []func(io.Writer, confmaker.ManifestResult) error{
				confexport.WriteEnvExample,
				confexport.WriteJSON,
				confexport.WriteMarkdown,
			} {
				var output bytes.Buffer

				if err := write(&output, manifest); err != nil {
					t.Fatal(err)
				}

				if strings.Contains(output.String(), "private-") {
					t.Fatal("manifest disclosed a secret")
				}
			}

			if err := loader.Load(); err != nil {
				t.Fatal(err)
			}

			cfg, err := handle.Value()
			if err != nil {
				t.Fatal(err)
			}

			expected, source := "private-default", confmaker.SourceDefault
			if tt.isPasswordProvided {
				expected, source = "private-env", confmaker.SourceEnv
			}

			if cfg.Password.Reveal() != expected || !cfg.Empty.IsZero() || cfg.Pointer.Reveal() != "private-pointer" {
				t.Fatal("incorrect secret loading")
			}

			report := loader.Report()
			variables := report.Configs[0].Variables
			if variables[0].Source != source || variables[1].Source != confmaker.SourceZero ||
				variables[2].Source != confmaker.SourceEnv {
				t.Fatal("incorrect diagnostic sources")
			}

			encoded, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}

			if strings.Contains(string(encoded), "private-") {
				t.Fatal("diagnostics disclosed a secret")
			}

			cfg.Password.Clear()
			again, err := handle.Value()
			if err != nil {
				t.Fatal(err)
			}

			if again.Password.Reveal() != expected {
				t.Fatal("clearing a returned value changed the loader's secret")
			}
		})
	}
}

func TestEmbeddedSecretParseErrorIsSanitized(t *testing.T) {
	_, err := confmaker.Load[struct {
		Password rejectedSecret `env:"PASSWORD"`
	}]("app", confmaker.WithEnv(map[string]string{"APP_PASSWORD": "private-input"}))
	problems := confmaker.ConfigErrors(err)
	if err == nil || len(problems) != 1 || problems[0].Kind != confmaker.ErrorParse {
		t.Fatal("expected a secret parse error")
	}

	_, isExposed := errors.AsType[*secretDecodeError](err)
	if strings.Contains(err.Error(), "private-input") || isExposed {
		t.Fatal("secret parser input or cause escaped")
	}
}

func TestSharedKeyInheritsSecretType(t *testing.T) {
	const input = "private-nonnumeric-input"
	tests := []struct {
		name          string
		isSecretFirst bool
	}{
		{name: "secret-first", isSecretFirst: true},
		{name: "number-first"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"PASSWORD": input}))
			baseKeys := confmaker.WithPrefix("")
			if tt.isSecretFirst {
				loader.Register[secretConfig]("secret", baseKeys)
				loader.Register[numericConfig]("number", baseKeys)
			} else {
				loader.Register[numericConfig]("number", baseKeys)
				loader.Register[secretConfig]("secret", baseKeys)
			}

			manifest, err := loader.Manifest(confmaker.IncludeDefaults())
			if err != nil {
				t.Fatal(err)
			}
			found := make(map[string]bool)
			for _, config := range manifest.Configs {
				for _, variable := range config.Variables {
					if variable.Name != "PASSWORD" {
						continue
					}
					found[config.InstanceName] = true
					if !variable.Secret || variable.Default.State != confmaker.DefaultRedacted ||
						len(variable.Default.Text) != 0 {
						t.Errorf("PASSWORD default was not redacted for %q", config.InstanceName)
					}
				}
			}
			if !found["secret"] || !found["number"] {
				t.Fatalf("PASSWORD registrations: %v", found)
			}

			err = loader.Load()
			problems := confmaker.ConfigErrors(err)
			if len(problems) != 1 {
				t.Fatalf("got %d load problems, want one", len(problems))
			}
			problem := problems[0]
			if problem.Kind != confmaker.ErrorParse ||
				problem.InstanceName != "number" ||
				problem.VariableName != "PASSWORD" ||
				problem.FieldPath != "Password" {
				t.Fatal("expected a parse error on number.Password for PASSWORD")
			}
			_, isExposed := errors.AsType[*strconv.NumError](err)
			if strings.Contains(err.Error(), input) || isExposed || errors.Is(err, strconv.ErrSyntax) {
				t.Fatal("numeric parser input or cause escaped through the shared key")
			}
		})
	}
}

func TestSharedSecretPointerCollection(t *testing.T) {
	t.Parallel()

	const (
		input   = `["synthetic-value",null]`
		invalid = "synthetic-invalid"
	)

	cfg, err := confmaker.Load[secretListConfig]("", confmaker.WithEnv(map[string]string{"PASSWORD": input}))
	if err != nil || len(cfg.Password) != 2 || cfg.Password[0] == nil || cfg.Password[1] != nil {
		t.Fatal("expected a secret and a nil element")
	}

	tests := []struct {
		name          string
		isSecretFirst bool
	}{
		{name: "secret-first", isSecretFirst: true},
		{name: "number-first"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := confmaker.MakeLoader(
				confmaker.WithDiagnostics(),
				confmaker.WithEnv(map[string]string{"PASSWORD": invalid}),
			)
			if tt.isSecretFirst {
				loader.Register[secretListConfig]("")
				loader.Register[numericConfig]("")
			} else {
				loader.Register[numericConfig]("")
				loader.Register[secretListConfig]("")
			}

			manifest, err := loader.Manifest(confmaker.IncludeDefaults())
			if err != nil || len(manifest.Configs) != 2 {
				t.Fatal("expected both registrations")
			}
			for _, config := range manifest.Configs {
				if len(config.Variables) != 1 {
					t.Fatal("expected one shared variable")
				}
				variable := config.Variables[0]
				if !variable.Secret || variable.Default.State != confmaker.DefaultRedacted ||
					len(variable.Default.Text) != 0 {
					t.Fatal("shared default was not redacted")
				}
			}

			err = loader.Load()
			problems := confmaker.ConfigErrors(err)
			if len(problems) != 2 {
				t.Fatal("expected both readers to reject the input")
			}
			for _, problem := range problems {
				if problem.Kind != confmaker.ErrorParse || problem.VariableName != "PASSWORD" {
					t.Fatal("unexpected parse problem")
				}
			}
			_, isExposed := errors.AsType[*strconv.NumError](err)
			if isExposed || errors.Is(err, strconv.ErrSyntax) ||
				strings.Contains(fmt.Sprint(err, loader.Report()), invalid) {
				t.Fatal("shared input or cause was exposed")
			}
		})
	}
}

package confmaker_test

import (
	"bytes"
	"encoding/json"
	"errors"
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

func (c *secretConfig) SetDefaults() {
	c.Password = secret.New("private-default")
	c.Empty = secret.New("")
}

func TestSecretLoadingAndDescription(t *testing.T) {
	for _, override := range []bool{false, true} {
		env := map[string]string{"APP_POINTER": "private-pointer"}
		if override {
			env["APP_PASSWORD"] = "private-env"
		}

		loader := confmaker.MakeLoader(confmaker.WithEnv(env), confmaker.WithDiagnostics())
		handle := loader.Register[secretConfig]("app")
		manifest, err := loader.Manifest(confmaker.IncludeDefaults())
		if err != nil {
			t.Fatal(err)
		}
		for _, write := range []func(io.Writer, confmaker.ManifestResult) error{confexport.WriteEnvExample, confexport.WriteJSON, confexport.WriteMarkdown} {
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
		if override {
			expected, source = "private-env", confmaker.SourceEnv
		}

		if cfg.Password.Reveal() != expected || !cfg.Empty.IsZero() || cfg.Pointer.Reveal() != "private-pointer" {
			t.Fatal("incorrect secret loading")
		}

		report := loader.Report()
		variables := report.Configs[0].Variables
		if variables[0].Source != source || variables[1].Source != confmaker.SourceZero || variables[2].Source != confmaker.SourceEnv {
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
	}
}

type rejectedSecret struct{ secret.Secret }

type secretDecodeError struct{ input string }

func (e *secretDecodeError) Error() string { return "decoder rejected " + e.input }

func (*rejectedSecret) UnmarshalText(raw []byte) error {
	return &secretDecodeError{input: string(raw)}
}

func TestEmbeddedSecretParseErrorIsSanitized(t *testing.T) {
	_, err := confmaker.Load[struct {
		Password rejectedSecret `env:"PASSWORD"`
	}]("app", confmaker.WithEnv(map[string]string{"APP_PASSWORD": "private-input"}))
	problems := confmaker.ConfigErrors(err)
	if err == nil || len(problems) != 1 || problems[0].Kind != confmaker.ErrorParse {
		t.Fatal("expected a secret parse error")
	}

	var cause *secretDecodeError
	if strings.Contains(err.Error(), "private-input") || errors.As(err, &cause) {
		t.Fatal("secret parser input or cause escaped")
	}
}

type numericConfig struct {
	Password int `env:"PASSWORD"`
}

func (c *numericConfig) SetDefaults() { c.Password = 12345 }

func TestSharedKeyInheritsSecretType(t *testing.T) {
	const input = "private-nonnumeric-input"
	for _, order := range []string{"secret-first", "number-first"} {
		t.Run(order, func(t *testing.T) {
			loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"PASSWORD": input}))
			baseKeys := confmaker.WithPrefix("")
			if order == "secret-first" {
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
					if !variable.Secret || variable.Default.State != confmaker.DefaultRedacted || variable.Default.Text != "" {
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
			if problem.Kind != confmaker.ErrorParse || problem.InstanceName != "number" || problem.VariableName != "PASSWORD" || problem.FieldPath != "Password" {
				t.Fatal("expected a parse error on number.Password for PASSWORD")
			}
			var cause *strconv.NumError
			if strings.Contains(err.Error(), input) || errors.As(err, &cause) || errors.Is(err, strconv.ErrSyntax) {
				t.Fatal("numeric parser input or cause escaped through the shared key")
			}
		})
	}
}

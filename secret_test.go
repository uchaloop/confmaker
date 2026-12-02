package confmaker

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	secret "github.com/uchaloop/confmaker/v2/internal/testsecret"
)

func TestPointerToSecretIsMasked(t *testing.T) {
	variables := manifested[struct {
		Password *secret.Secret `env:"PASSWORD"`
	}](t, "confxapp")
	if !variables[0].Secret {
		t.Fatal("a pointer to a secret was not recognised as one")
	}
}

func TestSecretBehindPointersInCollectionIsRefused(t *testing.T) {
	t.Parallel()

	cases := map[string]error{
		"map value": bindError[struct {
			Passwords map[string]***secret.Secret `env:"PASSWORDS"`
		}](t),
		"map key": bindError[struct {
			Passwords map[**secret.Secret]string `env:"PASSWORDS"`
		}](t),
		"slice": bindError[struct {
			Passwords []***secret.Secret `env:"PASSWORDS"`
		}](t),
	}

	for name, err := range cases {
		if !strings.Contains(err.Error(), "unsupported pointer shape") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseErrorBehindPointersNeverPrintsTheValue(t *testing.T) {
	t.Parallel()

	_, err := Load[struct {
		Password *secret.Secret `env:"PASSWORD,notEmpty"`
	}]("confxapp", WithEnv(map[string]string{"CONFXAPP_PASSWORD": ""}))
	if err == nil || strings.Contains(err.Error(), "FAKE") {
		t.Fatalf("got %v", err)
	}
}

type sensitiveText string

func (*sensitiveText) IsSensitive() {}

func (s *sensitiveText) UnmarshalText(b []byte) error {
	return fmt.Errorf("do-not-disclose: %w", errSensitiveInput)
}

var errSensitiveInput = errors.New("sensitive cause")

func TestSensitiveTagAndMarker(t *testing.T) {
	_, err := Load[struct {
		Password sensitiveText `env:"PASSWORD,secret"`
	}]("app", WithEnv(map[string]string{"APP_PASSWORD": "do-not-disclose"}))
	if err == nil || strings.Contains(err.Error(), "do-not-disclose") || errors.Is(err, errSensitiveInput) {
		t.Fatalf("unsafe error: %v", err)
	}
	problems := ConfigErrors(err)
	if len(problems) != 1 || problems[0].Kind != ErrorParse {
		t.Fatalf("expected sanitized parse error: %v", err)
	}
}

func TestPointerMarkerInMap(t *testing.T) {
	_, err := Load[struct {
		Tokens map[string]sensitiveText `env:"TOKENS" envFormat:"json"`
	}]("app", WithEnv(map[string]string{"APP_TOKENS": `{"key":"do-not-disclose"}`}))
	if err == nil || strings.Contains(err.Error(), "do-not-disclose") || errors.Is(err, errSensitiveInput) {
		t.Fatalf("unsafe error: %v", err)
	}
	if p := ConfigErrors(err); len(p) != 1 || p[0].Kind != ErrorParse {
		t.Fatalf("expected parse error: %v", err)
	}
}

package confexport

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/secret/v2"
)

type envExampleConfig struct {
	Host      string        `env:"HOST,nonempty" envDoc:"API address\nUse the staging endpoint"`
	Count     int           `env:"COUNT"`
	IsEnabled bool          `env:"ENABLED"`
	Token     secret.Secret `env:"TOKEN,required"`
	Labels    []string      `env:"LABELS"`
	Command   string        `env:"COMMAND"`
	Multiline string        `env:"MULTILINE"`
	Pool      struct {
		Size int `env:"SIZE" envDoc:"Pool size"`
	} `env:"prefix=POOL_"`
}

type exampleErrorWriter struct{ err error }

func (c *envExampleConfig) SetDefaults() {
	c.Host = "https://api.example.test"
	c.Labels = []string{"single"}
	c.Command = "$(touch /tmp/not-executed)"
	c.Multiline = "first\nINJECTED=value"
	c.Pool.Size = 5
	_ = c.Token.UnmarshalText([]byte("hidden-default"))
}

func (c envExampleConfig) Validate() error {
	panic("example generation must not validate")
}

func TestWriteEnvExample(t *testing.T) {
	t.Setenv("APP_HOST", "environment-must-not-appear")
	loader := makeTestLoader()
	config := loader.Register[envExampleConfig]("app")
	var output bytes.Buffer

	if err := loader.WriteEnvExample(&output); err != nil {
		t.Fatal(err)
	}

	want := "# Configuration: \"app\"\n" +
		"# API address\n# Use the staging endpoint\n# Required; must not be empty.\n" +
		"APP_HOST=https://api.example.test\n\n" +
		"# APP_COUNT=\n\n# APP_ENABLED=\n\n" +
		"# Required.\n# Secret; supply your own value.\n# APP_TOKEN=\n\n" +
		"# APP_LABELS=\n\n# APP_COMMAND=\n\n# APP_MULTILINE=\n\n" +
		"# Pool size\nAPP_POOL_SIZE=5\n\n"
	if output.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", &output, want)
	}

	if _, err := config.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
		t.Fatalf("generation changed handle state: %v", err)
	}

	variables, err := singleManifestForTest[envExampleConfig]("app")
	if err != nil || variables[0].Description != "API address\nUse the staging endpoint" ||
		variables[7].Description != "Pool size" {
		t.Fatalf("descriptions missing: %v, %v", variables, err)
	}
}

func TestWriteEnvExampleEscapesCommentContent(t *testing.T) {
	manifest := confmaker.ManifestResult{Configs: []confmaker.ConfigManifest{{Variables: []confmaker.Variable{{
		Name: "BAD\nINJECTED", Description: "first\rINJECTED=value\x00",
	}}}}}
	var output bytes.Buffer

	if err := WriteEnvExample(&output, manifest); err != nil {
		t.Fatal(err)
	}

	for _, line := range strings.Split(output.String(), "\n") {
		if len(line) != 0 && !strings.HasPrefix(line, "# ") {
			t.Fatalf("uncommented content: %q", line)
		}
	}

	if strings.ContainsRune(output.String(), 0) {
		t.Fatal("raw control character in output")
	}
}

func (w exampleErrorWriter) Write(p []byte) (int, error) { return 0, w.err }

func TestWriteEnvExampleErrors(t *testing.T) {
	loader := makeTestLoader()
	loader.Register[envExampleConfig]("app")
	errWriter := errors.New("writer failed")
	if err := loader.WriteEnvExample(exampleErrorWriter{err: errWriter}); !errors.Is(err, errWriter) {
		t.Fatalf("writer error lost: %v", err)
	}

	if err := loader.WriteEnvExample(exampleErrorWriter{}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write lost: %v", err)
	}

	loader.Register[envExampleConfig]("app")
	var output bytes.Buffer

	if err := loader.WriteEnvExample(&output); err == nil || output.Len() != 0 {
		t.Fatalf("invalid manifest wrote output: %v, %q", err, &output)
	}
}

func TestEnvExampleAssignmentSyntax(t *testing.T) {
	tests := []struct {
		input  string
		isSafe bool
	}{
		{input: "localhost", isSafe: true},
		{input: "https://api.example.test:8080/path", isSafe: true},
		{input: "-3.5", isSafe: true},
		{input: "30s", isSafe: true},
		{input: "true", isSafe: true},
		{input: ""},
		{input: "two words"},
		{input: "$TOKEN"},
		{input: "${TOKEN}"},
		{input: "`command`"},
		{input: "#comment"},
		{input: "a\nb"},
		{input: "a\rb"},
		{input: "a\x00b"},
		{input: "'quoted'"},
		{input: "\"quoted\""},
		{input: "a\\b"},
		{input: "a;b"},
		{input: "a&b"},
	}

	for _, tt := range tests {
		if isEnvExampleDefaultSafe(tt.input) != tt.isSafe {
			t.Errorf("unexpected safety for %q", tt.input)
		}
	}
}

func TestEnvExampleVariableNames(t *testing.T) {
	tests := []struct {
		input  string
		isSafe bool
	}{
		{input: "APP_URL", isSafe: true},
		{input: "_VALUE", isSafe: true},
		{input: "value2", isSafe: true},
		{input: ""},
		{input: "2VALUE"},
		{input: "APP.HOST"},
		{input: "A B"},
		{input: "A\nB"},
		{input: "A=B"},
	}

	for _, tt := range tests {
		if isEnvExampleVariableName(tt.input) != tt.isSafe {
			t.Errorf("unexpected safety for %q", tt.input)
		}
	}
}

func TestEnvExampleRequiredPlaceholder(t *testing.T) {
	loader := makeTestLoader()
	loader.Register[struct {
		URL string `env:"URL,nonempty" envDoc:"Service endpoint"`
	}]("api")
	var output bytes.Buffer

	if err := loader.WriteEnvExample(&output); err != nil {
		t.Fatal(err)
	}

	const want = "# Configuration: \"api\"\n# Service endpoint\n# Required; must not be empty.\n# API_URL=\n\n"
	if output.String() != want {
		t.Fatalf("ENV template = %q, want %q", output.String(), want)
	}
}

func TestEnvExampleSharedDefaultConflict(t *testing.T) {
	variable := func(value string) confmaker.Variable {
		return confmaker.Variable{
			Name:    "TOKEN",
			Default: confmaker.DefaultInfo{State: confmaker.DefaultRendered, Text: value},
		}
	}
	manifest := confmaker.ManifestResult{Configs: []confmaker.ConfigManifest{
		{InstanceName: "primary", Variables: []confmaker.Variable{variable("production")}},
		{InstanceName: "replica", Variables: []confmaker.Variable{variable("staging")}},
	}}
	var output bytes.Buffer

	if err := WriteEnvExample(&output, manifest); err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.String(), "# TOKEN=\n") != 2 || strings.Contains(output.String(), "production") ||
		strings.Contains(output.String(), "staging") {
		t.Fatal(output.String())
	}
}

func TestSharedDefaultMustBeRenderableByEveryRegistration(t *testing.T) {
	manifest := confmaker.ManifestResult{Configs: []confmaker.ConfigManifest{
		{Variables: []confmaker.Variable{{Name: "PORT", Default: confmaker.DefaultInfo{State: confmaker.DefaultZero}}}},
		{Variables: []confmaker.Variable{{
			Name:    "PORT",
			Default: confmaker.DefaultInfo{State: confmaker.DefaultRendered, Text: "auto"},
		}}},
	}}
	var output bytes.Buffer

	if err := WriteEnvExample(&output, manifest); err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.String(), "# PORT=\n") != 2 {
		t.Fatal(output.String())
	}
}

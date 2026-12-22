package confexport

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
)

type invalidDefaultConfig struct {
	Value invalidDefaultText `env:"VALUE"`
}

func (c *invalidDefaultConfig) SetDefaults() { c.Value = "unrenderable-default" }

func TestExportPreparedManifest(t *testing.T) {
	r := confmaker.ManifestResult{Configs: []confmaker.ConfigManifest{{
		InstanceName: "app",
		Variables: []confmaker.Variable{{
			Name:    "APP_SECRET",
			Secret:  true,
			Default: confmaker.DefaultInfo{State: confmaker.DefaultRedacted},
		}},
	}}}
	var b bytes.Buffer

	if err := WriteJSON(&b, r); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b.Bytes(), []byte(`"version": 3`)) || !bytes.Contains(b.Bytes(), []byte(`"redacted"`)) {
		t.Fatal(b.String())
	}
}

func TestWriteManifestJSON(t *testing.T) {
	t.Setenv("APP_HOST", "environment-must-not-appear")
	loader := makeTestLoader()
	handle := loader.Register[envExampleConfig]("app")
	loader.Register[struct{}]("aaa")
	var output bytes.Buffer

	if err := loader.WriteManifestJSON(&output); err != nil {
		t.Fatal(err)
	}

	var document struct {
		Version int `json:"version"`
		Configs []struct {
			Name      string           `json:"instanceName"`
			GoType    string           `json:"goType"`
			Variables []map[string]any `json:"variables"`
		} `json:"configs"`
	}

	if err := json.Unmarshal(output.Bytes(), &document); err != nil {
		t.Fatal(err)
	}

	if document.Version != 3 || len(document.Configs) != 2 || document.Configs[0].Name != "aaa" ||
		!strings.HasSuffix(document.Configs[1].GoType, "/confexport.envExampleConfig") {
		t.Fatalf("document: %+v", document)
	}

	if document.Configs[0].Variables == nil {
		t.Fatal("empty variables must be an array")
	}

	fields := document.Configs[1].Variables
	if fields[0]["name"] != "APP_HOST" ||
		fields[0]["description"] != "API address\nUse the staging endpoint" ||
		fields[0]["notEmpty"] != true ||
		fields[0]["default"].(map[string]any)["text"] != "https://api.example.test" {
		t.Fatalf("host: %#v", fields[0])
	}

	if _, isPresent := fields[3]["default"].(map[string]any)["text"]; isPresent {
		t.Fatal("secret default key present")
	}

	if fields[3]["secret"] != true || fields[3]["default"].(map[string]any)["state"] != "redacted" {
		t.Fatalf("secret metadata: %#v", fields[3])
	}

	if fields[1]["default"].(map[string]any)["state"] != "zero" {
		t.Fatalf("zero metadata: %#v", fields[1])
	}

	if strings.Contains(output.String(), "hidden-default") ||
		strings.Contains(output.String(), "environment-must-not-appear") {
		t.Fatal("runtime or secret value exposed")
	}

	if !strings.HasPrefix(output.String(), "{\n  \"version\": 3,") || !strings.HasSuffix(output.String(), "\n") {
		t.Fatal("formatting")
	}

	if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
		t.Fatalf("handle state: %v", err)
	}
}

func TestWriteManifestMarkdown(t *testing.T) {
	loader := makeTestLoader()
	loader.Register[envExampleConfig]("app")
	var output bytes.Buffer

	if err := loader.WriteManifestMarkdown(&output); err != nil {
		t.Fatal(err)
	}

	for _, text := range []string{
		"## `confexport.envExampleConfig` (`app`)\n", "Required, non-empty", "API address<br>Use the staging endpoint",
		"| `APP_TOKEN` | `Token` | `secret.Secret` | Required | Yes | - |",
		"| `APP_COUNT` | `Count` | `int` | Optional | No | - |",
	} {
		if !strings.Contains(output.String(), text) {
			t.Fatalf("missing %q:\n%s", text, &output)
		}
	}

	if strings.Contains(output.String(), "hidden-default") {
		t.Fatal("secret default exposed")
	}
}

func TestManifestMarkdownEscaping(t *testing.T) {
	got := escapeManifestMarkdownText("a|b`[link](x)<script>&_*\\\r\nnext\x00")
	want := "a&#124;b&#96;&#91;link&#93;(x)&#60;script&#62;&#38;&#95;&#42;&#92;<br>next&#92;u0000"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestManifestExportErrors(t *testing.T) {
	tests := []struct {
		name  string
		write func(*testLoader, io.Writer) error
	}{
		{name: "json", write: (*testLoader).WriteManifestJSON},
		{name: "markdown", write: (*testLoader).WriteManifestMarkdown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := makeTestLoader()
			loader.Register[envExampleConfig]("app")

			errWriter := errors.New("writer failed")
			if err := tt.write(loader, exampleErrorWriter{err: errWriter}); !errors.Is(err, errWriter) {
				t.Fatalf("writer cause: %v", err)
			}

			if err := tt.write(loader, exampleErrorWriter{}); !errors.Is(err, io.ErrShortWrite) {
				t.Fatalf("short write: %v", err)
			}

			loader.Register[envExampleConfig]("app")
			var output bytes.Buffer

			if err := tt.write(loader, &output); err == nil || output.Len() != 0 {
				t.Fatalf("invalid manifest: %v, %q", err, &output)
			}
		})
	}
}

func TestEmptyManifestJSON(t *testing.T) {
	var output bytes.Buffer

	if err := makeTestLoader().WriteManifestJSON(&output); err != nil {
		t.Fatal(err)
	}

	if output.String() != "{\n  \"version\": 3,\n  \"configs\": [],\n  \"problems\": []\n}\n" {
		t.Fatalf("empty manifest: %s", &output)
	}
}

func TestManifestExportRetainsSchema(t *testing.T) {
	manifest, err := confmaker.Manifest[invalidDefaultConfig]("app", confmaker.IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Problems) != 1 || manifest.Problems[0].Kind != confmaker.ErrorDefaultRender ||
		manifest.Problems[0].VariableName != "APP_VALUE" {
		t.Fatalf("expected a render problem for APP_VALUE, got %+v", manifest.Problems)
	}
	if len(manifest.Configs) != 1 || len(manifest.Configs[0].Variables) != 1 ||
		manifest.Configs[0].Variables[0].Default.State != confmaker.DefaultUnrenderable {
		t.Fatal("expected a single variable with an unrenderable default")
	}

	var output bytes.Buffer

	if err := WriteJSON(&output, manifest); err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Configs  []configManifestJSON `json:"configs"`
		Problems []problemJSON        `json:"problems"`
	}

	if err := json.Unmarshal(output.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Configs) != 1 || len(doc.Configs[0].Variables) != 1 {
		t.Fatal("missing JSON schema for APP_VALUE")
	}
	variable := doc.Configs[0].Variables[0]
	if variable.Name != "APP_VALUE" || variable.FieldPath != "Value" ||
		variable.Default.State != confmaker.DefaultUnrenderable || variable.Default.Text != nil {
		t.Fatalf("unexpected JSON variable: %+v", variable)
	}
	if len(doc.Problems) != 1 || doc.Problems[0].Kind != confmaker.ErrorDefaultRender ||
		doc.Problems[0].VariableName != "APP_VALUE" {
		t.Fatalf("unexpected JSON problems: %+v", doc.Problems)
	}

	output.Reset()
	if err := WriteMarkdown(&output, manifest); err != nil {
		t.Fatal(err)
	}
	const row = "| `APP_VALUE` | `Value` | `confexport.invalidDefaultText` | Optional | No | Cannot render |"
	if !strings.Contains(output.String(), row) {
		t.Fatalf("missing Markdown row for APP_VALUE: %s", &output)
	}
}

func TestManifestMarkdownCode(t *testing.T) {
	for _, value := range []string{"SERVICE_HOST", "SERVICE_", "[]string", "map[string]*int"} {
		if got := manifestMarkdownCode(value); got != "`"+value+"`" {
			t.Fatalf("identifier %q rendered as %q", value, got)
		}
	}

	for _, value := range []string{"A|B", "A`B", "A\nB", "A\x00B"} {
		if got := manifestMarkdownCode(value); got != escapeManifestMarkdownText(value) {
			t.Fatalf("unsafe identifier %q rendered as %q", value, got)
		}
	}
}

func TestMarkdownRegistrationHeadings(t *testing.T) {
	const signature = "struct { Limit int `env:\"LIMIT,required\"` }"
	manifest := confmaker.ManifestResult{Configs: []confmaker.ConfigManifest{
		{GoType: "a.test/config.Options"},
		{GoType: "b.test/config.Options", InstanceName: "replica"},
		{GoType: signature, InstanceName: "worker"},
	}}
	var out bytes.Buffer

	if err := WriteMarkdown(&out, manifest); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## `a.test/config.Options`\n",
		"## `b.test/config.Options` (`replica`)",
		"## `struct` (`worker`)\n\n```go\n" + signature + "\n```",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, &out)
		}
	}
}

func TestMarkdownUsesDeclaredPackageName(t *testing.T) {
	manifest, err := confmaker.Manifest[confmaker.Variable]("")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	if err := WriteMarkdown(&out, manifest); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "## `confmaker.Variable`\n") {
		t.Fatal(out.String())
	}
}

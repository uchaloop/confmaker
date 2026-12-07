package confmaker

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var errMarshalDefault = errors.New("default cannot be marshaled")

type brokenText int

func (*brokenText) UnmarshalText([]byte) error { return nil }

func (*brokenText) MarshalText() ([]byte, error) { return nil, errMarshalDefault }

type brokenTextConfig struct {
	Value brokenText `env:"VALUE"`
}

func (c *brokenTextConfig) SetDefaults() { c.Value = 1 }

type displayInt int

func (displayInt) String() string { return "display only" }

func TestLoadDoesNotRenderDefaults(t *testing.T) {
	if _, err := Load[brokenTextConfig]("app", WithEnv(nil)); err != nil {
		t.Fatal(err)
	}
	r, err := Manifest[brokenTextConfig]("app", IncludeDefaults())
	if err != nil || len(r.Problems) != 1 || r.Problems[0].VariableName != "APP_VALUE" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestPointerMarshalerInMapRoundTrips(t *testing.T) {
	original := map[pointerMarshaled]pointerMarshaled{{n: 7}: {n: 9}}
	raw, err := renderJSON(reflect.ValueOf(original))
	if err != nil || raw != `{"7":"9"}` {
		t.Fatalf("render: %q, %v", raw, err)
	}

	parsed, err := parseInto[map[pointerMarshaled]pointerMarshaled](t, raw)
	if err != nil || !reflect.DeepEqual(parsed, original) {
		t.Fatalf("round trip: %v, %v", parsed, err)
	}
}

func TestRenderingUsesScalarSyntaxNotStringer(t *testing.T) {
	original := displayInt(42)
	raw, err := renderValue(reflect.ValueOf(original))
	if err != nil || raw != "42" {
		t.Fatalf("render: %q, %v", raw, err)
	}

	parsed, err := parseInto[displayInt](t, raw)
	if err != nil || parsed != original {
		t.Fatalf("round trip: %v, %v", parsed, err)
	}
}

type encodeOnlyInt int

func (encodeOnlyInt) MarshalText() ([]byte, error) { return []byte("not an integer"), nil }

func TestMarshalOnlyScalarUsesItsParserSyntax(t *testing.T) {
	raw, err := renderValue(reflect.ValueOf(encodeOnlyInt(7)))
	if err != nil || raw != "7" {
		t.Fatalf("render: %q, %v", raw, err)
	}
}

func TestManifestRequiresEncoderForCustomDecoder(t *testing.T) {
	r, err := Manifest[struct {
		Value countedByte `env:"VALUE"`
	}]("app", IncludeDefaults())
	if err != nil || len(r.Problems) != 0 || r.Configs[0].Variables[0].Default.State != DefaultZero {
		t.Fatalf("zero default should not render: %+v %v", r, err)
	}
}

type duplicateTextKey int

func (*duplicateTextKey) UnmarshalText([]byte) error { return nil }

func (duplicateTextKey) MarshalText() ([]byte, error) { return []byte("same"), nil }

func TestDuplicateEncodedMapKeysAreRejected(t *testing.T) {
	value := map[duplicateTextKey]string{1: "a", 2: "b"}
	if _, err := renderJSON(reflect.ValueOf(value)); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate map text: %v", err)
	}
}

func TestManifestAggregatesMarshalErrors(t *testing.T) {
	l := MakeLoader()
	l.Register[brokenTextConfig]("a")
	l.Register[brokenTextConfig]("b")
	r, err := l.Manifest(IncludeDefaults())
	if err != nil || len(r.Problems) != 2 || r.Problems[0].InstanceName != "a" || r.Problems[1].InstanceName != "b" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestDefaultsRenderForCollections(t *testing.T) {
	type config struct {
		Brokers []string          `env:"BROKERS"`
		Tiers   map[string]int    `env:"TIERS"`
		Timeout *time.Duration    `env:"TIMEOUT"`
		Absent  *int              `env:"ABSENT"`
		Labels  map[string]string `env:"LABELS"`
	}

	var cfg config
	cfg.Brokers = []string{"a:9092", "b:9092"}
	cfg.Tiers = map[string]int{"pro": 9, "basic": 1}
	timeout := 30 * time.Second
	cfg.Timeout = &timeout

	bindings, err := compileSchema(reflect.TypeFor[config](), "CONFXAPP_", false)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}

	variables := make([]Variable, len(bindings))
	for i, b := range bindings {
		variables[i].Name = b.Name
	}
	problems := evaluateDefaults(descriptor{fields: bindings, defaults: func() any { return &cfg }}, variables)
	if len(problems) != 0 {
		t.Fatal(problems)
	}

	rendered := make(map[string]string, len(variables))
	for _, b := range variables {
		rendered[b.Name] = b.Default.Text
	}

	want := map[string]string{
		"CONFXAPP_BROKERS": `["a:9092","b:9092"]`,
		"CONFXAPP_TIERS":   `{"basic":1,"pro":9}`,
		"CONFXAPP_TIMEOUT": "30s",
		"CONFXAPP_ABSENT":  "",
		"CONFXAPP_LABELS":  "",
	}

	for name, expected := range want {
		if rendered[name] != expected {
			t.Errorf("%s rendered as %q, want %q", name, rendered[name], expected)
		}
	}
}

type nestedNilDefaultConfig struct {
	Items  []**string          `env:"ITEMS"`
	Values map[string]**string `env:"VALUES"`
}

func (c *nestedNilDefaultConfig) SetDefaults() {
	var inner *string
	c.Items = []**string{&inner, &inner}
	c.Values = map[string]**string{"key": &inner}
}

func TestNestedPointerDefaultsRejectedBeforeLoad(t *testing.T) {
	_, err := Load[nestedNilDefaultConfig]("app", WithEnv(nil))
	if p := ConfigErrors(err); len(p) != 2 || p[0].Kind != ErrorDeclaration || p[1].Kind != ErrorDeclaration {
		t.Fatalf("expected declaration errors: %v", err)
	}
}

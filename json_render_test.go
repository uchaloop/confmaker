package confmaker

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"math"
	"reflect"
	"strconv"
	"testing"
)

type dualTextEncoder struct {
	calls *[]string
	err   error
}

type jsonEncodeOnly int

type jsonStreamEncodeOnly int

type textEncodeOnly int

type textAppendOnly int

type asymmetricJSONDefaults struct {
	Legacy []jsonEncodeOnly                  `env:"LEGACY"`
	Stream map[string][]jsonStreamEncodeOnly `env:"STREAM"`
	Text   []textEncodeOnly                  `env:"TEXT"`
	Append []textAppendOnly                  `env:"APPEND"`
}

type pairedJSONNumber int

type jsonDecodeOnly int

type jsonStreamDecodeOnly int

type decoderOnlyDefaults struct {
	Legacy []jsonDecodeOnly                  `env:"LEGACY"`
	Stream map[string][]jsonStreamDecodeOnly `env:"STREAM"`
}

type pairedJSONDefault struct {
	Values []pairedJSONNumber `env:"VALUES"`
}

type jsonNaNDefault struct {
	Values []map[floatStructKey]int `env:"VALUES"`
}

func (jsonEncodeOnly) MarshalJSON() ([]byte, error) { return []byte(`"encoded"`), nil }

func (*jsonStreamEncodeOnly) MarshalJSONTo(e *jsontext.Encoder) error {
	return e.WriteToken(jsontext.String("encoded"))
}

func (textEncodeOnly) MarshalText() ([]byte, error) { return []byte("encoded"), nil }

func (textAppendOnly) AppendText(dst []byte) ([]byte, error) { return append(dst, "encoded"...), nil }

func (c *asymmetricJSONDefaults) SetDefaults() {
	c.Legacy = []jsonEncodeOnly{7}
	c.Stream = map[string][]jsonStreamEncodeOnly{"key": {7}}
	c.Text = []textEncodeOnly{7}
	c.Append = []textAppendOnly{7}
}

func (v pairedJSONNumber) MarshalJSON() ([]byte, error) { return json.Marshal(strconv.Itoa(int(v))) }

func (v *pairedJSONNumber) UnmarshalJSON(raw []byte) error {
	var text string

	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return err
	}
	*v = pairedJSONNumber(n)

	return nil
}

func (v *jsonDecodeOnly) UnmarshalJSON(raw []byte) error {
	return (*pairedJSONNumber)(v).UnmarshalJSON(raw)
}

func (v *jsonStreamDecodeOnly) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}

	return (*pairedJSONNumber)(v).UnmarshalJSON(raw)
}

func (c *decoderOnlyDefaults) SetDefaults() {
	c.Legacy = []jsonDecodeOnly{7}
	c.Stream = map[string][]jsonStreamDecodeOnly{"key": {7}}
}

func (c *pairedJSONDefault) SetDefaults() { c.Values = []pairedJSONNumber{7} }

func (c *jsonNaNDefault) SetDefaults() {
	c.Values = []map[floatStructKey]int{{{Number: math.NaN()}: 1}}
}

func (*dualTextEncoder) UnmarshalText([]byte) error { return nil }

func (v dualTextEncoder) AppendText(dst []byte) ([]byte, error) {
	*v.calls = append(*v.calls, "append")
	if v.err != nil {
		return nil, v.err
	}

	return append(dst, "encoded"...), nil
}

func (v dualTextEncoder) MarshalText() ([]byte, error) {
	*v.calls = append(*v.calls, "marshal")
	if v.err != nil {
		return nil, v.err
	}

	return []byte("encoded"), nil
}

func TestJSONDecoderOnlyDefaults(t *testing.T) {
	m, err := Manifest[decoderOnlyDefaults]("app", IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range m.Configs[0].Variables {
		if v.Default.State != DefaultUnrenderable || len(v.Default.Text) != 0 {
			t.Errorf("unsafe default for %s: %+v", v.Name, v.Default)
		}
	}
	if len(m.Problems) != 2 {
		t.Errorf("expected two default problems, got %+v", m.Problems)
	}

	cfg, err := Load[decoderOnlyDefaults]("app", WithEnv(map[string]string{
		"APP_LEGACY": `["8"]`,
		"APP_STREAM": `{"key":["9"]}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Legacy, []jsonDecodeOnly{8}) ||
		!reflect.DeepEqual(cfg.Stream["key"], []jsonStreamDecodeOnly{9}) {
		t.Fatalf("custom decoding changed: %+v", cfg)
	}
}

func TestJSONPairedCodecsRemainSupported(t *testing.T) {
	m, err := Manifest[pairedJSONDefault]("app", IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	d := m.Configs[0].Variables[0].Default
	if d.State != DefaultRendered || d.Text != `["7"]` {
		t.Fatalf("default: %+v", d)
	}
	cfg, err := Load[pairedJSONDefault]("app", WithEnv(map[string]string{"APP_VALUES": d.Text}))
	if err != nil || !reflect.DeepEqual(cfg.Values, []pairedJSONNumber{7}) {
		t.Fatalf("round trip: %+v %v", cfg, err)
	}
}

func TestJSONAsymmetricDefaultEncoders(t *testing.T) {
	m, err := Manifest[asymmetricJSONDefaults]("app", IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range m.Configs[0].Variables {
		if v.Default.State != DefaultUnrenderable || len(v.Default.Text) != 0 {
			t.Errorf("unsafe default for %s: %+v", v.Name, v.Default)
		}
	}
	if len(m.Problems) != 4 {
		t.Errorf("expected four default problems, got %+v", m.Problems)
	}
	cfg, err := Load[asymmetricJSONDefaults]("app", WithEnv(map[string]string{
		"APP_LEGACY": "[8]",
		"APP_STREAM": `{"key":[8]}`,
		"APP_TEXT":   "[8]",
		"APP_APPEND": "[8]",
	}))
	if err != nil ||
		!reflect.DeepEqual(cfg.Legacy, []jsonEncodeOnly{8}) ||
		!reflect.DeepEqual(cfg.Stream["key"], []jsonStreamEncodeOnly{8}) ||
		!reflect.DeepEqual(cfg.Text, []textEncodeOnly{8}) ||
		!reflect.DeepEqual(cfg.Append, []textAppendOnly{8}) {
		t.Fatalf("numeric load changed: %+v %v", cfg, err)
	}
}

func TestJSONRejectsNonReflexiveDefaultKeys(t *testing.T) {
	m, err := Manifest[jsonNaNDefault]("app", IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	if m.Configs[0].Variables[0].Default.State != DefaultUnrenderable || len(m.Problems) != 1 {
		t.Fatalf("invalid default exported: %+v", m)
	}
}

func TestTextAppenderPriority(t *testing.T) {
	t.Parallel()

	failure := errors.New("append failed")
	tests := []struct {
		name     string
		isJSON   bool
		expected string
		err      error
	}{
		{name: "scalar", expected: "encoded"},
		{name: "collection", isJSON: true, expected: `["encoded"]`},
		{name: "scalar error", err: failure},
		{name: "collection error", isJSON: true, err: failure},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				calls []string
				text  string
				err   error
			)

			value := dualTextEncoder{calls: &calls, err: tt.err}
			if tt.isJSON {
				text, err = renderJSON(reflect.ValueOf([]dualTextEncoder{value}))
			} else {
				text, err = renderValue(reflect.ValueOf(value))
			}
			if !errors.Is(err, tt.err) || text != tt.expected {
				t.Fatalf("text %q, error %v", text, err)
			}
			if len(calls) != 1 || calls[0] != "append" {
				t.Fatalf("unexpected encoder calls %v", calls)
			}
		})
	}
}

package confmaker

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"math"
	"reflect"
	"strconv"
	"testing"
)

type jsonEncodeOnly int

func (jsonEncodeOnly) MarshalJSON() ([]byte, error) { return []byte(`"encoded"`), nil }

type jsonStreamEncodeOnly int

func (*jsonStreamEncodeOnly) MarshalJSONTo(e *jsontext.Encoder) error {
	return e.WriteToken(jsontext.String("encoded"))
}

type textEncodeOnly int

func (textEncodeOnly) MarshalText() ([]byte, error) { return []byte("encoded"), nil }

type textAppendOnly int

func (textAppendOnly) AppendText(dst []byte) ([]byte, error) { return append(dst, "encoded"...), nil }

type asymmetricJSONDefaults struct {
	Legacy []jsonEncodeOnly                  `env:"LEGACY" envFormat:"json"`
	Stream map[string][]jsonStreamEncodeOnly `env:"STREAM" envFormat:"json"`
	Text   []textEncodeOnly                  `env:"TEXT" envFormat:"json"`
	Append []textAppendOnly                  `env:"APPEND" envFormat:"json"`
}

func (c *asymmetricJSONDefaults) SetDefaults() {
	c.Legacy = []jsonEncodeOnly{7}
	c.Stream = map[string][]jsonStreamEncodeOnly{"key": {7}}
	c.Text = []textEncodeOnly{7}
	c.Append = []textAppendOnly{7}
}

type pairedJSONNumber int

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

type jsonDecodeOnly int

func (v *jsonDecodeOnly) UnmarshalJSON(raw []byte) error {
	return (*pairedJSONNumber)(v).UnmarshalJSON(raw)
}

type jsonStreamDecodeOnly int

func (v *jsonStreamDecodeOnly) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}

	return (*pairedJSONNumber)(v).UnmarshalJSON(raw)
}

type decoderOnlyDefaults struct {
	Legacy []jsonDecodeOnly                  `env:"LEGACY" envFormat:"json"`
	Stream map[string][]jsonStreamDecodeOnly `env:"STREAM" envFormat:"json"`
}

func (c *decoderOnlyDefaults) SetDefaults() {
	c.Legacy = []jsonDecodeOnly{7}
	c.Stream = map[string][]jsonStreamDecodeOnly{"key": {7}}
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
	if !reflect.DeepEqual(cfg.Legacy, []jsonDecodeOnly{8}) || !reflect.DeepEqual(cfg.Stream["key"], []jsonStreamDecodeOnly{9}) {
		t.Fatalf("custom decoding changed: %+v", cfg)
	}
}

type pairedJSONDefault struct {
	Values []pairedJSONNumber `env:"VALUES" envFormat:"json"`
}

func (c *pairedJSONDefault) SetDefaults() { c.Values = []pairedJSONNumber{7} }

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
	if err != nil || !reflect.DeepEqual(cfg.Legacy, []jsonEncodeOnly{8}) || !reflect.DeepEqual(cfg.Stream["key"], []jsonStreamEncodeOnly{8}) || !reflect.DeepEqual(cfg.Text, []textEncodeOnly{8}) || !reflect.DeepEqual(cfg.Append, []textAppendOnly{8}) {
		t.Fatalf("numeric load changed: %+v %v", cfg, err)
	}
}

type jsonNaNDefault struct {
	Values []map[floatStructKey]int `env:"VALUES" envFormat:"json"`
}

func (c *jsonNaNDefault) SetDefaults() {
	c.Values = []map[floatStructKey]int{{{Number: math.NaN()}: 1}}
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

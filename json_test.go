package confmaker

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJSONRejectsNonReflexiveKeys(t *testing.T) {
	for _, raw := range []string{`[{"NaN":1}]`, `[{"1":2,"NaN":3}]`} {
		_, err := Load[struct {
			Values []map[floatStructKey]int `env:"VALUES"`
		}]("app", WithEnv(map[string]string{"APP_VALUES": raw}))
		p := ConfigErrors(err)
		var semantic *json.SemanticError
		if len(p) != 1 || p[0].Kind != ErrorParse || p[0].VariableName != "APP_VALUES" || !errors.As(err, &semantic) {
			t.Fatalf("expected contextual parse error, got %v", err)
		}
	}
}

func TestJSONTextNaNValuesRemainSupported(t *testing.T) {
	type config struct {
		Values map[floatStructKey]floatStructKey `env:"VALUES"`
	}
	cfg, err := Load[config]("app", WithEnv(map[string]string{"APP_VALUES": `{"1":"NaN","2":"3"}`}))
	if err != nil || !math.IsNaN(cfg.Values[floatStructKey{Number: 1}].Number) || cfg.Values[floatStructKey{Number: 2}].Number != 3 {
		t.Fatalf("text values: %+v %v", cfg, err)
	}
	raw, err := renderJSON(reflect.ValueOf(cfg.Values))
	if err != nil || raw != `{"1":"NaN","2":"3"}` {
		t.Fatalf("text values failed to render: %s %v", raw, err)
	}

	_, err = Load[struct {
		Values map[floatStructKey]int `env:"VALUES,secret"`
	}]("app", WithEnv(map[string]string{"APP_VALUES": `{"NaN":1}`}))
	if err == nil || strings.Contains(err.Error(), "NaN") {
		t.Fatalf("secret key parse error: %v", err)
	}
}

type hintJSONSlice []string

func (v *hintJSONSlice) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}

	*v = hintJSONSlice{text}
	return nil
}

type hintJSONMap map[string]string

func (v *hintJSONMap) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var text string
	if err := json.UnmarshalDecode(dec, &text); err != nil {
		return err
	}

	*v = hintJSONMap{"value": text}
	return nil
}

type hintDualSlice []string

func (v *hintDualSlice) UnmarshalText(raw []byte) error {
	*v = hintDualSlice{string(raw)}
	return nil
}

func (*hintDualSlice) UnmarshalJSON([]byte) error {
	return errors.New("JSON method must not override the text codec")
}

func TestJSONCustomDecoderEmptyHint(t *testing.T) {
	t.Run("UnmarshalJSON", func(t *testing.T) { checkCustomJSONHint(t, hintJSONSlice{"value"}) })
	t.Run("UnmarshalJSONFrom", func(t *testing.T) { checkCustomJSONHint(t, hintJSONMap{"value": "value"}) })
}

func checkCustomJSONHint[T any](t *testing.T, want T) {
	t.Helper()
	for _, raw := range []string{"", " \t\n"} {
		_, err := loadJSONValue[T](raw)
		if err == nil || !strings.Contains(err.Error(), "custom JSON decoder") {
			t.Fatalf("expected a custom decoder hint, got %v", err)
		}
		for _, misleading := range []string{"write []", "write {}", "write null", "or null", "JSON string"} {
			if strings.Contains(err.Error(), misleading) {
				t.Fatalf("hint assumes the custom decoder's representation: %v", err)
			}
		}
	}

	got, err := loadJSONValue[T](`"value"`)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("custom decoder did not load: got %v, error %v", got, err)
	}
}

type hintTextSlice []string

func (v *hintTextSlice) UnmarshalText(raw []byte) error {
	*v = hintTextSlice{string(raw)}
	return nil
}

type hintTextMap map[string]string

func (v *hintTextMap) UnmarshalText(raw []byte) error {
	*v = hintTextMap{"value": string(raw)}
	return nil
}

type hintTextArray [1]string

func (v *hintTextArray) UnmarshalText(raw []byte) error {
	v[0] = string(raw)
	return nil
}

func TestJSONTextCollectionEmptyHint(t *testing.T) {
	t.Run("text before JSON", func(t *testing.T) { checkJSONTextHint(t, hintDualSlice{"value"}) })
	t.Run("slice", func(t *testing.T) { checkJSONTextHint(t, hintTextSlice{"value"}) })
	t.Run("map", func(t *testing.T) { checkJSONTextHint(t, hintTextMap{"value": "value"}) })
	t.Run("array", func(t *testing.T) { checkJSONTextHint(t, hintTextArray{"value"}) })
	t.Run("pointer", func(t *testing.T) {
		want := hintTextSlice{"value"}
		checkJSONTextHint(t, &want)
	})
}

func checkJSONTextHint[T any](t *testing.T, want T) {
	t.Helper()
	got, err := loadJSONValue[T]("value")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("text did not load: got %v, error %v", got, err)
	}
}

type jsonCollectionConfig struct {
	Headers map[string]string        `env:"HEADERS"`
	Ports   []int                    `env:"PORTS"`
	Delays  map[string]time.Duration `env:"DELAYS"`
	Groups  map[string][]string      `env:"GROUPS"`
	Times   []time.Time              `env:"TIMES"`
}

func (c *jsonCollectionConfig) SetDefaults() {
	c.Headers = map[string]string{"old": "value"}
	c.Ports = []int{80, 443}
	c.Delays = map[string]time.Duration{"retry": time.Second}
}

func loadJSONValue[T any](raw string) (T, error) {
	cfg, err := Load[struct {
		Value T `env:"VALUE"`
	}]("app", WithEnv(map[string]string{"APP_VALUE": raw}))
	if err != nil {
		var zero T

		return zero, err
	}

	return cfg.Value, nil
}

func TestJSONCollectionsAndTextValues(t *testing.T) {
	cfg, err := Load[jsonCollectionConfig]("app", WithEnv(map[string]string{
		"APP_HEADERS": `{"X-Service":"catalog"}`, "APP_PORTS": `[8080,8081]`,
		"APP_DELAYS": `{"retry":"3s"}`, "APP_GROUPS": `{"read":["a","b"]}`,
		"APP_TIMES": `["2026-01-02T03:04:05Z"]`,
	}))
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(cfg.Headers, map[string]string{"X-Service": "catalog"}) || !reflect.DeepEqual(cfg.Ports, []int{8080, 8081}) || cfg.Delays["retry"] != 3*time.Second || len(cfg.Groups["read"]) != 2 || cfg.Times[0].Year() != 2026 {
		t.Fatal(cfg)
	}

	array, err := loadJSONValue[[2]int](`[1,2]`)
	if err != nil || array != [2]int{1, 2} {
		t.Fatal(array, err)
	}

	keys, err := loadJSONValue[map[int]string](`{"1":"one"}`)
	if err != nil || keys[1] != "one" {
		t.Fatal(keys, err)
	}
}

func TestJSONNullAndEmpty(t *testing.T) {
	for _, raw := range []string{"null", "[]"} {
		list, err := loadJSONValue[[]int](raw)
		if err != nil || len(list) != 0 || (list == nil) != (raw == "null") {
			t.Fatal(raw, list, err)
		}
	}

	pointer, err := loadJSONValue[*[]int]("null")
	if err == nil || pointer != nil {
		t.Fatal(pointer, err)
	}

	empty, err := loadJSONValue[map[string]int](`{}`)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
}

func TestJSONInvalidValuesAndCauses(t *testing.T) {
	for _, raw := range []string{"", `[null]`, `["bad"]`, `{}`, `[1,]`, `[NaN]`, `[1] trailing`} {
		_, err := loadJSONValue[[]int](raw)
		if err == nil || ConfigErrors(err)[0].Kind != ErrorParse || !strings.Contains(err.Error(), "APP_VALUE") {
			t.Fatal(raw, err)
		}
	}

	_, err := loadJSONValue[map[string]int](`{"a":1,"a":2}`)
	if err == nil {
		t.Fatal("duplicate key accepted")
	}

	_, err = loadJSONValue[[]int](`[1,]`)
	var syntax *jsontext.SyntacticError
	if !errors.As(err, &syntax) {
		t.Fatal(err)
	}

	_, err = loadJSONValue[[]time.Duration](`["soon"]`)
	var semantic *json.SemanticError
	if !errors.As(err, &semantic) || !strings.Contains(err.Error(), "/0") {
		t.Fatal(err)
	}

	_, err = loadJSONValue[[]time.Duration](`[3000]`)
	if err == nil {
		t.Fatal("duration without unit accepted")
	}
}

func rejectJSONType[T any](t *testing.T) {
	t.Helper()

	loader := MakeLoader(WithEnv(nil))
	loader.Register[struct {
		Value T `env:"VALUE"`
	}]("app")
	_, manifestErr := loaderManifestForTest(loader)

	for _, err := range []error{loader.Load(), manifestErr} {
		problems := ConfigErrors(err)
		if len(problems) == 0 || problems[0].Kind != ErrorDeclaration {
			t.Fatal("declaration accepted", reflect.TypeFor[T](), err)
		}
	}
}

type jsonOnlyObject struct{ Name string }

func (*jsonOnlyObject) UnmarshalJSON([]byte) error { return nil }

type jsonTextValue struct{ value string }

func (v *jsonTextValue) UnmarshalText(raw []byte) error {
	v.value = string(raw)

	return nil
}

func (v jsonTextValue) MarshalText() ([]byte, error) { return []byte(v.value), nil }

func TestJSONRejectsStructsAndUnsupportedTypes(t *testing.T) {
	rejectJSONType[struct{ Host string }](t)
	rejectJSONType[*struct{ Host string }](t)
	rejectJSONType[[]struct{ Host string }](t)
	rejectJSONType[map[string]struct{ Host string }](t)
	rejectJSONType[map[string][]*struct{ Host string }](t)
	rejectJSONType[[]jsonOnlyObject](t)
	rejectJSONType[map[string]any](t)
	rejectJSONType[[]byte](t)
	rejectJSONType[[2]byte](t)
	rejectJSONType[[]chan int](t)
	rejectJSONType[map[float64]string](t)

}

func TestJSONCustomTextAndManifestRoundTrip(t *testing.T) {
	text, err := loadJSONValue[[]jsonTextValue](`["a","b"]`)
	if err != nil || len(text) != 2 || text[0].value != "a" {
		t.Fatal(text, err)
	}

	variables, err := singleManifestForTest[jsonCollectionConfig]("app")
	if err != nil {
		t.Fatal(err)
	}

	env := make(map[string]string)
	for _, v := range variables {
		if v.Default.State == DefaultRendered {
			env[v.Name] = v.Default.Text
		}
	}

	cfg, err := Load[jsonCollectionConfig]("app", WithEnv(env))
	if err != nil {
		t.Fatal(err)
	}

	var expected jsonCollectionConfig
	expected.SetDefaults()
	if !reflect.DeepEqual(cfg, expected) {
		t.Fatal(cfg)
	}
}

func FuzzJSONField(f *testing.F) {
	for _, raw := range []string{`{}`, `null`, `{"a":["b"]}`, `{"a":null}`, `{"a":[]}`, `{"a":[null]}`} {
		f.Add(raw)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		first, err := loadJSONValue[map[string][]string](raw)
		if err != nil {
			return
		}

		encoded, err := renderJSON(reflect.ValueOf(first))
		if err != nil {
			t.Fatal(err)
		}

		second, err := loadJSONValue[map[string][]string](encoded)
		if err != nil || !reflect.DeepEqual(first, second) {
			t.Fatal(encoded, err)
		}
	})
}

type jsonDualText struct{ Value string }

func (v *jsonDualText) UnmarshalText(raw []byte) error {
	v.Value = string(raw)

	return nil
}

func (v *jsonDualText) MarshalText() ([]byte, error) { return []byte(v.Value), nil }

func (*jsonDualText) UnmarshalJSON([]byte) error { panic("JSON method must not run") }

func (*jsonDualText) MarshalJSON() ([]byte, error) { panic("JSON method must not run") }

type jsonTextDefaults struct {
	Values []jsonDualText                `env:"VALUES"`
	Keys   map[jsonDualText]jsonDualText `env:"KEYS"`
	Times  []time.Time                   `env:"TIMES"`
}

func (c *jsonTextDefaults) SetDefaults() {
	c.Values = []jsonDualText{{Value: "hello"}}
	c.Keys = map[jsonDualText]jsonDualText{{Value: "key"}: {Value: "value"}}
	c.Times = []time.Time{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func TestJSONTextMethodsTakePrecedence(t *testing.T) {
	variables, err := singleManifestForTest[jsonTextDefaults]("app")
	if err != nil {
		t.Fatal(err)
	}

	if variables[0].Default.Text != `["hello"]` || variables[1].Default.Text != `{"key":"value"}` {
		t.Fatal(variables)
	}

	env := make(map[string]string)
	for _, variable := range variables {
		env[variable.Name] = variable.Default.Text
	}

	loaded, err := Load[jsonTextDefaults]("app", WithEnv(env))
	if err != nil {
		t.Fatal(err)
	}

	var expected jsonTextDefaults
	expected.SetDefaults()
	if !reflect.DeepEqual(loaded, expected) {
		t.Fatalf("got %+v, want %+v", loaded, expected)
	}

	for _, raw := range []string{`[{}]`, `[1]`, `[true]`} {
		if _, err := loadJSONValue[[]jsonDualText](raw); err == nil {
			t.Fatalf("accepted non-text element: %s", raw)
		}
	}
}

type jsonReadOnlyText struct{ Value string }

func (v *jsonReadOnlyText) UnmarshalText(raw []byte) error {
	v.Value = string(raw)

	return nil
}

type jsonReadOnlyDefaults struct {
	Values []jsonReadOnlyText `env:"VALUES"`
}

func (c *jsonReadOnlyDefaults) SetDefaults() {
	c.Values = []jsonReadOnlyText{{Value: "default"}}
}

func TestJSONTextDefaultRequiresMarshaler(t *testing.T) {
	loaded, err := Load[jsonReadOnlyDefaults]("app", WithEnv(map[string]string{"APP_VALUES": `["input"]`}))
	if err != nil || loaded.Values[0].Value != "input" {
		t.Fatal(err)
	}
	r, err := Manifest[jsonReadOnlyDefaults]("app", IncludeDefaults())
	if err != nil || len(r.Problems) != 1 || r.Problems[0].VariableName != "APP_VALUES" || r.Configs[0].Variables[0].Default.State != DefaultUnrenderable {
		t.Fatalf("%+v %v", r, err)
	}
}

type streamDigest []byte

func (d *streamDigest) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := dec.ReadValue()
	if err == nil {
		*d = append((*d)[:0], value...)
	}
	return err
}
func (*streamDigest) UnmarshalJSON([]byte) error { panic("streaming decoder takes precedence") }

func TestCustomJSONCollectionMethods(t *testing.T) {
	for _, raw := range []string{`"deadbeef"`, "null", "[1,2]"} {
		d, err := loadJSONValue[streamDigest](raw)
		if err != nil || string(d) != raw {
			t.Fatalf("%s: %q, %v", raw, d, err)
		}
		ds, err := loadJSONValue[[]streamDigest]("[" + raw + "]")
		if err != nil || len(ds) != 1 || string(ds[0]) != raw {
			t.Fatalf("element %s: %v %v", raw, ds, err)
		}
		m, err := loadJSONValue[map[string]streamDigest](`{"k":` + raw + "}")
		if err != nil || string(m["k"]) != raw {
			t.Fatal(m, err)
		}
	}
	vals, err := loadJSONValue[[]hintDualSlice](`["hello"]`)
	if err != nil || !reflect.DeepEqual(vals, []hintDualSlice{{"hello"}}) {
		t.Fatal(vals, err)
	}
	if _, err := loadJSONValue[[]hintDualSlice]("[null]"); err == nil {
		t.Fatal("text element accepted null")
	}
	d, err := loadJSONValue[hintDualSlice]("null")
	if err != nil || !reflect.DeepEqual(d, hintDualSlice{"null"}) {
		t.Fatal(d, err)
	}
}
func TestOrdinaryArrayLength(t *testing.T) {
	for _, raw := range []string{"null", "[]", "[1]", "[1,2,3]"} {
		if _, err := loadJSONValue[[2]int](raw); err == nil {
			t.Fatalf("array accepted %s", raw)
		}
		if _, err := loadJSONValue[[][2]int]("[" + raw + "]"); err == nil {
			t.Fatalf("nested array accepted %s", raw)
		}
	}
	if _, err := loadJSONValue[[0]int]("[]"); err != nil {
		t.Fatal(err)
	}
}

package confmaker

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type rejectedJSONValue string

type hintJSONSlice []string

type hintJSONMap map[string]string

type hintDualSlice []string

type hintTextSlice []string

type hintTextMap map[string]string

type hintTextArray [1]string

type jsonCollectionConfig struct {
	Headers map[string]string        `env:"HEADERS"`
	Ports   []int                    `env:"PORTS"`
	Delays  map[string]time.Duration `env:"DELAYS"`
	Groups  map[string][]string      `env:"GROUPS"`
	Times   []time.Time              `env:"TIMES"`
}

type jsonOnlyObject struct{ Name string }

type jsonTextValue struct{ value string }

type jsonDualText struct{ Value string }

type jsonTextDefaults struct {
	Values []jsonDualText                `env:"VALUES"`
	Keys   map[jsonDualText]jsonDualText `env:"KEYS"`
	Times  []time.Time                   `env:"TIMES"`
}

type jsonReadOnlyText struct{ Value string }

type jsonReadOnlyDefaults struct {
	Values []jsonReadOnlyText `env:"VALUES"`
}

type streamDigest []byte

type jsonEndpoint struct {
	Host    string        `json:"host"`
	Delay   time.Duration `json:"delay"`
	Next    *jsonEndpoint `json:"next"`
	Ignored any           `json:"-"`
}

type jsonPrivate struct {
	token string `env:",secret"`
}

type jsonProtected struct {
	Values []jsonPrivate `env:"VALUES"`
}

type jsonDynamic struct{ Value any }
type jsonOpaque struct{ Inner jsonDynamic }

type jsonAppend string

type jsonHidden struct {
	Token sensitiveText `json:"-"`
}

type jsonHiddenCodec struct{ Data jsonHidden }

type jsonFloatKey float64

type streamFloatKey float32

type fallbackFloatKey float64

type floatKeyDefaults struct {
	Keys   map[jsonFloatKey]int   `env:"KEYS"`
	Stream map[streamFloatKey]int `env:"STREAM"`
}

type dynamicTextKey struct {
	Data any
}

func (v *hintJSONSlice) UnmarshalJSON(raw []byte) error {
	var text string

	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}

	*v = hintJSONSlice{text}

	return nil
}

func (v *hintJSONMap) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var text string

	if err := json.UnmarshalDecode(dec, &text); err != nil {
		return err
	}

	*v = hintJSONMap{"value": text}

	return nil
}

func (v *hintDualSlice) UnmarshalText(raw []byte) error {
	*v = hintDualSlice{string(raw)}

	return nil
}

func (*hintDualSlice) UnmarshalJSON([]byte) error {
	return errors.New("JSON method must not override the text codec")
}

func (v *hintTextSlice) UnmarshalText(raw []byte) error {
	*v = hintTextSlice{string(raw)}

	return nil
}

func (v *hintTextMap) UnmarshalText(raw []byte) error {
	*v = hintTextMap{"value": string(raw)}

	return nil
}

func (v *hintTextArray) UnmarshalText(raw []byte) error {
	v[0] = string(raw)

	return nil
}

func (c *jsonCollectionConfig) SetDefaults() {
	c.Headers = map[string]string{"old": "value"}
	c.Ports = []int{80, 443}
	c.Delays = map[string]time.Duration{"retry": time.Second}
}

func (*jsonOnlyObject) UnmarshalJSON([]byte) error { return nil }

func (v *jsonTextValue) UnmarshalText(raw []byte) error {
	v.value = string(raw)

	return nil
}

func (v jsonTextValue) MarshalText() ([]byte, error) { return []byte(v.value), nil }

func (v *jsonDualText) UnmarshalText(raw []byte) error {
	v.Value = string(raw)

	return nil
}

func (v *jsonDualText) MarshalText() ([]byte, error) { return []byte(v.Value), nil }

func (*jsonDualText) UnmarshalJSON([]byte) error { panic("JSON method must not run") }

func (*jsonDualText) MarshalJSON() ([]byte, error) { panic("JSON method must not run") }

func (c *jsonTextDefaults) SetDefaults() {
	c.Values = []jsonDualText{{Value: "hello"}}
	c.Keys = map[jsonDualText]jsonDualText{{Value: "key"}: {Value: "value"}}
	c.Times = []time.Time{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (v *jsonReadOnlyText) UnmarshalText(raw []byte) error {
	v.Value = string(raw)

	return nil
}

func (c *jsonReadOnlyDefaults) SetDefaults() {
	c.Values = []jsonReadOnlyText{{Value: "default"}}
}

func (d *streamDigest) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := dec.ReadValue()
	if err != nil {
		return err
	}
	*d = append((*d)[:0], value...)

	return nil
}

func (*streamDigest) UnmarshalJSON([]byte) error { panic("streaming decoder takes precedence") }

func (*jsonPrivate) UnmarshalJSON([]byte) error { return errors.New("synthetic secret") }

func (v jsonPrivate) MarshalJSON() ([]byte, error) { panic("sensitive codec must not run") }

func (cfg *jsonProtected) SetDefaults() { cfg.Values = []jsonPrivate{{token: "synthetic secret"}} }

func (*jsonOpaque) UnmarshalJSON([]byte) error { return nil }

func (v *jsonAppend) UnmarshalText(data []byte) error {
	*v = jsonAppend(data)

	return nil
}

func (v jsonAppend) AppendText(dst []byte) ([]byte, error) { return append(dst, v...), nil }

func (*jsonHiddenCodec) UnmarshalJSON([]byte) error { return nil }

func (k *jsonFloatKey) UnmarshalJSON(raw []byte) error {
	var text string

	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return err
	}
	*k = jsonFloatKey(number)

	return nil
}

func (k jsonFloatKey) MarshalJSON() ([]byte, error) {
	return json.Marshal(strconv.FormatFloat(float64(k), 'g', -1, 64))
}

func (k *streamFloatKey) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	number, err := strconv.ParseFloat(token.String(), 32)
	if err != nil {
		return err
	}
	*k = streamFloatKey(number)

	return nil
}

func (k streamFloatKey) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.String(strconv.FormatFloat(float64(k), 'g', -1, 32)))
}

func (*fallbackFloatKey) UnmarshalJSONFrom(*jsontext.Decoder) error { return errors.ErrUnsupported }

func (k *fallbackFloatKey) UnmarshalJSON(raw []byte) error {
	return (*jsonFloatKey)(k).UnmarshalJSON(raw)
}

func (cfg *floatKeyDefaults) SetDefaults() {
	cfg.Keys = map[jsonFloatKey]int{jsonFloatKey(math.NaN()): 1}
	cfg.Stream = map[streamFloatKey]int{streamFloatKey(math.NaN()): 1}
}

func (k *dynamicTextKey) UnmarshalText(data []byte) error {
	if string(data) == "bytes" {
		k.Data = []byte("bytes")
	} else {
		k.Data = string(data)
	}

	return nil
}

func (k dynamicTextKey) MarshalText() ([]byte, error) {
	switch data := k.Data.(type) {
	case string:
		return []byte(data), nil
	case []byte:
		return data, nil
	default:
		return nil, errors.New("unexpected key type")
	}
}

func (*rejectedJSONValue) UnmarshalJSON([]byte) error { return errSensitiveInput }

func TestJSONRejectsNonReflexiveKeys(t *testing.T) {
	tests := []string{`[{"NaN":1}]`, `[{"1":2,"NaN":3}]`}

	for _, tt := range tests {
		_, err := Load[struct {
			Values []map[floatStructKey]int `env:"VALUES"`
		}]("app", WithEnv(map[string]string{"APP_VALUES": tt}))
		p := ConfigErrors(err)
		_, isSemantic := errors.AsType[*json.SemanticError](err)
		if len(p) != 1 || p[0].Kind != ErrorParse || p[0].VariableName != "APP_VALUES" || !isSemantic {
			t.Fatalf("expected contextual parse error, got %v", err)
		}
	}
}

func TestJSONTextNaNValuesRemainSupported(t *testing.T) {
	type config struct {
		Values map[floatStructKey]floatStructKey `env:"VALUES"`
	}
	cfg, err := Load[config]("app", WithEnv(map[string]string{"APP_VALUES": `{"1":"NaN","2":"3"}`}))
	if err != nil || !math.IsNaN(cfg.Values[floatStructKey{Number: 1}].Number) ||
		cfg.Values[floatStructKey{Number: 2}].Number != 3 {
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

func TestJSONCustomDecoderEmptyHint(t *testing.T) {
	t.Run("UnmarshalJSON", func(t *testing.T) { checkCustomJSONHint(t, hintJSONSlice{"value"}) })
	t.Run("UnmarshalJSONFrom", func(t *testing.T) { checkCustomJSONHint(t, hintJSONMap{"value": "value"}) })
}

func checkCustomJSONHint[T any](t *testing.T, want T) {
	t.Helper()
	tests := []string{"", " \t\n"}

	for _, tt := range tests {
		_, err := parseInto[T](t, tt)
		if err == nil || !strings.Contains(err.Error(), "custom JSON decoder") {
			t.Fatalf("expected a custom decoder hint, got %v", err)
		}
		for _, hint := range []string{"write []", "write {}", "write null", "or null", "JSON string"} {
			if strings.Contains(err.Error(), hint) {
				t.Fatalf("hint assumes the custom decoder's representation: %v", err)
			}
		}
	}

	got, err := parseInto[T](t, `"value"`)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("custom decoder did not load: got %v, error %v", got, err)
	}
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
	got, err := parseInto[T](t, "value")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("text did not load: got %v, error %v", got, err)
	}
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

	if !reflect.DeepEqual(cfg.Headers, map[string]string{"X-Service": "catalog"}) ||
		!reflect.DeepEqual(cfg.Ports, []int{8080, 8081}) ||
		cfg.Delays["retry"] != 3*time.Second || len(cfg.Groups["read"]) != 2 || len(cfg.Times) != 1 ||
		cfg.Times[0].Year() != 2026 {
		t.Fatal(cfg)
	}

	array, err := parseInto[[2]int](t, `[1,2]`)
	if err != nil || array != [2]int{1, 2} {
		t.Fatal(array, err)
	}

	keys, err := parseInto[map[int]string](t, `{"1":"one"}`)
	if err != nil || keys[1] != "one" {
		t.Fatal(keys, err)
	}
}

func TestJSONNullAndEmpty(t *testing.T) {
	tests := []string{"null", "[]"}

	for _, tt := range tests {
		list, err := parseInto[[]int](t, tt)
		if err != nil || len(list) != 0 || (list == nil) != (tt == "null") {
			t.Fatal(tt, list, err)
		}
	}

	pointer, err := parseInto[*[]int](t, "null")
	if err == nil || pointer != nil {
		t.Fatal(pointer, err)
	}

	empty, err := parseInto[map[string]int](t, `{}`)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
}

func TestJSONInvalidValuesAndCauses(t *testing.T) {
	tests := []string{"", `[null]`, `["bad"]`, `{}`, `[1,]`, `[NaN]`, `[1] trailing`}

	for _, tt := range tests {
		_, err := parseInto[[]int](t, tt)
		if err == nil || ConfigErrors(err)[0].Kind != ErrorParse || !strings.Contains(err.Error(), "APP_VALUE") {
			t.Fatal(tt, err)
		}
	}

	_, err := parseInto[map[string]int](t, `{"a":1,"a":2}`)
	if err == nil {
		t.Fatal("duplicate key accepted")
	}

	_, err = parseInto[[]int](t, `[1,]`)
	if _, ok := errors.AsType[*jsontext.SyntacticError](err); !ok {
		t.Fatal(err)
	}

	_, err = parseInto[[]time.Duration](t, `["soon"]`)
	_, isSemantic := errors.AsType[*json.SemanticError](err)
	if !isSemantic || !strings.Contains(err.Error(), "/0") {
		t.Fatal(err)
	}

	_, err = parseInto[[]time.Duration](t, `[3000]`)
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

func TestJSONRejectsUnsupportedTypes(t *testing.T) {
	rejectJSONType[struct{ Host string }](t)
	rejectJSONType[*struct{ Host string }](t)
	rejectJSONType[map[string]any](t)
	rejectJSONType[[]chan int](t)
	rejectJSONType[map[*int]string](t)
	rejectJSONType[[]struct{ Data any }](t)
	rejectJSONType[[]**int](t)
}

func TestJSONCustomTextAndManifestRoundTrip(t *testing.T) {
	text, err := parseInto[[]jsonTextValue](t, `["a","b"]`)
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
	tests := []string{`{}`, `null`, `{"a":["b"]}`, `{"a":null}`, `{"a":[]}`, `{"a":[null]}`}

	for _, tt := range tests {
		f.Add(tt)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		first, err := parseInto[map[string][]string](t, raw)
		if err != nil {
			return
		}

		encoded, err := renderJSON(reflect.ValueOf(first))
		if err != nil {
			t.Fatal(err)
		}

		second, err := parseInto[map[string][]string](t, encoded)
		if err != nil || !reflect.DeepEqual(first, second) {
			t.Fatal(encoded, err)
		}
	})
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

	tests := []string{`[{}]`, `[1]`, `[true]`}

	for _, tt := range tests {
		if _, err := parseInto[[]jsonDualText](t, tt); err == nil {
			t.Fatalf("accepted non-text element: %s", tt)
		}
	}
}

func TestJSONTextDefaultRequiresMarshaler(t *testing.T) {
	loaded, err := Load[jsonReadOnlyDefaults]("app", WithEnv(map[string]string{"APP_VALUES": `["input"]`}))
	if err != nil || loaded.Values[0].Value != "input" {
		t.Fatal(err)
	}
	r, err := Manifest[jsonReadOnlyDefaults]("app", IncludeDefaults())
	if err != nil || len(r.Problems) != 1 || r.Problems[0].VariableName != "APP_VALUES" ||
		r.Configs[0].Variables[0].Default.State != DefaultUnrenderable {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestCustomJSONCollectionMethods(t *testing.T) {
	tests := []string{`"deadbeef"`, "null", "[1,2]"}

	for _, tt := range tests {
		d, err := parseInto[streamDigest](t, tt)
		if err != nil || string(d) != tt {
			t.Fatalf("%s: %q, %v", tt, d, err)
		}
		ds, err := parseInto[[]streamDigest](t, "["+tt+"]")
		if err != nil || len(ds) != 1 || string(ds[0]) != tt {
			t.Fatalf("element %s: %v %v", tt, ds, err)
		}
		m, err := parseInto[map[string]streamDigest](t, `{"k":`+tt+"}")
		if err != nil || string(m["k"]) != tt {
			t.Fatal(m, err)
		}
	}
	vals, err := parseInto[[]hintDualSlice](t, `["hello"]`)
	if err != nil || !reflect.DeepEqual(vals, []hintDualSlice{{"hello"}}) {
		t.Fatal(vals, err)
	}
	if _, err := parseInto[[]hintDualSlice](t, "[null]"); err == nil {
		t.Fatal("text element accepted null")
	}
	d, err := parseInto[hintDualSlice](t, "null")
	if err != nil || !reflect.DeepEqual(d, hintDualSlice{"null"}) {
		t.Fatal(d, err)
	}
}

func TestOrdinaryArrayLength(t *testing.T) {
	tests := []string{"null", "[]", "[1]", "[1,2,3]"}

	for _, tt := range tests {
		if _, err := parseInto[[2]int](t, tt); err == nil {
			t.Fatalf("array accepted %s", tt)
		}
		if _, err := parseInto[[][2]int](t, "["+tt+"]"); err == nil {
			t.Fatalf("nested array accepted %s", tt)
		}
	}
	if _, err := parseInto[[0]int](t, "[]"); err != nil {
		t.Fatal(err)
	}
}

func TestJSONStructCollections(t *testing.T) {
	t.Parallel()

	const raw = `{"1.5":[{"host":"one","delay":"2s","next":{"host":"two"}},null]}`

	endpoints, err := parseInto[map[float64][2]*jsonEndpoint](t, raw)
	if err != nil {
		t.Fatal(err)
	}
	first := endpoints[1.5][0]
	if first == nil || first.Delay != 2*time.Second || first.Next == nil || first.Next.Host != "two" ||
		endpoints[1.5][1] != nil {
		t.Fatal(endpoints)
	}
	encoded, err := renderJSON(reflect.ValueOf(endpoints))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := parseInto[map[float64][2]*jsonEndpoint](t, encoded)
	if err != nil || !reflect.DeepEqual(decoded, endpoints) {
		t.Fatal(decoded, err)
	}

	tests := []string{`[{"extra":0}]`, `[{"host":"a","host":"b"}]`, `[null]`, `[{"delay":1}]`}
	for _, tt := range tests {
		if _, err := parseInto[[]jsonEndpoint](t, tt); err == nil {
			t.Errorf("accepted %s", tt)
		}
	}
	if _, err := parseInto[[]jsonOnlyObject](t, `[42]`); err != nil {
		t.Fatal(err)
	}
}

func TestJSONPrivateCodecRedaction(t *testing.T) {
	t.Parallel()

	variables, err := singleManifestForTest[jsonProtected]("app")
	if err != nil {
		t.Fatal(err)
	}
	if !variables[0].Secret || variables[0].Default.State != DefaultRedacted {
		t.Fatal(variables)
	}
	_, err = parseInto[[]jsonPrivate](t, `["synthetic secret"]`)
	_, isSemantic := errors.AsType[*json.SemanticError](err)
	if err == nil || strings.Contains(err.Error(), "synthetic secret") || isSemantic {
		t.Fatal(err)
	}
}

func TestJSONCodecDoesNotSuppressShapeCheck(t *testing.T) {
	t.Parallel()

	if _, err := parseInto[[]jsonOpaque](t, `[{}]`); err != nil {
		t.Fatal(err)
	}
	rejectJSONType[[]struct {
		Custom jsonOpaque
		Plain  jsonDynamic
	}](t)
}

func TestJSONTextAppenderAndBytes(t *testing.T) {
	t.Parallel()

	type item struct {
		Name jsonAppend
		Data [2]byte
	}
	values := []item{{Name: "a", Data: [2]byte{1, 2}}}
	raw, err := renderJSON(reflect.ValueOf(values))
	if err != nil || raw != `[{"Name":"a","Data":"AQI="}]` {
		t.Fatal(raw, err)
	}
	got, err := parseInto[[]item](t, raw)
	if err != nil || !reflect.DeepEqual(got, values) {
		t.Fatal(got, err)
	}
	if _, err := parseInto[[]time.Time](t, `[null]`); err == nil {
		t.Fatal("accepted null for a text type")
	}
}

func TestJSONNestedSensitivity(t *testing.T) {
	t.Parallel()

	type node struct {
		Next  *node
		Token string `env:",secret"`
	}
	variables := manifested[struct {
		Plain []jsonHidden `env:"PLAIN"`
		Mixed []struct {
			Plain jsonHidden
			Coded jsonHiddenCodec
		} `env:"MIXED"`
		Recursive map[string]*node      `env:"RECURSIVE"`
		Keys      map[sensitiveText]int `env:"KEYS"`
	}](t, "")
	for _, variable := range variables {
		if variable.Secret != (variable.Name != "PLAIN") {
			t.Errorf("unexpected sensitivity for %s", variable.Name)
		}
	}
	_, err := parseInto[[]struct{ Token sensitiveText }](t, `[{"Token":"do-not-disclose"}]`)
	if err == nil || errors.Is(err, errSensitiveInput) || strings.Contains(err.Error(), "do-not-disclose") {
		t.Fatal(err)
	}
}

func checkFloatKey[K ~float32 | ~float64](t *testing.T) {
	t.Helper()

	_, err := parseInto[[]map[K]int](t, `[{"NaN":1}]`)
	semantic, ok := errors.AsType[*json.SemanticError](err)
	if !ok || semantic.JSONPointer != "/0/NaN" {
		t.Fatalf("%T: expected a key error at /0/NaN, got %v", K(0), err)
	}

	got, err := parseInto[map[K]int](t, `{"1.5":2}`)
	if err != nil || got[1.5] != 2 {
		t.Fatal(got, err)
	}
	if _, err := parseInto[map[K]int](t, `{"1":1,"1.0":2}`); err == nil {
		t.Fatal("accepted duplicate numeric key")
	}
}

func TestJSONFloatKeys(t *testing.T) {
	t.Parallel()

	checkFloatKey[jsonFloatKey](t)
	checkFloatKey[streamFloatKey](t)
	checkFloatKey[fallbackFloatKey](t)

	values, err := parseInto[map[string]jsonFloatKey](t, `{"number":"NaN"}`)
	if err != nil || !math.IsNaN(float64(values["number"])) {
		t.Fatal(values, err)
	}
	raw, err := renderJSON(reflect.ValueOf(values))
	if err != nil || raw != `{"number":"NaN"}` {
		t.Fatal(raw, err)
	}
}

func TestJSONFloatKeyDefaults(t *testing.T) {
	t.Parallel()

	doc, err := Manifest[floatKeyDefaults]("", IncludeDefaults())
	if err != nil || len(doc.Problems) != 2 {
		t.Fatal(doc, err)
	}
	for _, v := range doc.Configs[0].Variables {
		if v.Default.State != DefaultUnrenderable || len(v.Default.Text) != 0 {
			t.Fatal(v)
		}
	}
}

func TestJSONByteHints(t *testing.T) {
	t.Parallel()

	type status uint8
	tests := []struct {
		typ  reflect.Type
		hint string
	}{
		{typ: reflect.TypeFor[[]byte](), hint: "base64"},
		{typ: reflect.TypeFor[[2]byte](), hint: "base64"},
		{typ: reflect.TypeFor[[]status](), hint: "write []"},
		{typ: reflect.TypeFor[[2]status](), hint: "JSON array"},
	}
	for _, tt := range tests {
		if hint := emptyJSONHint(tt.typ); !strings.Contains(hint, tt.hint) {
			t.Errorf("%v: %s", tt.typ, hint)
		}
	}
}

func TestJSONUint8Array(t *testing.T) {
	t.Parallel()

	type status uint8

	got, err := parseInto[[]status](t, "[1,2]")
	if err != nil || !reflect.DeepEqual(got, []status{1, 2}) {
		t.Fatal(got, err)
	}
}

func TestScalarSensitivity(t *testing.T) {
	t.Parallel()

	variables := manifested[struct {
		Value   sensitiveText  `env:"VALUE"`
		Pointer *sensitiveText `env:"POINTER"`
		Plain   *string        `env:"PLAIN"`
	}](t, "")
	for _, v := range variables {
		if v.Secret != (v.Name != "PLAIN") {
			t.Errorf("unexpected sensitivity for %s", v.Name)
		}
	}
}

func TestJSONDynamicTextKey(t *testing.T) {
	t.Parallel()

	_, err := parseInto[[]map[dynamicTextKey]int](t, `[{"bytes":1}]`)
	semantic, ok := errors.AsType[*json.SemanticError](err)
	if !ok || semantic.JSONPointer != "/0/bytes" {
		t.Fatalf("expected a key error at /0/bytes, got %v", err)
	}

	got, err := parseInto[map[dynamicTextKey]int](t, `{"valid":2}`)
	if err != nil || got[dynamicTextKey{Data: "valid"}] != 2 {
		t.Fatal(got, err)
	}

	values, err := parseInto[[]dynamicTextKey](t, `["bytes"]`)
	if err != nil || len(values) != 1 || !reflect.DeepEqual(values[0].Data, []byte("bytes")) {
		t.Fatal(values, err)
	}

	_, err = Load[struct {
		Keys map[dynamicTextKey]int `env:"KEYS,secret"`
	}]("", WithEnv(map[string]string{"KEYS": `{"bytes":1}`}))
	if err == nil || strings.Contains(err.Error(), "bytes") {
		t.Fatalf("unexpected secret key error: %v", err)
	}
}

func TestJSONParseCauseVisibility(t *testing.T) {
	t.Parallel()

	type config struct {
		Public []rejectedJSONValue `env:"PUBLIC"`
		Secret []rejectedJSONValue `env:"SECRET,secret"`
	}

	const input = `["synthetic-value"]`

	tests := []struct {
		name     string
		key      string
		isPublic bool
	}{
		{name: "PUBLIC", key: "PUBLIC", isPublic: true},
		{name: "SECRET", key: "SECRET"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load[config]("", WithEnv(map[string]string{tt.key: input}))
			problems := ConfigErrors(err)
			if len(problems) != 1 || problems[0].Kind != ErrorParse || problems[0].VariableName != tt.key {
				t.Fatal("expected a parse error for the selected variable")
			}

			semantic, isSemantic := errors.AsType[*json.SemanticError](err)
			if errors.Is(err, errSensitiveInput) != tt.isPublic || isSemantic != tt.isPublic {
				t.Fatal("unexpected decoder cause visibility")
			}
			if tt.isPublic {
				if semantic.JSONPointer != "/0" {
					t.Fatalf("unexpected pointer %q", semantic.JSONPointer)
				}
			} else if strings.Contains(err.Error(), "synthetic-value") ||
				strings.Contains(err.Error(), errSensitiveInput.Error()) {
				t.Fatal("secret input or cause was exposed")
			}
		})
	}
}

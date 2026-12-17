package confmaker

import (
	"math"
	"reflect"
	"testing"
	"time"
)

type fieldFuzzCodec struct {
	name  string
	field reflect.StructField
	parse parser
	emit  renderer
}

func fieldFuzzCodecs(tb testing.TB) []fieldFuzzCodec {
	tb.Helper()

	fields := []reflect.StructField{
		{Name: "Text", Type: reflect.TypeFor[string]()},
		{Name: "Flag", Type: reflect.TypeFor[bool]()},
		{Name: "Int8", Type: reflect.TypeFor[int8]()},
		{Name: "Int64", Type: reflect.TypeFor[int64]()},
		{Name: "Uint16", Type: reflect.TypeFor[uint16]()},
		{Name: "Float32", Type: reflect.TypeFor[float32]()},
		{Name: "Float64", Type: reflect.TypeFor[float64]()},
		{Name: "Duration", Type: reflect.TypeFor[time.Duration]()},
		{Name: "Pointer", Type: reflect.TypeFor[*int]()},
		{Name: "Strings", Type: reflect.TypeFor[[]string]()},
		{Name: "Durations", Type: reflect.TypeFor[[]time.Duration]()},
		{Name: "Map", Type: reflect.TypeFor[map[string]int]()},
		{Name: "IntKeys", Type: reflect.TypeFor[map[int]string]()},
		{Name: "Bytes", Type: reflect.TypeFor[[]byte]()},
		{Name: "Recursive", Type: reflect.TypeFor[[]jsonEndpoint]()},
		{Name: "FloatKeys", Type: reflect.TypeFor[map[jsonFloatKey]int]()},
		{Name: "StreamKeys", Type: reflect.TypeFor[map[streamFloatKey]int]()},
		{Name: "DynamicKeys", Type: reflect.TypeFor[map[dynamicTextKey]int]()},
		{Name: "TextValues", Type: reflect.TypeFor[[]jsonAppend]()},
		{Name: "Custom", Type: reflect.TypeFor[money]()},
	}

	codecs := make([]fieldFuzzCodec, 0, len(fields))
	for _, field := range fields {
		codec, err := makeFieldCodec(field)
		if err != nil {
			tb.Fatalf("%s: %v", field.Name, err)
		}

		codecs = append(codecs, fieldFuzzCodec{name: field.Name, field: field, parse: codec.parse, emit: codec.render})
	}

	return codecs
}

func FuzzPlainField(f *testing.F) {
	seeds := []string{
		"", " ", "0", "-1", "255", "1e3", "NaN", "-Inf", "0x10", "true", "1",
		"30s", "-1h2m3.5s", "a,b", "a,,b", ",", "a;;b;;;c", "k:1,j:2", "k:1:2",
		`["a","b"]`, `{"k":1}`, "k: 1", "12.50", "\x00", "é,ü",
		`"AQI="`, `null`, `[]`, `{}`, `{"bytes":1}`, `{"NaN":1}`, `{"1.5":2}`, `{"1":1,"1.0":2}`,
		`[{"host":"db","delay":"1s","next":{"host":"replica","next":null}}]`,
		`[{"host":"a","host":"b"}]`, `[{"unknown":1}]`, `[null]`,
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	codecs := fieldFuzzCodecs(f)

	f.Fuzz(func(t *testing.T, raw string) {
		for _, codec := range codecs {
			first := reflect.New(codec.field.Type).Elem()
			if err := codec.parse(first, raw); err != nil {
				continue
			}

			rendered, err := codec.emit(first)
			if err != nil {
				t.Fatalf("%s: %q loaded but does not render: %v", codec.name, raw, err)
			}

			second := reflect.New(codec.field.Type).Elem()
			if err := codec.parse(second, rendered); err != nil {
				t.Fatalf("%s: %q rendered as %q, which does not load: %v", codec.name, raw, rendered, err)
			}

			if !isSameValue(first, second) {
				t.Fatalf("%s: %q -> %q changed the value: %#v != %#v", codec.name, raw, rendered, first, second)
			}
		}
	})
}

func isSameValue(a, b reflect.Value) bool {
	if a.Kind() == reflect.Float32 || a.Kind() == reflect.Float64 {
		x, y := a.Float(), b.Float()

		return x == y || (math.IsNaN(x) && math.IsNaN(y))
	}

	return reflect.DeepEqual(a.Interface(), b.Interface())
}

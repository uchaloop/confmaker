package confmaker

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uchaloop/secret/v2"
)

type floatStructKey struct{ Number float64 }

type pointerRendered struct{ n int }

type pointerMarshaled struct{ n int }

type countedByte uint8

func (k floatStructKey) MarshalText() ([]byte, error) {
	return []byte(strconv.FormatFloat(k.Number, 'g', -1, 64)), nil
}

func (k *floatStructKey) UnmarshalText(text []byte) error {
	number, err := strconv.ParseFloat(string(text), 64)
	if err != nil {
		return err
	}

	k.Number = number

	return nil
}

func (p pointerRendered) MarshalText() ([]byte, error) { return []byte(strconv.Itoa(p.n)), nil }

func (p *pointerRendered) UnmarshalText(text []byte) error {
	n, err := strconv.Atoi(string(text))
	if err != nil {
		return err
	}
	p.n = n

	return nil
}

func (p *pointerMarshaled) MarshalText() ([]byte, error) { return []byte(strconv.Itoa(p.n)), nil }

func (p *pointerMarshaled) UnmarshalText(text []byte) error {
	n, err := strconv.Atoi(string(text))
	if err != nil {
		return err
	}
	p.n = n

	return nil
}

func (c *countedByte) UnmarshalText(text []byte) error {
	*c = countedByte(len(text))

	return nil
}

func parseInto[T any](t *testing.T, raw string) (T, error) {
	t.Helper()

	loaded, err := Load[struct {
		Value T `env:"VALUE"`
	}]("app", WithEnv(map[string]string{"APP_VALUE": raw}))
	if err != nil {
		var zero T

		return zero, err
	}

	return loaded.Value, nil
}

func TestParseScalars(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		got, err := parseInto[string](t, " keeps spaces ")
		if err != nil || got != " keeps spaces " {
			t.Fatalf("got %q, err %v", got, err)
		}
	})

	t.Run("bool", func(t *testing.T) {
		tests := []string{"true", "1", "T", "FALSE"}

		for _, tt := range tests {
			if _, err := parseInto[bool](t, tt); err != nil {
				t.Errorf("%q rejected: %v", tt, err)
			}
		}

		if _, err := parseInto[bool](t, "yes"); err == nil {
			t.Error(`"yes" accepted as a boolean`)
		}
	})

	t.Run("int", func(t *testing.T) {
		got, err := parseInto[int](t, "-42")
		if err != nil || got != -42 {
			t.Fatalf("got %d, err %v", got, err)
		}
	})

	t.Run("float", func(t *testing.T) {
		got, err := parseInto[float64](t, "2.5")
		if err != nil || got != 2.5 {
			t.Fatalf("got %v, err %v", got, err)
		}
	})

	t.Run("duration", func(t *testing.T) {
		got, err := parseInto[time.Duration](t, "30s")
		if err != nil || got != 30*time.Second {
			t.Fatalf("got %v, err %v", got, err)
		}

		if _, err := parseInto[time.Duration](t, "30"); err == nil {
			t.Error(`"30" accepted as a duration`)
		}
	})

	t.Run("pointer", func(t *testing.T) {
		got, err := parseInto[*bool](t, "true")
		if err != nil || got == nil || !*got {
			t.Fatalf("got %v, err %v", got, err)
		}
	})
}

func TestParseRejectsOutOfRange(t *testing.T) {
	tests := []struct {
		name string
		run  func() error
	}{
		{name: "int8 overflow", run: func() error {
			_, err := parseInto[int8](t, "200")

			return err
		}},
		{name: "uint negative", run: func() error {
			_, err := parseInto[uint](t, "-1")

			return err
		}},
		{name: "int32 overflow", run: func() error {
			_, err := parseInto[int32](t, "3000000000")

			return err
		}},
		{name: "not a number", run: func() error {
			_, err := parseInto[int](t, "12a")

			return err
		}},
		{name: "empty int", run: func() error {
			_, err := parseInto[int](t, "")

			return err
		}},
	}

	for _, tt := range tests {
		if err := tt.run(); err == nil {
			t.Errorf("%s: accepted", tt.name)
		}
	}
}

func TestParseUsesTextUnmarshaler(t *testing.T) {
	got, err := parseInto[secret.Secret](t, "s3cr3t")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if got.Reveal() != "s3cr3t" {
		t.Fatal("the secret was not decoded through its own text form")
	}

	moment, err := parseInto[time.Time](t, "2026-08-24T10:00:00Z")
	if err != nil || moment.Year() != 2026 {
		t.Fatalf("got %v, err %v", moment, err)
	}
}

func TestParseSlices(t *testing.T) {
	got, err := parseInto[[]string](t, `["a","b","c"]`)
	if err != nil || len(got) != 3 || got[2] != "c" {
		t.Fatalf("got %v, err %v", got, err)
	}

	durations, err := parseInto[[]time.Duration](t, `["1s","2m"]`)
	if err != nil || len(durations) != 2 || durations[1] != 2*time.Minute {
		t.Fatalf("got %v, err %v", durations, err)
	}

	empty, err := parseInto[[]string](t, "[]")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("got %#v, err %v", empty, err)
	}

	if _, err := parseInto[[]int](t, `[1,"x"]`); err == nil {
		t.Error("a bad element was accepted")
	}
}

func TestParseByteSlice(t *testing.T) {
	data, err := parseInto[[]byte](t, `"YWJj"`)
	if err != nil || string(data) != "abc" {
		t.Fatal(data, err)
	}
	if _, err := parseInto[[]byte](t, `"!"`); err == nil {
		t.Fatal("accepted invalid base64")
	}
}

func TestParseMaps(t *testing.T) {
	got, err := parseInto[map[string]string](t, `{"env":"prod","team":"core"}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if got["env"] != "prod" || got["team"] != "core" {
		t.Fatalf("got %v", got)
	}

	typed, err := parseInto[map[string]time.Duration](t, `{"fast":"1s","slow":"1m"}`)
	if err != nil || typed["slow"] != time.Minute {
		t.Fatalf("got %v, err %v", typed, err)
	}

	empty, err := parseInto[map[string]string](t, "{}")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("got %#v, err %v", empty, err)
	}
}

func TestParseRejectsUnsupportedKind(t *testing.T) {
	if _, err := parseInto[complex128](t, "1+2i"); err == nil {
		t.Error("a complex number was accepted")
	}

	if _, err := parseInto[uintptr](t, "1"); err == nil {
		t.Error("a uintptr was accepted")
	}

	if _, err := parseInto[struct{ A int }](t, "x"); err == nil {
		t.Error("a bare struct was accepted as a value")
	}
}

func TestRenderNilPointer(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{name: "time", value: (*time.Time)(nil)},
		{name: "declared text", value: (*pointerRendered)(nil)},
		{name: "plain", value: (*int)(nil)},
		{name: "nested pointers", value: (**int)(nil)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := renderValue(reflect.ValueOf(tt.value))
			if err != nil || len(got) != 0 {
				t.Fatalf("nil %T rendered as %q", tt.value, got)
			}
		})
	}
}

func TestRenderPointerReceiverText(t *testing.T) {
	value := pointerMarshaled{n: 7}

	got, err := renderValue(reflect.ValueOf(&value).Elem())
	if err != nil || got != "7" {
		t.Fatalf("got %q, want %q", got, "7")
	}
}

func TestParseUnsignedIntegers(t *testing.T) {
	got, err := parseInto[uint16](t, "65535")
	if err != nil || got != 65535 {
		t.Fatalf("got %d, err %v", got, err)
	}

	if _, err := parseInto[uint8](t, "256"); err == nil {
		t.Error("an out-of-range uint8 was accepted")
	}
}

func TestPointerToAnUnreadableTypeIsRefused(t *testing.T) {
	if err := bindError[struct {
		Ratio *complex128 `env:"RATIO"`
	}](t); !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseRejectsABadFloat(t *testing.T) {
	if _, err := parseInto[float32](t, "2.5.1"); err == nil {
		t.Error("a malformed float was accepted")
	}
}

func TestInvalidFieldCodec(t *testing.T) {
	t.Parallel()

	type config struct {
		Token chan int `env:"TOKEN,secret"`
	}

	codec, err := makeFieldCodec(reflect.TypeFor[config]().Field(0))
	if err == nil || !reflect.ValueOf(codec).IsZero() {
		t.Fatalf("expected a zero codec and an error, got format %q and %v", codec.format, err)
	}
}

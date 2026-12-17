package confmaker

import (
	"encoding"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

type fieldChecks uint8

const (
	checkShape fieldChecks = 1 << iota
	checkSecret
	checkHidden
)

var jsonFieldOptions = json.JoinOptions(
	json.RejectUnknownMembers(true),
	json.Deterministic(true),
	json.FormatNilSliceAsNull(true),
	json.FormatNilMapAsNull(true),
	json.WithUnmarshalers(json.JoinUnmarshalers(
		json.UnmarshalFromFunc[any](decodeJSONValue),
		json.UnmarshalFromFunc[*time.Duration](decodeJSONDuration),
	)),
	json.WithMarshalers(json.JoinMarshalers(
		json.MarshalToFunc[any](encodeJSONValue),
		json.MarshalToFunc[time.Duration](func(enc *jsontext.Encoder, value time.Duration) error {
			return enc.WriteToken(jsontext.String(value.String()))
		}),
	)),
)

type fieldInspector struct {
	seen     map[reflect.Type]fieldChecks
	isSecret bool
	err      error
}

func decodeJSONValue(dec *jsontext.Decoder, target any) error {
	if dec.PeekKind() == 'n' {
		t := reflect.TypeOf(target).Elem()
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
		default:
			if !isTextForm(t) && !isJSONDecoder(t) {
				return fmt.Errorf("null is not allowed for %s", t)
			}
		}
	}

	kind, index := dec.StackIndex(dec.StackDepth())
	isKey := kind == '{' && index%2 == 0
	switch codec := target.(type) {
	case encoding.TextUnmarshaler:
		if dec.PeekKind() != '"' {
			return errors.New("a text value must be a JSON string")
		}

		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if err := codec.UnmarshalText([]byte(token.String())); err != nil {
			return err
		}
	case json.Unmarshaler, json.UnmarshalerFrom:
		if !isKey {
			return errors.ErrUnsupported
		}
		switch reflect.TypeOf(target).Elem().Kind() {
		case reflect.Float32, reflect.Float64:
			if err := json.UnmarshalDecode(dec, target, json.WithUnmarshalers(nil)); err != nil {
				return err
			}
		default:
			return errors.ErrUnsupported
		}
	default:
		return errors.ErrUnsupported
	}

	if isKey {
		key := reflect.ValueOf(target).Elem()
		if !key.Comparable() {
			return errors.New("a map key must be comparable")
		}
		if !key.Equal(key) {
			return errors.New("a map key unequal to itself cannot be used in ENV")
		}
	}

	return nil
}

func decodeJSONDuration(dec *jsontext.Decoder, target *time.Duration) error {
	if dec.PeekKind() != '"' {
		raw, err := dec.ReadValue()
		if err != nil {
			return err
		}

		return fmt.Errorf(`a duration must be a JSON string such as "30s", got %s`, raw)
	}

	token, err := dec.ReadToken()
	if err != nil {
		return err
	}

	parsed, err := time.ParseDuration(token.String())
	if err != nil {
		return err
	}

	*target = parsed

	return nil
}

func encodeJSONValue(enc *jsontext.Encoder, source any) error {
	value := reflect.ValueOf(source).Elem()
	kind, index := enc.StackIndex(enc.StackDepth())
	if kind == '{' && index%2 == 0 && !value.Equal(value) {
		return errors.New("a map key unequal to itself cannot be represented in ENV")
	}

	if !isTextForm(value.Type()) {
		switch source.(type) {
		case json.Unmarshaler, json.UnmarshalerFrom:
			switch source.(type) {
			case json.Marshaler, json.MarshalerTo, encoding.TextMarshaler, encoding.TextAppender:
				return errors.ErrUnsupported
			default:
				return fmt.Errorf("custom decoder for %s requires an encoder to render a JSON default", value.Type())
			}
		case json.Marshaler, json.MarshalerTo, encoding.TextMarshaler, encoding.TextAppender:
			return fmt.Errorf("custom encoder for %s requires a decoder to render a JSON default", value.Type())
		}

		return errors.ErrUnsupported
	}

	text, isOK, err := textOf(value)
	if err != nil {
		return err
	}

	if !isOK {
		return fmt.Errorf("text type %s requires TextMarshaler or TextAppender to render a JSON default", value.Type())
	}

	return enc.WriteToken(jsontext.String(text))
}

func jsonParser(t reflect.Type) parser {
	return func(target reflect.Value, raw string) error {
		if len(strings.TrimSpace(raw)) == 0 {
			return fmt.Errorf("JSON value is empty; %s", emptyJSONHint(t))
		}

		next := reflect.New(t)
		if err := json.Unmarshal([]byte(raw), next.Interface(), jsonFieldOptions); err != nil {
			return err
		}

		target.Set(next.Elem())

		return nil
	}
}

func isJSONDecoder(t reflect.Type) bool {
	p := reflect.PointerTo(t)

	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) || p.Implements(reflect.TypeFor[json.UnmarshalerFrom]())
}

func emptyJSONHint(t reflect.Type) string {
	switch {
	case isJSONDecoder(t):
		return "write a JSON value accepted by the type's custom JSON decoder"
	case t.Kind() == reflect.Map:
		return "write {} for an empty map or null for none"
	case t.Elem() == reflect.TypeFor[byte]():
		if t.Kind() == reflect.Array {
			return fmt.Sprintf("write a base64 JSON string for %d bytes", t.Len())
		}

		return "write a base64 JSON string or null for none"
	case t.Kind() == reflect.Array:
		return fmt.Sprintf("write a JSON array with %d elements", t.Len())
	default:
		return "write [] for an empty list or null for none"
	}
}

func renderJSON(value reflect.Value) (string, error) {
	value = addressableValue(value)

	raw, err := json.Marshal(value.Addr().Interface(), jsonFieldOptions)
	if err != nil {
		return "", err
	}

	return string(raw), nil
}

func inspectField(t reflect.Type) (bool, error) {
	leaf := t
	if t.Kind() == reflect.Pointer {
		leaf = t.Elem()
	}
	if leaf.Kind() == reflect.Bool || isNumberOrString(leaf) {
		return leaf.Implements(secretValueType) || reflect.PointerTo(leaf).Implements(secretValueType), nil
	}

	checks := checkSecret
	if isCollection(t) && !isTextForm(t) {
		checks |= checkShape
	}
	inspector := fieldInspector{seen: make(map[reflect.Type]fieldChecks)}
	inspector.visit(t, checks)

	return inspector.isSecret, inspector.err
}

func (i *fieldInspector) visit(t reflect.Type, checks fieldChecks) {
	if i.isSecret {
		checks &= checkShape
	}
	if i.err != nil {
		checks &^= checkShape
	}
	if checks == 0 {
		return
	}
	isSensitive := t.Implements(secretValueType) || reflect.PointerTo(t).Implements(secretValueType)
	if checks&(checkSecret|checkHidden) != 0 && isSensitive {
		i.isSecret = true
		checks &= checkShape
	}
	if isTextForm(t) || isJSONDecoder(t) {
		checks &^= checkShape
		if checks != 0 {
			checks |= checkHidden
		}
	} else if checks&(checkSecret|checkHidden) != 0 && isCustomEncoderDefined(t) {
		checks |= checkHidden
	}
	checks &^= i.seen[t]
	if checks == 0 {
		return
	}
	i.seen[t] |= checks
	switch t.Kind() {
	case reflect.Pointer, reflect.Array, reflect.Slice:
		if checks&checkShape != 0 && t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Pointer {
			i.err = fmt.Errorf("unsupported pointer shape %s in a collection", t)
		}
		i.visit(t.Elem(), checks)
	case reflect.Map:
		i.visitMap(t, checks)
	case reflect.Struct:
		i.visitStruct(t, checks)
	default:
		if checks&checkShape != 0 && t.Kind() != reflect.Bool && !isNumberOrString(t) {
			i.err = fmt.Errorf("%s cannot be read from JSON", t)
		}
	}
}

func (i *fieldInspector) visitMap(t reflect.Type, checks fieldChecks) {
	key := t.Key()
	if checks&checkShape != 0 && key.Kind() == reflect.Pointer {
		i.err = fmt.Errorf("unsupported pointer shape %s in a collection", key)
	} else if checks&checkShape != 0 && !isNumberOrString(key) && !isTextForm(key) {
		i.err = fmt.Errorf("unsupported JSON map key %s", key)
	}
	i.visit(key, checks)
	i.visit(t.Elem(), checks)
}

func (i *fieldInspector) visitStruct(t reflect.Type, checks fieldChecks) {
	for field := range t.Fields() {
		next := checks
		if (!field.IsExported() && !field.Anonymous) || field.Tag.Get("json") == "-" {
			next &= checkHidden
			if next == 0 {
				continue
			}
		}
		if next&(checkSecret|checkHidden) != 0 {
			_, flags, ok := strings.Cut(field.Tag.Get("env"), ",")
			if ok && slices.Contains(strings.Split(flags, ","), "secret") {
				i.isSecret = true
			}
		}
		i.visit(field.Type, next)
	}
}

func isNumberOrString(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return true
	}

	return false
}

func isCustomEncoderDefined(t reflect.Type) bool {
	p := reflect.PointerTo(t)

	return p.Implements(reflect.TypeFor[json.Marshaler]()) ||
		p.Implements(reflect.TypeFor[json.MarshalerTo]()) ||
		p.Implements(reflect.TypeFor[encoding.TextMarshaler]()) ||
		p.Implements(reflect.TypeFor[encoding.TextAppender]())
}

package confmaker

import (
	"encoding"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

var jsonFieldOptions = json.JoinOptions(
	json.RejectUnknownMembers(true),
	json.Deterministic(true),
	json.FormatNilSliceAsNull(true),
	json.FormatNilMapAsNull(true),
	json.WithUnmarshalers(json.JoinUnmarshalers(
		json.UnmarshalFromFunc[any](decodeJSONText),
		json.UnmarshalFromFunc[*time.Duration](decodeJSONDuration),
	)),
	json.WithMarshalers(json.JoinMarshalers(
		json.MarshalToFunc[any](encodeJSONText),
		json.MarshalToFunc[time.Duration](func(enc *jsontext.Encoder, value time.Duration) error {
			return enc.WriteToken(jsontext.String(value.String()))
		}),
	)),
)

func decodeJSONText(dec *jsontext.Decoder, target any) error {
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

	unmarshaler, isOK := target.(encoding.TextUnmarshaler)
	if !isOK {
		return errors.ErrUnsupported
	}

	if dec.PeekKind() != '"' {
		return fmt.Errorf("a text value must be a JSON string")
	}

	kind, index := dec.StackIndex(dec.StackDepth())
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}

	if err := unmarshaler.UnmarshalText([]byte(token.String())); err != nil {
		return err
	}

	if kind == '{' && index%2 == 0 {
		key := reflect.ValueOf(target).Elem()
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

func encodeJSONText(enc *jsontext.Encoder, source any) error {
	value := reflect.ValueOf(source).Elem()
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

	kind, index := enc.StackIndex(enc.StackDepth())
	if kind == '{' && index%2 == 0 && !value.Equal(value) {
		return errors.New("a map key unequal to itself cannot be represented in ENV")
	}

	text, isOK, err := textOf(value)
	if err != nil {
		return err
	}

	if !isOK {
		return fmt.Errorf("text type %s requires encoding.TextMarshaler to render a JSON default", value.Type())
	}

	return enc.WriteToken(jsontext.String(text))
}

func jsonParser(t reflect.Type) (parser, error) {
	empty, err := emptyJSONHint(t)
	if err != nil {
		return nil, err
	}

	if err := checkJSONType(t, make(map[reflect.Type]bool)); err != nil {
		return nil, err
	}

	return func(target reflect.Value, raw string) error {
		if len(strings.TrimSpace(raw)) == 0 {
			return fmt.Errorf("JSON value is empty; %s", empty)
		}

		next := reflect.New(t)
		if err := json.Unmarshal([]byte(raw), next.Interface(), jsonFieldOptions); err != nil {
			return describeJSONError(err)
		}

		target.Set(next.Elem())

		return nil
	}, nil
}

func isJSONDecoder(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) || p.Implements(reflect.TypeFor[json.UnmarshalerFrom]())
}

func emptyJSONHint(t reflect.Type) (string, error) {
	if isJSONDecoder(t) {
		return "write a JSON value accepted by the type's custom JSON decoder", nil
	}
	switch t.Kind() {
	case reflect.Slice:
		return "write [] for an empty list or null for none", nil
	case reflect.Map:
		return "write {} for an empty map or null for none", nil
	case reflect.Array:
		return fmt.Sprintf("write a JSON array with %d elements", t.Len()), nil
	}
	return "", fmt.Errorf("unsupported JSON field %s", t)
}

func describeJSONError(err error) error {
	if syntactic, isOK := errors.AsType[*jsontext.SyntacticError](err); isOK {
		return jsonValueError{
			message: fmt.Sprintf(
				"invalid JSON at %s, offset %d: %v",
				jsonLocation(syntactic.JSONPointer),
				syntactic.ByteOffset,
				syntactic.Err,
			),
			err: err,
		}
	}

	if semantic, isOK := errors.AsType[*json.SemanticError](err); isOK {
		if semantic.Err != nil {
			return jsonValueError{
				message: fmt.Sprintf("JSON at %s: %v", jsonLocation(semantic.JSONPointer), semantic.Err),
				err:     err,
			}
		}

		return jsonValueError{
			message: fmt.Sprintf(
				"JSON at %s: %s cannot be read into %s",
				jsonLocation(semantic.JSONPointer),
				jsonKindName(semantic.JSONKind),
				semantic.GoType,
			),
			err: err,
		}
	}

	return err
}

type jsonValueError struct {
	message string
	err     error
}

func (e jsonValueError) Error() string { return e.message }

func (e jsonValueError) Unwrap() error { return e.err }

func jsonLocation(pointer jsontext.Pointer) string {
	if len(pointer) == 0 {
		return "the top level"
	}

	return fmt.Sprintf("%q", string(pointer))
}

func jsonKindName(kind jsontext.Kind) string {
	switch kind {
	case 'n':
		return "null"
	case 'f', 't':
		return "a boolean"
	case '"':
		return "a string"
	case '0':
		return "a number"
	case '{':
		return "an object"
	case '[':
		return "an array"
	default:
		return "a value"
	}
}

func renderJSON(value reflect.Value) (string, error) {
	value = addressableValue(value)

	raw, err := json.Marshal(value.Addr().Interface(), jsonFieldOptions)
	if err != nil {
		return string(raw), err
	}

	return string(raw), nil
}

func checkJSONType(t reflect.Type, seen map[reflect.Type]bool) error {
	if seen[t] {
		return nil
	}

	seen[t] = true
	if t.Kind() == reflect.Interface {
		return fmt.Errorf("JSON requires concrete types, got %s", t)
	}

	if isTextForm(t) {
		return nil
	}

	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && !isTextForm(t.Elem()) {
			if t.Kind() == reflect.Slice && t.Name() != "" && isJSONDecoder(t) {
				return nil
			}
			return fmt.Errorf("JSON would read %s as base64 text; use a string", t)
		}

		return checkJSONType(t.Elem(), seen)
	case reflect.Pointer:
		return fmt.Errorf("unsupported pointer shape %s in a collection", t)
	case reflect.Map:
		key := t.Key()
		if err := checkJSONType(key, seen); err != nil {
			return err
		}
		if key.Kind() != reflect.String && !reflect.PointerTo(key).Implements(textUnmarshalerType) {
			switch key.Kind() {
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
				reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			default:
				return fmt.Errorf("JSON map key %s must have a string, integer, or text representation", key)
			}
		}

		return checkJSONType(t.Elem(), seen)
	case reflect.Struct:
		return fmt.Errorf("JSON structs are not supported: %s; use nested fields with env:\"prefix=...\" or a text type", t)
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
	default:
		return fmt.Errorf("%s cannot be read from JSON", t)
	}

	return nil
}

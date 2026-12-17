package confmaker

import (
	"encoding"
	"fmt"
	"reflect"
	"strconv"
	"time"
)

var (
	durationType        = reflect.TypeFor[time.Duration]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

type renderer func(reflect.Value) (string, error)

type fieldCodec struct {
	format string
	parse  parser
	render renderer
}

type parser func(target reflect.Value, raw string) error

func makeFieldCodec(field reflect.StructField) (fieldCodec, error) {
	t := field.Type
	if t.Kind() == reflect.Pointer {
		elem := t.Elem()
		if elem.Kind() == reflect.Pointer ||
			(!isTextForm(elem) && (isCollection(elem) || elem.Kind() == reflect.Struct)) {
			return fieldCodec{}, fmt.Errorf("pointer %s must refer to a scalar or text type", t)
		}
	}
	if isCollection(t) && !isTextForm(t) {
		return fieldCodec{parse: jsonParser(t), render: renderJSON, format: "json"}, nil
	}
	parse, err := scalarParser(t)
	if err != nil {
		return fieldCodec{}, err
	}

	return fieldCodec{parse: parse, render: renderValue, format: "text"}, nil
}

func isCollection(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice:
		return true
	}

	return false
}

func scalarParser(t reflect.Type) (parser, error) {
	if isTextForm(t) {
		return parseText, nil
	}

	if t.Kind() == reflect.Pointer {
		return pointerParser(t)
	}

	if t == durationType {
		return parseDuration, nil
	}

	switch t.Kind() {
	case reflect.String:
		return parseString, nil
	case reflect.Bool:
		return parseBool, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return parseInt, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return parseUint, nil
	case reflect.Float32, reflect.Float64:
		return parseFloat, nil
	default:
		return nil, fmt.Errorf("%s cannot be read from a variable", t)
	}
}

func pointerParser(t reflect.Type) (parser, error) {
	parseElement, err := scalarParser(t.Elem())
	if err != nil {
		return nil, err
	}

	return func(target reflect.Value, raw string) error {
		pointer := reflect.New(t.Elem())
		if err := parseElement(pointer.Elem(), raw); err != nil {
			return err
		}

		target.Set(pointer)

		return nil
	}, nil
}

func parseText(target reflect.Value, raw string) error {
	next := reflect.New(target.Type())
	unmarshaler, _ := reflect.TypeAssert[encoding.TextUnmarshaler](next)

	if err := unmarshaler.UnmarshalText([]byte(raw)); err != nil {
		return err
	}

	target.Set(next.Elem())

	return nil
}

func parseString(target reflect.Value, raw string) error {
	target.SetString(raw)

	return nil
}

func parseBool(target reflect.Value, raw string) error {
	isParsed, err := strconv.ParseBool(raw)
	if err != nil {
		return makeScalarParseErrorf(err, "%q is not a boolean", raw)
	}

	target.SetBool(isParsed)

	return nil
}

func parseInt(target reflect.Value, raw string) error {
	parsed, err := strconv.ParseInt(raw, 10, target.Type().Bits())
	if err != nil {
		return makeScalarParseErrorf(err, "%q is not %s", raw, target.Type())
	}

	target.SetInt(parsed)

	return nil
}

func parseUint(target reflect.Value, raw string) error {
	parsed, err := strconv.ParseUint(raw, 10, target.Type().Bits())
	if err != nil {
		return makeScalarParseErrorf(err, "%q is not %s", raw, target.Type())
	}

	target.SetUint(parsed)

	return nil
}

func parseFloat(target reflect.Value, raw string) error {
	parsed, err := strconv.ParseFloat(raw, target.Type().Bits())
	if err != nil {
		return makeScalarParseErrorf(err, "%q is not %s", raw, target.Type())
	}

	target.SetFloat(parsed)

	return nil
}

func parseDuration(target reflect.Value, raw string) error {
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return makeScalarParseErrorf(err, "%q is not a duration such as \"30s\" or \"5m\"", raw)
	}

	target.SetInt(int64(parsed))

	return nil
}

func isTextForm(t reflect.Type) bool {
	return reflect.PointerTo(t).Implements(textUnmarshalerType)
}

func addressableValue(value reflect.Value) reflect.Value {
	if value.CanAddr() {
		return value
	}

	addressable := reflect.New(value.Type()).Elem()
	addressable.Set(value)

	return addressable
}

func textOf(value reflect.Value) (string, bool, error) {
	value = addressableValue(value)

	if appender, isOK := reflect.TypeAssert[encoding.TextAppender](value.Addr()); isOK {
		text, err := appender.AppendText(nil)
		if err != nil {
			return "", true, err
		}

		return string(text), true, nil
	}
	if marshaler, isOK := reflect.TypeAssert[encoding.TextMarshaler](value.Addr()); isOK {
		text, err := marshaler.MarshalText()
		if err != nil {
			return "", true, err
		}

		return string(text), true, nil
	}

	return "", false, nil
}

func renderValue(value reflect.Value) (string, error) {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return "", nil
		}

		return renderValue(value.Elem())
	}

	if isTextForm(value.Type()) {
		text, isOK, err := textOf(value)
		if !isOK {
			return "", fmt.Errorf("%s requires TextMarshaler or TextAppender", value.Type())
		}
		if err != nil {
			return text, err
		}

		return text, nil
	}

	if value.Type() == durationType {
		return time.Duration(value.Int()).String(), nil
	}

	switch value.Kind() {
	case reflect.String:
		return value.String(), nil
	case reflect.Bool:
		return strconv.FormatBool(value.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(value.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(value.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(value.Float(), 'g', -1, value.Type().Bits()), nil
	default:
		return "", fmt.Errorf("%s has no ENV text representation", value.Type())
	}
}

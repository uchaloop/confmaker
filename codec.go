package confmaker

import (
	"encoding"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// renderer turns a field's default back into the text its variable would carry.
type renderer func(reflect.Value) (string, error)

// fieldCodec pairs the parser and renderer for the same ENV representation.
type fieldCodec struct {
	parse  parser
	render renderer
}

// makeFieldCodec chooses how a field is read and rendered: envFormat:"json", or the
// plain syntax with the field's separators.
func makeFieldCodec(field reflect.StructField) (fieldCodec, error) {
	format, isExplicit := field.Tag.Lookup("envFormat")
	if isExplicit {
		if format != "json" {
			return fieldCodec{}, fmt.Errorf("unknown envFormat %q; supported format is json", format)
		}

		for _, tag := range []string{"envSeparator", "envKeyValSeparator"} {
			if _, isPresent := field.Tag.Lookup(tag); isPresent {
				return fieldCodec{}, fmt.Errorf("envFormat json cannot be combined with %s", tag)
			}
		}

		parse, err := jsonParser(field.Type)

		if err != nil {
			return fieldCodec{}, err
		}

		return fieldCodec{parse: parse, render: renderJSON}, nil
	}

	// Lookup, not Get: an envSeparator written empty is an error, not the default.
	separator, isSeparatorDeclared := field.Tag.Lookup("envSeparator")
	if !isSeparatorDeclared {
		separator = defaultSeparator
	}

	keyValSeparator, isKeyValSeparatorDeclared := field.Tag.Lookup("envKeyValSeparator")
	if !isKeyValSeparatorDeclared {
		keyValSeparator = defaultKeyValSeparator
	}

	// A separator on a field that is not split would be ignored in silence. A
	// type with its own text form reads the whole value, so it is not split.
	isSplit := !isTextForm(field.Type)
	if isSeparatorDeclared && !(isSplit && (field.Type.Kind() == reflect.Slice || field.Type.Kind() == reflect.Map)) {
		return fieldCodec{}, fmt.Errorf("envSeparator applies to a slice or map read in the plain syntax, not %s", field.Type)
	}

	if isKeyValSeparatorDeclared && !(isSplit && field.Type.Kind() == reflect.Map) {
		return fieldCodec{}, fmt.Errorf("envKeyValSeparator applies to a map read in the plain syntax, not %s", field.Type)
	}

	parse, err := fieldParser(field.Type, separator, keyValSeparator)

	if err != nil {
		return fieldCodec{}, err
	}

	return fieldCodec{
		parse: parse,
		render: func(value reflect.Value) (string, error) {
			return renderValue(value, separator, keyValSeparator)
		},
	}, nil
}

// defaultSeparator splits the elements of a slice and the entries of a map. The
// envSeparator tag overrides it.
const defaultSeparator = ","

// defaultKeyValSeparator splits one map entry into its key and its value. The
// envKeyValSeparator tag overrides it.
const defaultKeyValSeparator = ":"

var (
	byteType            = reflect.TypeFor[byte]()
	durationType        = reflect.TypeFor[time.Duration]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// parser assigns the text of one variable to one value.
type parser func(target reflect.Value, raw string) error

// fieldParser compiles the parser for one ENV field.
func fieldParser(t reflect.Type, separator, keyValSeparator string) (parser, error) {
	if t.Kind() != reflect.Slice && t.Kind() != reflect.Map {
		return scalarParser(t)
	}

	// A named collection with UnmarshalText owns its whole syntax.
	if isTextForm(t) {
		return parseText, nil
	}

	if t.Kind() == reflect.Slice {
		return sliceParser(t, separator)
	}

	return mapParser(t, separator, keyValSeparator)
}

// scalarParser returns the parser for a single value.
func scalarParser(t reflect.Type) (parser, error) {
	if isTextForm(t) {
		return parseText, nil
	}

	if t.Kind() == reflect.Pointer {
		return pointerParser(t)
	}

	// Duration is an int64 underneath, so it has to be recognised by type before
	// the integer case turns "30s" into a parse error.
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

// pointerParser allocates the value behind a pointer and fills it.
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

// sliceParser splits a value on separator and parses each element. An empty
// value yields an empty slice rather than a nil one: the variable was set, so
// the field is assigned.
func sliceParser(t reflect.Type, separator string) (parser, error) {
	// The exact type, not the kind: a named byte-sized type is a type of its own,
	// and reads from text as a number or through the text form it declares.
	if t.Elem() == byteType {
		return nil, errors.New("a byte slice has no unambiguous text form; use a string")
	}

	// Splitting on nothing yields one element per character.
	if len(separator) == 0 {
		return nil, errors.New("envSeparator is empty; a slice needs something to split on")
	}

	parseElement, err := scalarParser(t.Elem())
	if err != nil {
		return nil, err
	}

	return func(target reflect.Value, raw string) error {
		parts := splitNonEmpty(raw, separator)

		slice := reflect.MakeSlice(t, len(parts), len(parts))
		for i, part := range parts {
			if err := parseElement(slice.Index(i), part); err != nil {
				return fmt.Errorf("element %d: %w", i, err)
			}
		}

		target.Set(slice)

		return nil
	}, nil
}

// mapParser reads entries of the form "key<keyValSeparator>value", themselves
// split on separator. A duplicate key is an error rather than a silent
// overwrite, and surrounding whitespace is rejected rather than trimmed, so
// "a: 1" reports itself instead of yielding the value " 1".
func mapParser(t reflect.Type, separator, keyValSeparator string) (parser, error) {
	if t.Key().Kind() == reflect.Pointer {
		return nil, fmt.Errorf("map key %s is a pointer; ENV map keys must compare by value", t.Key())
	}

	if len(separator) == 0 {
		return nil, errors.New("envSeparator is empty; a map needs something to split entries on")
	}

	if len(keyValSeparator) == 0 {
		return nil, errors.New("envKeyValSeparator is empty; a map needs something to split a key from its value")
	}

	parseKey, err := scalarParser(t.Key())
	if err != nil {
		return nil, fmt.Errorf("map key: %w", err)
	}

	parseValue, err := scalarParser(t.Elem())
	if err != nil {
		return nil, fmt.Errorf("map value: %w", err)
	}

	return func(target reflect.Value, raw string) error {
		if len(raw) == 0 {
			target.Set(reflect.MakeMap(t))

			return nil
		}

		result := reflect.MakeMapWithSize(t, strings.Count(raw, separator)+1)
		// SetMapIndex copies, so one key and one value serve every entry. Each is
		// reset first: a type's UnmarshalText need not overwrite all of itself.
		key, value := reflect.New(t.Key()).Elem(), reflect.New(t.Elem()).Elem()

		for entry := range strings.SplitSeq(raw, separator) {
			rawKey, rawValue, isFound := strings.Cut(entry, keyValSeparator)
			if !isFound {
				return fmt.Errorf("entry %q has no %q separating key from value", entry, keyValSeparator)
			}

			if err := checkUntrimmed(rawKey, "key"); err != nil {
				return err
			}

			if err := checkUntrimmed(rawValue, "value"); err != nil {
				return err
			}

			key.SetZero()
			if err := parseKey(key, rawKey); err != nil {
				return fmt.Errorf("key %q: %w", rawKey, err)
			}

			// NaN, including inside a custom key, cannot be found again in a
			// map and would bypass the duplicate-key check below.
			if !key.Equal(key) {
				return fmt.Errorf("key %q is not equal to itself and cannot be used as an ENV map key", rawKey)
			}

			if result.MapIndex(key).IsValid() {
				return fmt.Errorf("key %q appears more than once", rawKey)
			}

			value.SetZero()
			if err := parseValue(value, rawValue); err != nil {
				return fmt.Errorf("key %q: %w", rawKey, err)
			}

			result.SetMapIndex(key, value)
		}

		target.Set(result)

		return nil
	}, nil
}

func parseText(target reflect.Value, raw string) error {
	// A present variable replaces the field, even when its decoder merges into
	// the receiver. Keep defaults and their backing storage untouched on error.
	next := reflect.New(target.Type())
	// isTextForm established the method set, so the assertion holds. It is
	// made on the reflect.Value itself rather than on what Interface returns,
	// which is the same method set the parser was chosen from.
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
		return makeScalarParseErrorf(
			err,
			"%q is not %s",
			raw,
			target.Type(),
		)
	}

	target.SetInt(parsed)

	return nil
}

func parseUint(target reflect.Value, raw string) error {
	parsed, err := strconv.ParseUint(raw, 10, target.Type().Bits())
	if err != nil {
		return makeScalarParseErrorf(
			err,
			"%q is not %s",
			raw,
			target.Type(),
		)
	}

	target.SetUint(parsed)

	return nil
}

func parseFloat(target reflect.Value, raw string) error {
	parsed, err := strconv.ParseFloat(raw, target.Type().Bits())
	if err != nil {
		return makeScalarParseErrorf(
			err,
			"%q is not %s",
			raw,
			target.Type(),
		)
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

// isTextForm reports whether a value of type t decodes itself from text.
// The method set of *T is checked, not T's, because UnmarshalText has to take a
// pointer to have anything to assign to.
func isTextForm(t reflect.Type) bool {
	return reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// splitNonEmpty splits raw on separator, treating an empty raw as no elements at
// all rather than as one empty element.
func splitNonEmpty(raw, separator string) []string {
	if len(raw) == 0 {
		return nil
	}

	return strings.Split(raw, separator)
}

// checkUntrimmed rejects surrounding whitespace in map keys and values.
func checkUntrimmed(part, kind string) error {
	if part != strings.TrimSpace(part) {
		return fmt.Errorf("%s %q is padded with whitespace", kind, part)
	}

	return nil
}

// addressableValue preserves addressable values and copies others so pointer-
// receiver marshalers can be called, including for map entries.
func addressableValue(value reflect.Value) reflect.Value {
	if value.CanAddr() {
		return value
	}

	addressable := reflect.New(value.Type()).Elem()
	addressable.Set(value)

	return addressable
}

// textOf uses the same pointer method set as the parser. Map entries need an
// addressable copy to expose pointer-receiver MarshalText methods.
func textOf(value reflect.Value) (string, bool, error) {
	value = addressableValue(value)

	if marshaler, isOK := reflect.TypeAssert[encoding.TextMarshaler](value.Addr()); isOK {
		text, err := marshaler.MarshalText()
		if err != nil {
			return string(text), true, err
		}

		return string(text), true, nil
	}

	return "", false, nil
}

// renderValue encodes a default using the field's ENV syntax. Nil pointers
// render as an empty placeholder; leaving their variable unset preserves nil.
// Stringer is intentionally not used: display text need not be parseable.
func renderValue(value reflect.Value, separator, keyValSeparator string) (string, error) {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return "", nil
		}

		return renderValue(value.Elem(), separator, keyValSeparator)
	}

	if isTextForm(value.Type()) {
		if text, isOK, err := textOf(value); isOK {
			if err != nil {
				return text, err
			}

			return text, nil
		}

		return "", fmt.Errorf("%s implements TextUnmarshaler but not TextMarshaler", value.Type())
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
		return strconv.FormatFloat(
			value.Float(),
			'g',
			-1,
			value.Type().Bits(),
		), nil
	case reflect.Slice:
		parts := make([]string, value.Len())
		for i := range parts {
			var err error
			parts[i], err = renderValue(value.Index(i), separator, keyValSeparator)
			if err != nil {
				return "", fmt.Errorf("element %d: %w", i, err)
			}

			if isNilPointer(value.Index(i)) {
				return "", fmt.Errorf("element %d: a nil pointer cannot be represented in an ENV collection", i)
			}
		}

		return joinParts(parts, separator)
	case reflect.Map:
		return renderMap(value, separator, keyValSeparator)
	default:
		return "", fmt.Errorf("%s has no ENV text representation", value.Type())
	}
}

// isNilPointer checks every pointer in a collection element's chain. ENV
// parsing allocates the entire chain, so an inner nil cannot round-trip either.
func isNilPointer(value reflect.Value) bool {
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return true
		}

		value = value.Elem()
	}

	return false
}

// joinParts also detects separators overlapping element boundaries, including
// multi-byte separators, and the ambiguous one-element empty slice.
func joinParts(parts []string, separator string) (string, error) {
	raw := strings.Join(parts, separator)
	if !slices.Equal(splitNonEmpty(raw, separator), parts) {
		return "", fmt.Errorf("collection cannot be represented with envSeparator %q without losing elements", separator)
	}

	return raw, nil
}

// renderMap sorts encoded entries to make the output deterministic.
func renderMap(value reflect.Value, separator, keyValSeparator string) (string, error) {
	parts := make([]string, 0, value.Len())
	iter := value.MapRange()
	for iter.Next() {
		key, item := iter.Key(), iter.Value()
		if !key.Equal(key) {
			return "", errors.New("a map key unequal to itself cannot be represented in ENV")
		}

		if isNilPointer(key) || isNilPointer(item) {
			return "", errors.New("a nil pointer cannot be represented in an ENV map")
		}

		k, err := renderValue(key, separator, keyValSeparator)
		if err != nil {
			return "", fmt.Errorf("map key: %w", err)
		}

		v, err := renderValue(item, separator, keyValSeparator)
		if err != nil {
			return "", fmt.Errorf("map value: %w", err)
		}

		if err := checkUntrimmed(k, "key"); err != nil {
			return "", err
		}

		if err := checkUntrimmed(v, "value"); err != nil {
			return "", err
		}

		entry := k + keyValSeparator + v
		parsedKey, parsedValue, isFound := strings.Cut(entry, keyValSeparator)
		if !isFound || parsedKey != k || parsedValue != v {
			return "", fmt.Errorf("map entry cannot be represented with envKeyValSeparator %q", keyValSeparator)
		}

		parts = append(parts, entry)
	}

	slices.Sort(parts)
	// Distinct Go keys may marshal to the same text. Such a default would be
	// rejected as duplicate keys when read back.
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		key, _, _ := strings.Cut(part, keyValSeparator)
		if _, isOK := seen[key]; isOK {
			return "", errors.New("map keys have duplicate ENV text representations")
		}

		seen[key] = struct{}{}
	}

	return joinParts(parts, separator)
}

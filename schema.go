package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// fieldSpec describes a leaf without holding a config value or rendered default.
// A registration shares this immutable schema between loading and inspection.
type fieldSpec struct {
	Name, Type                         string
	format, separator, keyValSeparator string
	Description                        string
	IsRequired, IsSecret               bool
	IsNotEmpty                         bool
	field                              string
	index                              []int
	render                             renderer
	parse                              parser
}

// prepareConfig validates registration options and compiles the schema before
// defaults or validation run. EnvPrefix may run while resolving options.
// Loading and manifest generation use the same path.
func prepareConfig[T any](name string, opts []ConfigOption) (configSettings, []fieldSpec, error) {
	settings, err := resolveSettings[T](name, opts)
	if err != nil {
		return settings, nil, attachConfigInstance(name, makeConfigError(
			ErrorDeclaration,
			"",
			"",
			err,
		))
	}

	fields, err := compileSchema(reflect.TypeFor[T](), settings.prefix)
	if err != nil {
		return settings, nil, wrapConfigError(settings.name, err)
	}

	return settings, fields, nil
}

// compileSchema requires a struct type validated by prepareConfig.
// It returns one fieldSpec per variable it
// reads, under the given prefix. Every problem in the declaration is reported at
// once, so a config with two mistakes does not take two runs to fix.
//
// A field is a leaf when its env tag names a variable. A struct field without
// one is descended into, extending the prefix with its envPrefix tag; anything
// else without an env tag is not configuration and is skipped.
func compileSchema(root reflect.Type, prefix string) ([]fieldSpec, error) {
	var errs []error

	// Most fields of a config are configuration, so the top-level count is a
	// close lower bound on the leaves - and a nested struct grows the slice from
	// there rather than from nothing.
	fieldSpecs := make([]fieldSpec, 0, root.NumField())

	appendFields(
		&fieldSpecs,
		&errs,
		root,
		prefix,
		"",
		nil,
	)

	errs = append(errs, checkCollisions(fieldSpecs)...)

	return fieldSpecs, errors.Join(errs...)
}

// checkCollisions reports variables two fields both claim. One value would fill
// both fields and the manifest would list the name twice - almost always an
// envPrefix left off a second nested struct.
func checkCollisions(fieldSpecs []fieldSpec) []error {
	claimed := make(map[string]string, len(fieldSpecs))

	var errs []error

	for _, b := range fieldSpecs {
		if first, isTaken := claimed[b.Name]; isTaken {
			errs = append(errs, makeConfigError(
				ErrorConflict,
				b.Name,
				b.field,
				fmt.Errorf(
					"variable %q is claimed by both %s and %s; give one of them an envPrefix",
					b.Name,
					first,
					b.field,
				),
			))

			continue
		}

		claimed[b.Name] = b.field
	}

	return errs
}

func appendFields(fieldSpecs *[]fieldSpec, errs *[]error, structType reflect.Type, prefix, path string, parent []int) {
	for field := range structType.Fields() {
		// An unexported field cannot be assigned, an embedded unexported type
		// included, so it is not configuration.
		if len(field.PkgPath) != 0 {
			continue
		}

		fieldPath := path + field.Name
		name, suffix, isOptionSet := strings.Cut(field.Tag.Get("env"), ",")
		appendFieldError := func(err error) {
			variableName := ""
			if len(name) != 0 {
				variableName = prefix + name
			}

			*errs = append(*errs, makeConfigError(
				ErrorDeclaration,
				variableName,
				fieldPath,
				err,
			))
		}
		// `env:"-"` takes the field out of the config entirely, nested fields
		// included.
		if name == "-" {
			continue
		}

		if _, isDeclared := field.Tag.Lookup("envDefault"); isDeclared {
			appendFieldError(fmt.Errorf(
				"field %s declares envDefault; a default belongs in SetDefaults, where code and tests can see it",
				fieldPath,
			))

			continue
		}

		index := make([]int, len(parent)+len(field.Index))
		copy(index, parent)
		copy(index[len(parent):], field.Index)
		_, isPrefixDeclared := field.Tag.Lookup("envPrefix")
		_, isFormatDeclared := field.Tag.Lookup("envFormat")
		_, isSeparatorDeclared := field.Tag.Lookup("envSeparator")
		_, isKeyValSeparatorDeclared := field.Tag.Lookup("envKeyValSeparator")

		switch {
		case len(name) == 0 && isFormatDeclared:
			appendFieldError(fmt.Errorf("field %s declares envFormat but names no variable", fieldPath))
		case len(name) == 0 && (isSeparatorDeclared || isKeyValSeparatorDeclared):
			appendFieldError(fmt.Errorf("field %s declares a separator but names no variable", fieldPath))
		case len(name) != 0 && isPrefixDeclared:
			// envPrefix extends the prefix a nested struct is read under. On a
			// field that names its own variable it reads nothing, so a prefix
			// meant to apply would silently not.
			appendFieldError(fmt.Errorf(
				"field %s names a variable and declares envPrefix; write the prefix into the variable name instead",
				fieldPath,
			))
		case len(name) != 0:
			leaf, err := compileField(
				field,
				name,
				suffix,
				prefix,
				fieldPath,
				index,
			)
			if err != nil {
				*errs = append(*errs, makeConfigError(
					ErrorDeclaration,
					prefix+name,
					fieldPath,
					err,
				))

				continue
			}

			*fieldSpecs = append(*fieldSpecs, leaf)
		case isOptionSet:
			// A tag of options alone reads nothing. Treating it as an untagged
			// field would drop a field its author plainly meant to configure.
			appendFieldError(fmt.Errorf(
				"field %s carries env options but names no variable", fieldPath,
			))
		case field.Type.Kind() == reflect.Struct:
			appendFields(
				fieldSpecs,
				errs,
				field.Type,
				prefix+field.Tag.Get("envPrefix"),
				fieldPath+".",
				index,
			)
		case isNestedConfig(field.Type):
			appendFieldError(fmt.Errorf(
				"field %s nests a config through %s; nest by value so the variables it reads are known from the type",
				fieldPath, field.Type.Kind(),
			))
		case isPrefixDeclared:
			// The field is not configuration at all: it names no variable and
			// is not a struct to descend into, so the prefix extends nothing
			// and the field is skipped entirely. Saying so beats dropping it.
			appendFieldError(fmt.Errorf(
				"field %s declares envPrefix but is not a struct nested by value; only such a struct extends the prefix",
				fieldPath,
			))
		}
	}
}

// compileField builds the fieldSpec of a field that names a variable, choosing the
// parser its type calls for.
func compileField(
	field reflect.StructField,
	name, suffix, prefix, fieldPath string,
	index []int,
) (fieldSpec, error) {
	opts, err := parseEnvTagOptions(suffix)
	if err != nil {
		return fieldSpec{}, fmt.Errorf("field %s: %w", fieldPath, err)
	}

	if err := checkPointerChains(field.Type, make(map[reflect.Type]bool)); err != nil {
		return fieldSpec{}, fmt.Errorf("field %s: %w", fieldPath, err)
	}

	// The environment cannot carry a name with = or NUL: such a variable could
	// be passed through WithEnv but never set in a process.
	fullName := prefix + name
	if strings.ContainsAny(fullName, "=\x00") {
		return fieldSpec{}, fmt.Errorf("field %s reads %q, which no environment variable can be named", fieldPath, fullName)
	}

	isSecret := opts.isSecret || isSecretType(field.Type)
	codec, err := makeFieldCodec(field)
	if err != nil {
		return fieldSpec{}, fmt.Errorf("field %s: %w", fieldPath, err)
	}

	format := field.Tag.Get("envFormat")
	if len(format) == 0 {
		format = "plain"
	}
	sep, kv := "", ""
	if format == "plain" && !isTextForm(field.Type) {
		if field.Type.Kind() == reflect.Slice || field.Type.Kind() == reflect.Map {
			sep = field.Tag.Get("envSeparator")
			if len(sep) == 0 {
				sep = defaultSeparator
			}
		}
		if field.Type.Kind() == reflect.Map {
			kv = field.Tag.Get("envKeyValSeparator")
			if len(kv) == 0 {
				kv = defaultKeyValSeparator
			}
		}
	}
	return fieldSpec{
		format:          format,
		separator:       sep,
		keyValSeparator: kv,
		Name:            fullName,
		Type:            field.Type.String(),
		Description:     field.Tag.Get("envDescription"),
		IsRequired:      opts.isRequired || opts.isNotEmpty,
		IsNotEmpty:      opts.isNotEmpty,
		IsSecret:        isSecret,
		field:           fieldPath,
		index:           index,
		parse:           codec.parse,
		render:          codec.render,
	}, nil
}

// isNestedConfig reports whether t reaches a config through a pointer or a
// collection - a shape whose variables cannot be known from the type alone,
// because they depend on what is allocated or how many elements exist.
//
// Only a struct that names variables of its own counts. A field holding a
// decimal, a nullable, or a timestamp reaches a struct too, and one without an
// env tag is simply not configuration, the same as any other untagged field.
func isNestedConfig(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return isVariableDeclared(t.Elem())
	default:
		return false
	}
}

// isVariableDeclared follows nested shapes with cycle protection. Untagged
// fields only count as configuration when their type graph declares ENV fields.
func isVariableDeclared(t reflect.Type) bool {
	return isTypeVariableDeclared(t, make(map[reflect.Type]bool))
}

func isTypeVariableDeclared(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}

	seen[t] = true

	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return isTypeVariableDeclared(t.Elem(), seen)
	case reflect.Struct:
		for field := range t.Fields() {
			if len(field.PkgPath) != 0 {
				continue
			}

			name, _, _ := strings.Cut(field.Tag.Get("env"), ",")
			if name == "-" {
				continue
			}

			if len(name) != 0 || isTypeVariableDeclared(field.Type, seen) {
				return true
			}
		}
	}

	return false
}

// checkPointerChains rejects pointer-only cycles, while allowing recursive
// structs and collections whose pointers eventually reach a concrete shape.
func checkPointerChains(t reflect.Type, seen map[reflect.Type]bool) error {
	return checkENVShape(t, false, seen)
}

func checkENVShape(t reflect.Type, isInCollection bool, seen map[reflect.Type]bool) error {
	if t.Kind() == reflect.Pointer {
		if isInCollection || t.Elem().Kind() == reflect.Pointer {
			return fmt.Errorf("unsupported pointer shape %s", t)
		}
		elem := t.Elem()
		if isTextForm(elem) {
			return nil
		}
		switch elem.Kind() {
		case reflect.Slice, reflect.Map, reflect.Array, reflect.Struct, reflect.Interface:
			return fmt.Errorf("pointer %s must refer to a scalar or text type", t)
		}
		return nil
	}
	if seen[t] {
		return nil
	}
	seen[t] = true
	if isTextForm(t) {
		return nil
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return checkENVShape(t.Elem(), true, seen)
	case reflect.Map:
		if err := checkENVShape(t.Key(), true, seen); err != nil {
			return err
		}
		return checkENVShape(t.Elem(), true, seen)
	}
	return nil
}

// envTagOptions are what an env tag's comma-separated suffix carries.
type envTagOptions struct {
	isRequired bool
	isNotEmpty bool
	isSecret   bool
}

// parseEnvTagOptions reads that suffix. An option the tag does not define is an
// error: an unrecognised one would otherwise be ignored, so a misspelled
// "require" would leave the field optional and say nothing.
func parseEnvTagOptions(suffix string) (envTagOptions, error) {
	var (
		parsed envTagOptions
		errs   []error
	)

	for rest := suffix; len(rest) != 0; {
		var current string

		current, rest, _ = strings.Cut(rest, ",")

		switch current {
		case "":
		case "secret":
			parsed.isSecret = true
		case "required":
			parsed.isRequired = true
		case "notEmpty":
			parsed.isNotEmpty = true
		default:
			errs = append(errs, fmt.Errorf(
				"unknown env option %q; the tag takes required, notEmpty and secret",
				current,
			))
		}
	}

	return parsed, errors.Join(errs...)
}

// descriptor carries immutable schema and a factory for fresh defaults.
// Loading and manifest generation use independent instances from that factory.
type descriptor struct {
	instanceName string
	prefix       string
	fields       []fieldSpec
	defaults     func() any
}

// makeDescriptor compiles T's schema and binds its defaults factory.
// Defaults are not evaluated until the factory is called.
func makeDescriptor[T any](name string, opts []ConfigOption) (descriptor, error) {
	set, fields, err := prepareConfig[T](name, opts)
	if err != nil {
		return descriptor{instanceName: set.name, prefix: set.prefix}, err
	}

	return descriptor{
		instanceName: set.name,
		prefix:       set.prefix,
		fields:       fields,
		defaults:     makeDefaults[T],
	}, nil
}

var secretValueType = reflect.TypeFor[SensitiveValue]()

// SensitiveValue marks a value that must not be disclosed by configuration tooling.
// The marker is inspected by type and is never called.
type SensitiveValue interface{ IsSensitive() }

func isSecretType(t reflect.Type) bool { return isSensitiveType(t, make(map[reflect.Type]bool)) }

func isSensitiveType(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	if t.Implements(secretValueType) || reflect.PointerTo(t).Implements(secretValueType) {
		return true
	}

	if isTextForm(t) {
		return false
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return isSensitiveType(t.Elem(), seen)
	case reflect.Map:
		return isSensitiveType(t.Key(), seen) || isSensitiveType(t.Elem(), seen)
	}

	return false
}

package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

type fieldSpec struct {
	Name, Type           string
	format               string
	Description          string
	IsRequired, IsSecret bool
	IsNotEmpty           bool
	field                string
	index                []int
	render               renderer
	parse                parser
}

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

	fields, err := compileSchema(reflect.TypeFor[T](), settings.prefix, settings.isSharedEnabled)
	if err != nil {
		return settings, fields, wrapConfigError(settings.name, err)
	}

	return settings, fields, nil
}

func compileSchema(root reflect.Type, prefix string, isSharedEnabled bool) ([]fieldSpec, error) {
	compiler := schemaCompiler{instancePrefix: prefix, isSharedEnabled: isSharedEnabled}
	compiler.walk(root, "", "", nil, false)
	compiler.errs = append(compiler.errs, checkCollisions(compiler.fields)...)
	return compiler.fields, errors.Join(compiler.errs...)
}

type schemaCompiler struct {
	instancePrefix  string
	isSharedEnabled bool
	fields          []fieldSpec
	errs            []error
}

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
					"variable %q is claimed by both %s and %s; give the fields distinct keys",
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

func (c *schemaCompiler) walk(t reflect.Type, prefix, path string, parent []int, isSharedByParent bool) {
	for field := range t.Fields() {
		fieldPath := path + field.Name
		if key, err := c.addField(field, prefix, fieldPath, parent, isSharedByParent); err != nil {
			c.errs = append(c.errs, makeConfigError(ErrorDeclaration, key, fieldPath, fmt.Errorf("field %s: %w", fieldPath, err)))
		}
	}
}

func (c *schemaCompiler) addField(f reflect.StructField, prefix, path string, parent []int, isSharedByParent bool) (string, error) {
	tag, isDeclared := f.Tag.Lookup("env")
	doc, isDocDeclared := f.Tag.Lookup("envDoc")
	if !f.IsExported() {
		if isDeclared || isDocDeclared {
			return "", errors.New("ENV declaration on an unexported field")
		}
		return "", nil
	}
	index := append(slices.Clip(parent), f.Index...)
	isNested := f.Type.Kind() == reflect.Struct && !isTextForm(f.Type)
	if !isDeclared {
		if isDocDeclared {
			return "", errors.New("envDoc requires a named leaf")
		}
		if isNested {
			c.walk(f.Type, prefix, path+".", index, isSharedByParent)
		} else if isNestedConfig(f.Type) {
			return "", fmt.Errorf("config through %s must nest by value", f.Type.Kind())
		}
		return "", nil
	}
	if tag == "-" {
		if isDocDeclared {
			return "", errors.New("envDoc requires a named leaf")
		}
		return "", nil
	}
	parts := strings.Split(tag, ",")
	name := parts[0]
	if fragment, ok := strings.CutPrefix(name, "prefix="); ok {
		if !isValidEnvFragment(fragment) || !strings.HasSuffix(fragment, "_") {
			return "", fmt.Errorf("invalid nested prefix %q", fragment)
		}
		if !isNested || isDocDeclared {
			return "", fmt.Errorf("%q requires a nested struct by value without envDoc", tag)
		}
		if len(parts) > 2 || (len(parts) == 2 && parts[1] != "shared") {
			return "", fmt.Errorf("invalid flags in %q", tag)
		}
		c.walk(f.Type, prefix+fragment, path+".", index, isSharedByParent || len(parts) == 2)
		return "", nil
	}
	if !isValidEnvFragment(name) {
		return "", fmt.Errorf("invalid ENV name fragment %q", name)
	}
	flags := parts[1:]
	spec := fieldSpec{Name: prefix + name, Type: f.Type.String(), Description: doc, field: path, index: index}
	isShared := c.isSharedEnabled && (isSharedByParent || slices.Contains(flags, "shared"))
	if !isShared {
		spec.Name = c.instancePrefix + spec.Name
	}
	return spec.Name, c.addLeaf(f, spec, flags)
}

func (c *schemaCompiler) addLeaf(f reflect.StructField, spec fieldSpec, flags []string) error {
	if spec.Name[0] >= '0' && spec.Name[0] <= '9' {
		return fmt.Errorf("invalid final ENV key %q", spec.Name)
	}
	err := spec.applyFlags(flags)
	spec.IsSecret = slices.Contains(flags, "secret") || isSecretType(f.Type)
	if err == nil {
		var codec fieldCodec
		codec, err = makeFieldCodec(f)
		spec.parse, spec.render, spec.format = codec.parse, codec.render, codec.format
	}
	if err == nil || spec.IsSecret {
		c.fields = append(c.fields, spec)
	}
	return err
}

func (spec *fieldSpec) applyFlags(flags []string) error {
	isSharedFlagSet := false
	for _, flag := range flags {
		var target *bool
		switch flag {
		case "secret":
			target = &spec.IsSecret
		case "required":
			target = &spec.IsRequired
		case "nonempty":
			target = &spec.IsNotEmpty
		case "shared":
			target = &isSharedFlagSet
		default:
			return fmt.Errorf("unknown env option %q", flag)
		}
		if *target {
			return fmt.Errorf("repeated env option %q", flag)
		}
		*target = true
	}
	if spec.IsRequired && spec.IsNotEmpty {
		return errors.New("required and nonempty cannot be combined")
	}
	return nil
}

func isEnvFragmentChar(r rune) bool {
	return r == '_' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func isValidEnvFragment(s string) bool {
	for _, r := range s {
		if !isEnvFragmentChar(r) {
			return false
		}
	}
	return len(s) > 0
}

func isNestedConfig(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return isTypeVariableDeclared(t, make(map[reflect.Type]bool))
	default:
		return false
	}
}

func isTypeVariableDeclared(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] || isTextForm(t) {
		return false
	}

	seen[t] = true

	switch t.Kind() {
	case reflect.Map:
		return isTypeVariableDeclared(t.Key(), seen) || isTypeVariableDeclared(t.Elem(), seen)
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return isTypeVariableDeclared(t.Elem(), seen)
	case reflect.Struct:
		for field := range t.Fields() {
			if len(field.PkgPath) != 0 {
				continue
			}

			tag, isDeclared := field.Tag.Lookup("env")
			_, isDocDeclared := field.Tag.Lookup("envDoc")
			if tag == "-" && !isDocDeclared {
				continue
			}

			if isDeclared || isDocDeclared || isTypeVariableDeclared(field.Type, seen) {
				return true
			}
		}
	}

	return false
}

type descriptor struct {
	goType       string
	instanceName string
	prefix       string
	fields       []fieldSpec
	defaults     func() any
}

func makeDescriptor[T any](name string, opts []ConfigOption) (descriptor, error) {
	set, fields, err := prepareConfig[T](name, opts)
	d := descriptor{
		goType:       displayType(reflect.TypeFor[T]()),
		instanceName: set.name,
		prefix:       set.prefix,
		fields:       fields,
	}
	if err == nil {
		d.defaults = makeDefaults[T]
	}
	return d, err
}

var secretValueType = reflect.TypeFor[SensitiveValue]()

// SensitiveValue marks a value that must not be disclosed by configuration tooling.
// The marker is inspected by type and is never called. Applications can use
// secret.Secret from github.com/uchaloop/secret/v2 or implement the marker on their own types.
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

	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return isSensitiveType(t.Elem(), seen)
	case reflect.Map:
		return isSensitiveType(t.Key(), seen) || isSensitiveType(t.Elem(), seen)
	}

	return false
}

func displayType(t reflect.Type) string {
	if t.Name() != "" && t.PkgPath() != "" {
		return t.PkgPath() + "." + t.Name()
	}
	return t.String()
}

func appendRegistrationErrors(errs []error, registrations []*registration, report *LoadReport) []error {
	for _, registration := range registrations {
		if registration.err != nil {
			errs = append(errs, registration.err)
		}
	}
	if err := checkIdentityConflicts(registrations, report); err != nil {
		errs = append(errs, err)
	}
	return errs
}

func checkIdentityConflicts(regs []*registration, report *LoadReport) error {
	type identity struct {
		typ  reflect.Type
		name string
	}
	seen := make(map[identity]int)
	var errs []error
	for i, r := range regs {
		key := identity{r.rootType, r.instanceName}
		if first, exists := seen[key]; exists {
			if report != nil {
				report.Configs[first].Status = ConfigFailed
				report.Configs[i].Status = ConfigFailed
			}
			errs = append(errs, &ConfigError{GoType: r.goType, InstanceName: r.instanceName, Kind: ErrorConflict, err: fmt.Errorf("registration %s %q occurs more than once", r.goType, r.instanceName)})
		} else {
			seen[key] = i
		}
	}
	return errors.Join(errs...)
}

func snapshotRegistrations(regs []*registration) []*registration {
	secrets := make(map[string]bool)
	for _, r := range regs {
		for _, f := range r.fields {
			if f.IsSecret {
				secrets[f.Name] = true
			}
		}
	}
	snapshot := make([]*registration, len(regs))
	for i, r := range regs {
		clone := *r
		clone.fields = slices.Clone(r.fields)
		for j := range clone.fields {
			clone.fields[j].IsSecret = secrets[clone.fields[j].Name]
		}
		snapshot[i] = &clone
	}
	return snapshot
}

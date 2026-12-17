package confmaker

import (
	"errors"
	"fmt"
	"strings"
)

// ErrorKind identifies the stage or condition that produced a ConfigError.
// The zero value does not identify a category.
type ErrorKind string

const (
	// ErrorDeclaration identifies invalid config types, tags, names or options.
	ErrorDeclaration ErrorKind = "declaration"
	// ErrorConflict identifies a repeated (Go type, registration name) pair in a
	// loader or fields that resolve to the same ENV key within one registration.
	ErrorConflict ErrorKind = "conflict"
	// ErrorRequired identifies an absent required variable.
	ErrorRequired ErrorKind = "required"
	// ErrorEmpty identifies an empty variable declared nonempty.
	ErrorEmpty ErrorKind = "empty"
	// ErrorParse identifies a value that could not be parsed.
	ErrorParse ErrorKind = "parse"
	// ErrorValidation identifies an error returned by Validate.
	ErrorValidation ErrorKind = "validation"
	// ErrorDefaultRender identifies a default that could not be rendered.
	ErrorDefaultRender ErrorKind = "default_render"
)

type configError struct {
	name string
	err  error
}

// ConfigError describes one configuration problem. Context fields are empty
// when unavailable; conflicts involving multiple instances have no single owner.
// No field holds an ENV value. Error messages and causes for ordinary fields
// and user validation may contain values; secret parse causes are discarded.
// Use errors.AsType[*ConfigError] for the first problem or ConfigErrors for all problems.
type ConfigError struct {
	GoType       string
	Kind         ErrorKind
	InstanceName string
	VariableName string
	FieldPath    string
	err          error
}

type scalarParseError struct {
	message string
	cause   error
}

func makeConfigError(kind ErrorKind, variableName, fieldPath string, err error) *ConfigError {
	return &ConfigError{
		Kind:         kind,
		VariableName: variableName,
		FieldPath:    fieldPath,
		err:          err,
	}
}

func makeScalarParseErrorf(cause error, format string, args ...any) *scalarParseError {
	return &scalarParseError{message: fmt.Sprintf(format, args...), cause: cause}
}

func describeParseError(field fieldSpec, err error) error {
	if field.IsSecret {
		return makeConfigError(
			ErrorParse,
			field.Name,
			field.field,
			fmt.Errorf("variable %q holds a value that is not valid for %s", field.Name, field.Type),
		)
	}

	return makeConfigError(ErrorParse, field.Name, field.field, fmt.Errorf("variable %q: %w", field.Name, err))
}

func wrapConfigError(name string, err error) error {
	return configError{name: name, err: attachConfigInstance(name, err)}
}

func (e configError) Error() string {
	lines := strings.Split(e.err.Error(), "\n")
	for i, line := range lines {
		lines[i] = fmt.Sprintf("config %q: %s", e.name, line)
	}

	return strings.Join(lines, "\n")
}

func (e configError) Unwrap() error { return e.err }

// Error returns the problem's message. The surrounding load error adds the
// instance label when applicable.
func (e *ConfigError) Error() string {
	if e.err == nil {
		return string(e.Kind)
	}

	return e.err.Error()
}

// Unwrap preserves the original cause, except for secret parse errors, whose
// unsafe cause is replaced with a value-free message.
func (e *ConfigError) Unwrap() error { return e.err }

func (e *scalarParseError) Error() string { return e.message }

func (e *scalarParseError) Unwrap() error { return e.cause }

// ConfigErrors returns all structured configuration problems in err, including
// wrapped and joined errors. It returns nil if none are present. Validation
// errors remain one problem even when Validate returns joined errors.
// Results preserve error order and repeated occurrences. Treat the returned
// pointers as read-only; they refer to the original errors.
func ConfigErrors(err error) []*ConfigError {
	var (
		result []*ConfigError
		visit  func(error)
	)

	visit = func(err error) {
		if err == nil {
			return
		}

		if problem, isOK := err.(*ConfigError); isOK {
			if problem != nil {
				result = append(result, problem)
			}

			return
		}

		switch wrapped := err.(type) {
		case interface{ Unwrap() []error }:
			for _, child := range wrapped.Unwrap() {
				visit(child)
			}
		case interface{ Unwrap() error }:
			visit(wrapped.Unwrap())
		}
	}

	visit(err)

	return result
}

func attachConfigInstance(name string, err error) error {
	switch problem := err.(type) {
	case *ConfigError:
		cloned := *problem
		cloned.InstanceName = name

		return &cloned
	case interface{ Unwrap() []error }:
		children := problem.Unwrap()
		copies := make([]error, len(children))
		for i, child := range children {
			copies[i] = attachConfigInstance(name, child)
		}

		return errors.Join(copies...)
	default:
		return err
	}
}

func attributeType(goType string, err error) error {
	switch e := err.(type) {
	case configError:
		e.err = attributeType(goType, e.err)

		return e
	case *ConfigError:
		cloned := *e
		cloned.GoType = goType

		return &cloned
	case interface{ Unwrap() []error }:
		var children []error

		for _, child := range e.Unwrap() {
			children = append(children, attributeType(goType, child))
		}

		return errors.Join(children...)
	default:
		return err
	}
}

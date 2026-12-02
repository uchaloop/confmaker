package confmaker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"strings"
)

// applyAndValidate applies the environment over the defaults already in cfg and
// validates the result. Validate runs only when every variable parsed: a
// half-filled config would report problems that are not there.
func applyAndValidate[T any](cfg *T, fields []fieldSpec, name string, env environment, report *ConfigReport, onPanic func(error)) error {
	return applyAndValidateContext(
		context.Background(),
		cfg,
		fields,
		name,
		env,
		report,
		onPanic,
	)
}

func applyAndValidateContext[T any](ctx context.Context, cfg *T, fields []fieldSpec, name string, env environment, report *ConfigReport, onPanic func(error)) error {
	if err := applyEnvironment(
		reflect.ValueOf(cfg).Elem(),
		fields,
		env,
		report,
		onPanic,
	); err != nil {
		return wrapConfigError(name, err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	// Check cfg (a *T), not *cfg: *T's method set includes both value- and
	// pointer-receiver Validate methods, so a library that declares Validate on a
	// pointer receiver is still validated.
	if v, isOK := any(cfg).(interface{ Validate() error }); isOK {
		if err := v.Validate(); err != nil {
			return wrapConfigError(name, makeConfigError(
				ErrorValidation,
				"",
				"",
				err,
			))
		}
	}

	return nil
}

// applyEnvironment reads environment variables into fields at their compiled paths.
// A variable that is not set
// leaves its field untouched - that is what preserves the values SetDefaults
// established - and every problem is reported together.
func applyEnvironment(root reflect.Value, fieldSpecs []fieldSpec, env environment, report *ConfigReport, onPanic func(error)) error {
	var errs []error
	isFinished := false
	defer func() {
		if !isFinished && onPanic != nil {
			onPanic(errors.Join(errs...))
		}
	}()

	for i, b := range fieldSpecs {
		raw, isSet := env[b.Name]
		var variable *VariableReport
		if report != nil {
			variable = &report.Variables[i]
			variable.Status = VariableNotProcessed
			switch {
			case isSet:
				variable.Source = SourceEnv
			case b.IsRequired:
				variable.Source = SourceMissing
			case root.FieldByIndex(b.index).IsZero():
				variable.Source = SourceZero
			default:
				variable.Source = SourceDefault
			}
		}

		switch {
		case !isSet && b.IsRequired:
			if variable != nil {
				variable.Status = VariableFailed
			}
			errs = append(errs, makeConfigError(
				ErrorRequired,
				b.Name,
				b.field,
				fmt.Errorf("required variable %q is not set", b.Name),
			))

			continue
		case !isSet:
			if variable != nil {
				variable.Status = VariableSucceeded
			}
			continue
		case b.IsNotEmpty && len(raw) == 0:
			if variable != nil {
				variable.Status = VariableFailed
			}
			errs = append(errs, makeConfigError(
				ErrorEmpty,
				b.Name,
				b.field,
				fmt.Errorf("variable %q is set but empty", b.Name),
			))

			continue
		}

		if variable != nil {
			variable.Status = VariableInterrupted
		}
		if err := b.parse(root.FieldByIndex(b.index), raw); err != nil {
			if variable != nil {
				variable.Status = VariableFailed
			}

			errs = append(errs, describeParseError(b, err))

			continue
		}

		if variable != nil {
			variable.Status = VariableSucceeded
		}
	}

	isFinished = true
	return errors.Join(errs...)
}

// environment is the set of variables one load reads. It is taken once, at the
// start of Load, and shared by loading and the unknown-variable check,
// so both see the same values whatever changes the process environment
// meanwhile. It is never modified after it is taken.
type environment map[string]string

// osEnvironment copies the process environment. An entry without a name - the
// per-drive "=C:" entries Windows keeps - is not a variable a config can read.
func osEnvironment() environment {
	entries := os.Environ()

	env := make(environment, len(entries))
	for _, entry := range entries {
		name, value, _ := strings.Cut(entry, "=")
		if len(name) != 0 {
			env[name] = value
		}
	}

	return env
}

// WithEnv makes a load read vars instead of the process environment.
//
//   - vars is the complete environment: nothing is added from the process.
//   - nil is an empty environment, not the process environment.
//   - The map is copied when WithEnv is called; later changes to it are not seen.
//   - WithEnv may be given once per load; a second one is reported by
//     [Loader.Load].
//
// Without WithEnv, a load takes a snapshot of the process environment when it
// starts.
func WithEnv(vars map[string]string) LoaderOption {
	env := make(environment, len(vars))
	maps.Copy(env, vars)

	return envOption(func(s *envSettings) {
		s.isBuiltinOptionSet = true
		s.isEnvRepeated = s.env != nil
		s.env = env
	})
}

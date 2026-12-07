package confmaker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
)

func applyAndValidateContext[T any](ctx context.Context, cfg *T, fields []fieldSpec, name string, env environment, report *ConfigReport, onPanic func(error)) error {
	if err := applyEnvironment(
		ctx,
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

func applyEnvironment(ctx context.Context, root reflect.Value, fieldSpecs []fieldSpec, env environment, report *ConfigReport, onPanic func(error)) error {
	var errs []error
	isFinished := false
	defer func() {
		if !isFinished && onPanic != nil {
			onPanic(errors.Join(errs...))
		}
	}()

	for i, field := range fieldSpecs {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		raw, isSet := env[field.Name]
		var variable *VariableReport
		if report != nil {
			variable = &report.Variables[i]
			variable.Status = VariableNotProcessed
			switch {
			case isSet:
				variable.Source = SourceEnv
			case field.IsRequired || field.IsNotEmpty:
				variable.Source = SourceMissing
			case root.FieldByIndex(field.index).IsZero():
				variable.Source = SourceZero
			default:
				variable.Source = SourceDefault
			}
		}

		switch {
		case !isSet && (field.IsRequired || field.IsNotEmpty):
			if variable != nil {
				variable.Status = VariableFailed
			}
			errs = append(errs, makeConfigError(
				ErrorRequired,
				field.Name,
				field.field,
				fmt.Errorf("required variable %q is not set", field.Name),
			))

			continue
		case !isSet:
			if variable != nil {
				variable.Status = VariableSucceeded
			}
			continue
		case field.IsNotEmpty && len(raw) == 0:
			if variable != nil {
				variable.Status = VariableFailed
			}
			errs = append(errs, makeConfigError(
				ErrorEmpty,
				field.Name,
				field.field,
				fmt.Errorf("variable %q is set but empty", field.Name),
			))

			continue
		}

		if variable != nil {
			variable.Status = VariableInterrupted
		}
		if err := field.parse(root.FieldByIndex(field.index), raw); err != nil {
			if variable != nil {
				variable.Status = VariableFailed
			}

			errs = append(errs, describeParseError(field, err))

			continue
		}

		if variable != nil {
			variable.Status = VariableSucceeded
		}
	}

	isFinished = true
	return errors.Join(errs...)
}

type environment map[string]string

func osEnvironment(regs []*registration) environment {
	env := make(environment)
	seen := make(map[string]bool)
	for _, r := range regs {
		for _, field := range r.fields {
			if seen[field.Name] {
				continue
			}
			seen[field.Name] = true
			if value, ok := os.LookupEnv(field.Name); ok {
				env[field.Name] = value
			}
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
// Without WithEnv, the loader looks up only the declared keys in the process
// environment after checking the schema and before calling SetDefaults.
func WithEnv(vars map[string]string) LoaderOption {
	env := make(environment, len(vars))
	maps.Copy(env, vars)

	return envOption(func(s *envSettings) {
		s.isEnvRepeated = s.env != nil
		s.env = env
	})
}

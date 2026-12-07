package confmaker

import (
	"errors"
	"reflect"
)

// DefaultState describes evaluation without claiming an explicit default exists.
type DefaultState string

const (
	DefaultNotEvaluated DefaultState = "not_evaluated"
	DefaultZero         DefaultState = "zero"
	DefaultRendered     DefaultState = "rendered"
	DefaultRedacted     DefaultState = "redacted"
	DefaultUnrenderable DefaultState = "unrenderable"
)

// DefaultInfo holds ENV text only when State is DefaultRendered.
type DefaultInfo struct {
	State DefaultState
	Text  string
}

// Variable describes a field using the same schema that loads it.
type Variable struct {
	Name, FieldPath, Description, Type string
	Required, NotEmpty, Secret         bool
	Format                             string
	Default                            DefaultInfo
}

// ConfigManifest describes one registration without loaded values.
type ConfigManifest struct {
	GoType, InstanceName string
	// ShortGoType is the package-qualified Go spelling used in Markdown headings.
	ShortGoType string `json:"-"`
	Variables   []Variable
}

// ManifestResult is an independent description with optional default-render problems.
type ManifestResult struct {
	Configs  []ConfigManifest
	Problems []ManifestProblem
}

// ManifestProblem deliberately excludes error messages and causes.
type ManifestProblem struct {
	Kind                                          ErrorKind
	GoType, InstanceName, VariableName, FieldPath string
}

// DescribeOption configures the single-configuration Manifest operation.
type DescribeOption interface{ describeOption() }

// ManifestOption configures optional manifest evaluation, never loading.
type ManifestOption interface {
	DescribeOption
	applyManifest(*manifestSettings)
}

type manifestSettings struct{ isDefaultsIncluded bool }

type manifestOption func(*manifestSettings)

func (manifestOption) describeOption() {}

func (o manifestOption) applyManifest(s *manifestSettings) { o(s) }

// IncludeDefaults evaluates root defaults once per configuration on fresh instances
// and renders nonzero values. Sensitive fields remain redacted and are never
// marshaled. User panics propagate without changing the loader's load state.
func IncludeDefaults() ManifestOption {
	return manifestOption(func(s *manifestSettings) { s.isDefaultsIncluded = true })
}

// Manifest describes a snapshot of the registrations and their effective sensitivity.
// Without IncludeDefaults it reads no ENV and runs no user methods.
// Variables follow declaration order. Returned slices are independent snapshots.
// Schema errors return no result; render problems stay in the result with a nil
// error. Loaded values are never used. Concurrent calls with IncludeDefaults
// require user defaults and marshalers to support concurrent invocation.
func (l *Loader) Manifest(opts ...ManifestOption) (ManifestResult, error) {
	var settings manifestSettings
	for _, o := range opts {
		if o == nil {
			return ManifestResult{}, makeConfigError(
				ErrorDeclaration,
				"",
				"",
				errors.New("nil manifest option"),
			)
		}
		o.applyManifest(&settings)
	}
	l.mu.Lock()
	regs := snapshotRegistrations(l.registrations)
	l.mu.Unlock()
	sortRegistrations(regs)
	errs := appendRegistrationErrors(nil, regs, nil)
	if err := errors.Join(errs...); err != nil {
		return ManifestResult{}, err
	}

	result := ManifestResult{Configs: make([]ConfigManifest, 0, len(regs))}
	for _, r := range regs {
		d := r.descriptor
		config := ConfigManifest{
			InstanceName: d.instanceName,
			GoType:       d.goType,
			ShortGoType:  r.rootType.String(),
			Variables:    make([]Variable, 0, len(d.fields)),
		}
		for _, f := range d.fields {
			state := DefaultNotEvaluated
			if f.IsSecret {
				state = DefaultRedacted
			}
			config.Variables = append(config.Variables, Variable{
				Name:        f.Name,
				FieldPath:   f.field,
				Description: f.Description,
				Type:        f.Type,
				Required:    f.IsRequired,
				NotEmpty:    f.IsNotEmpty,
				Secret:      f.IsSecret,
				Format:      f.format,
				Default:     DefaultInfo{State: state},
			})
		}

		if settings.isDefaultsIncluded {
			result.Problems = append(result.Problems, evaluateDefaults(d, config.Variables)...)
		}
		result.Configs = append(result.Configs, config)
	}

	return result, nil
}

// Manifest describes one configuration with the same result model as Loader.Manifest.
// Options may include ConfigOption values such as WithPrefix and ManifestOption
// values such as IncludeDefaults. It resolves final ENV keys during registration
// but does not load the configuration or evaluate defaults unless requested.
func Manifest[T any](name string, opts ...DescribeOption) (ManifestResult, error) {
	var configs []ConfigOption
	var manifests []ManifestOption
	for _, o := range opts {
		switch o := o.(type) {
		case ConfigOption:
			configs = append(configs, o)
		case ManifestOption:
			manifests = append(manifests, o)
		default:
			return ManifestResult{}, makeConfigError(
				ErrorDeclaration,
				"",
				"",
				errors.New("nil description option"),
			)
		}
	}

	l := MakeLoader()
	l.Register[T](name, configs...)
	return l.Manifest(manifests...)
}

func evaluateDefaults(d descriptor, variables []Variable) []ManifestProblem {
	root := reflect.ValueOf(d.defaults()).Elem()
	var problems []ManifestProblem
	for i, f := range d.fields {
		if f.IsSecret {
			continue
		}
		target := root.FieldByIndex(f.index)
		if target.IsZero() {
			variables[i].Default = DefaultInfo{State: DefaultZero}
			continue
		}
		text, err := f.render(target)
		if err != nil {
			variables[i].Default = DefaultInfo{State: DefaultUnrenderable}
			problems = append(problems, ManifestProblem{
				Kind:         ErrorDefaultRender,
				GoType:       d.goType,
				InstanceName: d.instanceName,
				VariableName: f.Name,
				FieldPath:    f.field,
			})
		} else {
			variables[i].Default = DefaultInfo{State: DefaultRendered, Text: text}
		}
	}
	return problems
}

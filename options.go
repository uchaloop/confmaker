package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

func checkName(name string) error {
	if len(name) == 0 {
		return nil
	}

	for _, r := range name {
		isValid := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.'
		if !isValid {
			return fmt.Errorf(
				"instance name %q may hold only lowercase letters, digits, and _ - . (found %q)",
				name, r,
			)
		}
	}

	if strings.ContainsAny(name[:1]+name[len(name)-1:], "_-.") {
		return fmt.Errorf("instance name %q may not start or end with a separator", name)
	}

	return nil
}

func checkPrefix(prefix string) error {
	if len(prefix) == 0 {
		return nil
	}

	for _, r := range prefix {
		if !isEnvFragmentChar(r) {
			return fmt.Errorf(
				"environment prefix %q may hold only upper-case letters, digits, and _ (found %q)",
				prefix, r,
			)
		}
	}

	if !strings.HasSuffix(prefix, "_") {
		return fmt.Errorf("environment prefix %q must end with _, which separates it from the field's own name", prefix)
	}

	return nil
}

func defaultPrefix(name string) string {
	if name == "" {
		return ""
	}
	prefix := make([]byte, len(name)+1)

	for i := range len(name) {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z':
			prefix[i] = c - ('a' - 'A')
		case c == '-' || c == '.':
			prefix[i] = '_'
		default:
			prefix[i] = c
		}
	}

	prefix[len(name)] = '_'

	return string(prefix)
}

// LoadOption is an option [Load] takes: every [ConfigOption] and every
// [LoaderOption].
type LoadOption interface {
	loadOption()
}

// ConfigOption configures one registration with [WithPrefix] or [WithSharedFields]. [Loader.Register],
// [Manifest] and [Load] take it.
type ConfigOption interface {
	DescribeOption
	LoadOption
	applyConfig(*configSettings)
}

// LoaderOption configures a whole load: [WithEnv],
// [WithDiagnostics] and [WithDiagnosticHandler].
// [MakeLoader] and [Load] take it.
type LoaderOption interface {
	LoadOption
	applyEnv(*envSettings)
}

type configSettings struct {
	name, prefix    string
	isPrefixSet     bool
	isSharedEnabled bool
}

type envSettings struct {
	env                  environment
	isEnvRepeated        bool
	isDiagnosticsEnabled bool
	diagnosticHandler    func(LoadReport)
	diagnosticErr        error
}

type configOption func(*configSettings)

func (o configOption) applyConfig(s *configSettings) { o(s) }

func (configOption) describeOption() {}

func (configOption) loadOption() {}

type envOption func(*envSettings)

func (o envOption) applyEnv(s *envSettings) { o(s) }

func (envOption) loadOption() {}

// WithPrefix overrides the environment prefix without changing the instance
// name. An empty prefix disables the instance prefix. A nonempty prefix uses
// uppercase ASCII letters, digits and underscores and ends in an underscore.
func WithPrefix(prefix string) ConfigOption {
	return configOption(func(s *configSettings) {
		s.prefix, s.isPrefixSet = prefix, true
	})
}

// WithSharedFields omits the instance prefix for leaves marked shared and for
// all leaves under a nested prefix marked shared. Nested prefixes still apply.
func WithSharedFields() ConfigOption {
	return configOption(func(s *configSettings) { s.isSharedEnabled = true })
}

func resolveSettings[T any](name string, opts []ConfigOption) (configSettings, error) {
	set := configSettings{name: name}
	for _, opt := range opts {
		if opt == nil {
			return set, errors.New("a config option must not be nil")
		}

		opt.applyConfig(&set)
	}

	if reflect.TypeFor[T]().Kind() != reflect.Struct {
		return set, fmt.Errorf("a config must be a struct, got %s", reflect.TypeFor[T]())
	}

	if err := checkName(set.name); err != nil {
		return set, err
	}

	if !set.isPrefixSet {
		set.prefix = defaultPrefix(set.name)
	}

	if err := checkPrefix(set.prefix); err != nil {
		return set, err
	}

	return set, nil
}

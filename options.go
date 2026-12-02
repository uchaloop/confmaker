package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// checkName validates the instance name.
func checkName(name string) error {
	if len(name) == 0 {
		return errors.New("an instance name is required")
	}

	for _, r := range name {
		valid := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.'
		if !valid {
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

// checkPrefix validates an explicit ENV prefix.
func checkPrefix(prefix string) error {
	if len(prefix) == 0 {
		return errors.New("an environment prefix is required; every variable an application reads is prefixed")
	}

	for _, r := range prefix {
		if valid := (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'; !valid {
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

// defaultPrefix uppercases the name and replaces separators with underscores.
func defaultPrefix(name string) string {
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

// ConfigOption configures one built-in-engine config with [WithPrefix]. [Loader.Register],
// [Manifest] and [Load] take it.
type ConfigOption interface {
	DescribeOption
	LoadOption
	applyConfig(*configSettings)
}

// LoaderOption configures a whole load: [WithEngine], [WithEnv], [AllowUnknown],
// [WithDiagnostics] and [WithDiagnosticHandler].
// [MakeLoader] and [Load] take it.
type LoaderOption interface {
	LoadOption
	applyEnv(*envSettings)
}

// configSettings holds the resolved options of one config.
type configSettings struct {
	name, prefix string
	isPrefixSet  bool
}

// envSettings holds the resolved options of a load.
type envSettings struct {
	engine               Engine
	isEngineSet          bool
	engineErr            error
	isBuiltinOptionSet   bool
	allowed              []string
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
// name. It must be non-empty, contain only upper-case letters, digits or
// underscores, and end with
// an underscore, for example "REPLICA_POSTGRES_".
func WithPrefix(prefix string) ConfigOption {
	return configOption(func(s *configSettings) {
		s.prefix, s.isPrefixSet = prefix, true
	})
}

// AllowUnknown exempts variables starting with the given prefixes from the check
// for unknown variables, for an environment shared with other programs. The
// prefixes are copied. An empty prefix is ignored: it would match every variable
// and turn the check off.
func AllowUnknown(prefixes ...string) LoaderOption {
	// Copied here, like WithEnv's map: changing the caller's slice afterwards
	// does not change what the option allows.
	allowed := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		if len(prefix) != 0 {
			allowed = append(allowed, prefix)
		}
	}

	return envOption(func(s *envSettings) {
		s.isBuiltinOptionSet = true
		s.allowed = append(s.allowed, allowed...)
	})
}

// resolveSettings validates the explicit name and options of one config and
// derives its prefix when none is supplied.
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

	// Explicit named overrides do not evaluate the type's default prefix.
	var typePrefix string
	if !set.isPrefixSet || len(set.name) == 0 {
		if source, isOK := any(new(T)).(interface{ EnvPrefix() string }); isOK {
			typePrefix = source.EnvPrefix()
			if err := checkPrefix(typePrefix); err != nil {
				return set, err
			}
		}
	}

	if len(set.name) == 0 && len(typePrefix) != 0 {
		set.name = strings.ToLower(strings.TrimSuffix(typePrefix, "_"))
	}

	if err := checkName(set.name); err != nil {
		return set, err
	}

	if !set.isPrefixSet {
		set.prefix = defaultPrefix(set.name)
		if len(typePrefix) != 0 && set.prefix != typePrefix {
			set.prefix += typePrefix
		}
	}

	if err := checkPrefix(set.prefix); err != nil {
		return set, err
	}

	return set, nil
}

package confmaker

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	secret "github.com/uchaloop/confmaker/v2/internal/testsecret"
)

// TestBindRejectsACollision covers the mistake the rule exists for: a second
// nested struct of the same type without an envPrefix of its own. Both fields
// would read one variable, and the manifest would list its name twice.
func TestBindRejectsACollision(t *testing.T) {
	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	err := bindError[struct {
		Primary pool `envPrefix:"PRIMARY_"`
		Replica pool
		Spare   pool
	}](t)
	if !strings.Contains(err.Error(), "CONFXAPP_MAX_CONNS") {
		t.Fatalf("the error does not name the variable: %v", err)
	}

	if !strings.Contains(err.Error(), "Replica.MaxConns") || !strings.Contains(err.Error(), "Spare.MaxConns") {
		t.Fatalf("the error does not name both declarations: %v", err)
	}
}

func TestBindAllowsTheSameNameUnderDifferentPrefixes(t *testing.T) {
	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	got := names(manifested[struct {
		Primary pool `envPrefix:"PRIMARY_"`
		Replica pool `envPrefix:"REPLICA_"`
	}](t, "confxapp"))
	if len(got) != 2 || got[0] != "CONFXAPP_PRIMARY_MAX_CONNS" || got[1] != "CONFXAPP_REPLICA_MAX_CONNS" {
		t.Fatalf("manifest = %v", got)
	}
}

// TestSecretPublishesNoDefault keeps a mask out of anything a deployment might
// paste back: a rendered secret reads as a value but is not one.
func TestSecretPublishesNoDefault(t *testing.T) {
	variable := manifested[struct {
		Password secret.Secret `env:"PASSWORD"`
	}](t, "confxapp")[0]
	if len(variable.Default.Text) != 0 || (variable.Default.State == DefaultRendered) {
		t.Fatalf("a secret published a default: %+v", variable)
	}

	if !variable.Secret {
		t.Fatal("the field was not reported as a secret")
	}
}

func TestManifestReportsAnInvalidDeclaration(t *testing.T) {
	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	variables, err := singleManifestForTest[struct {
		Shards []pool
	}]("confxapp")
	if err == nil {
		t.Fatal("an invalid declaration produced a manifest instead of an error")
	}

	if len(variables) != 0 {
		t.Fatalf("variables returned alongside the error: %v", names(variables))
	}
}

func TestInstanceNameIsChecked(t *testing.T) {
	t.Parallel()

	rejected := []string{"", "my service", "Service", "_service", "service-", "pg/main"}

	for _, name := range rejected {
		t.Run(name, func(t *testing.T) {
			if _, err := singleManifestForTest[strictConfig](name); err == nil {
				t.Errorf("Manifest accepted %q", name)
			}

			if _, err := Load[strictConfig](name, WithEnv(nil)); err == nil {
				t.Errorf("Load accepted %q", name)
			}
		})
	}

	for _, name := range []string{"service", "read-replica", "daemon_card_publish", "db.main", "pg2"} {
		if err := checkName(name); err != nil {
			t.Errorf("%q rejected: %v", name, err)
		}
	}
}

// TestUnreadableTypeIsRefusedWhenBound is what choosing the parser from the type
// buys: a field that could never be read fails on the first start, whether or
// not anyone happens to set its variable.
func TestUnreadableTypeIsRefusedWhenBound(t *testing.T) {
	type shard struct {
		Host string `env:"HOST"`
	}

	cases := map[string]func(*testing.T) error{
		"a config in a slice": func(t *testing.T) error {
			return bindError[struct {
				Shards []shard `env:"SHARDS"`
			}](t)
		},
		"a complex number": func(t *testing.T) error {
			return bindError[struct {
				Ratio complex128 `env:"RATIO"`
			}](t)
		},
		"a byte slice": func(t *testing.T) error {
			return bindError[struct {
				Data []byte `env:"DATA"`
			}](t)
		},
		"a map keyed by a struct": func(t *testing.T) error {
			return bindError[struct {
				Weights map[shard]int `env:"WEIGHTS"`
			}](t)
		},
	}

	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			// No variable is set: the declaration alone has to fail.
			if err := run(t); !strings.Contains(err.Error(), "field") {
				t.Fatalf("the error does not name the field: %v", err)
			}
		})
	}
}

// TestConfigErrorLabelsEveryLine keeps a multi-problem report readable: a joined
// error renders one problem per line, and a line that scrolls past on its own
// still has to say which config it belongs to.
func TestConfigErrorLabelsEveryLine(t *testing.T) {
	t.Parallel()

	_, err := Load[struct {
		Host string `env:"HOST,required"`
		User string `env:"USER,required"`
	}]("confxservice", WithPrefix("CONFXAPP_"), WithEnv(nil))
	if err == nil {
		t.Fatal("expected both variables to be reported")
	}

	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected one line per problem, got:\n%v", err)
	}

	for _, line := range lines {
		if !strings.HasPrefix(line, `config "confxservice":`) {
			t.Errorf("line is not attributed to its config: %q", line)
		}
	}
}

// TestTwoInstancesMayNotShareAPrefix guards the scan: it accepts a variable any
// instance declares, so two instances on one prefix would hide each other's
// typos. Separators normalise, which is how two distinct names get there.
func TestTwoInstancesMayNotShareAPrefix(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFX_REPLICA_HOST":     "db:5432",
		"CONFX_REPLICA_PASSWORD": "s3cr3t",
	}

	loader := MakeLoader(WithEnv(env))
	loader.Register[strictConfig]("confx-replica")
	loader.Register[strictConfig]("confx_replica")
	err := loader.Load()
	if err == nil {
		t.Fatal("two instances read one prefix and the check said nothing")
	}

	if !strings.Contains(err.Error(), "CONFX_REPLICA_") {
		t.Fatalf("the error does not name the shared prefix: %v", err)
	}
}

// TestDeclarationErrorsNameTheFieldPath keeps a report usable in a config that
// nests the same shape twice: "field MaxConns" names neither of them.
func TestDeclarationErrorsNameTheFieldPath(t *testing.T) {
	t.Run("envDefault", func(t *testing.T) {
		type inner struct {
			MaxConns int `env:"MAX_CONNS" envDefault:"2"`
		}

		if err := bindError[struct {
			Pool inner `envPrefix:"POOL_"`
		}](t); !strings.Contains(err.Error(), "field Pool.MaxConns") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("nested config", func(t *testing.T) {
		type shard struct {
			Host string `env:"HOST"`
		}

		type inner struct {
			Shards []shard
		}

		if err := bindError[struct {
			Cluster inner `envPrefix:"CONFXCLUSTER_"`
		}](t); !strings.Contains(err.Error(), "field Cluster.Shards") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("unreadable type", func(t *testing.T) {
		type inner struct {
			Ratio complex128 `env:"RATIO"`
		}

		if err := bindError[struct {
			Nested inner `envPrefix:"NESTED_"`
		}](t); !strings.Contains(err.Error(), "field Nested.Ratio") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// TestOptionsWithoutAVariableAreRefused covers a tag that carries options and no
// name. It used to read as an untagged field, so a field its author meant to
// configure simply disappeared.
func TestOptionsWithoutAVariableAreRefused(t *testing.T) {
	if err := bindError[struct {
		Host string `env:",required"`
	}](t); !strings.Contains(err.Error(), "names no variable") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAnEmptyEnvTagIsNotConfiguration(t *testing.T) {
	// No options, no name: the same as no tag at all.
	if got := names(manifested[struct {
		Host    string `env:"HOST"`
		Ignored string `env:""`
	}](t, "confxapp")); len(got) != 1 || got[0] != "CONFXAPP_HOST" {
		t.Fatalf("manifest = %v, want only APP_HOST", got)
	}
}

func TestSecretCollectionsAreSensitive(t *testing.T) {
	type config struct {
		Tokens []secret.Secret          `env:"TOKENS"`
		Values map[string]secret.Secret `env:"VALUES"`
	}
	vars := manifested[config](t, "app")
	for _, v := range vars {
		if !v.Secret {
			t.Fatal("collection not sensitive")
		}
	}
	cfg, err := Load[config]("app", WithEnv(map[string]string{"APP_TOKENS": "one,two", "APP_VALUES": "key:three"}))
	if err != nil || len(cfg.Tokens) != 2 || cfg.Values["key"].Reveal() != "three" {
		t.Fatalf("collection load: %v", err)
	}
}

// TestAnEnvPrefixThatExtendsNothingIsRefused covers the two shapes where the tag
// reads as an instruction and is not one. Both used to pass in silence, and the
// second dropped the field from the config entirely.
func TestAnEnvPrefixThatExtendsNothingIsRefused(t *testing.T) {
	t.Run("on a field that names a variable", func(t *testing.T) {
		if err := bindError[struct {
			Host string `env:"HOST" envPrefix:"POOL_"`
		}](t); !strings.Contains(err.Error(), "names a variable and declares envPrefix") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("on a field that is not a struct", func(t *testing.T) {
		if err := bindError[struct {
			Host string `envPrefix:"POOL_"`
			Port int    `env:"PORT"`
		}](t); !strings.Contains(err.Error(), "is not a struct nested by value") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("a pointer is still reported as a pointer", func(t *testing.T) {
		// The more specific diagnosis wins: the problem is the indirection, not
		// the prefix that would have been fine on the struct behind it.
		type pool struct {
			MaxConns int `env:"MAX_CONNS"`
		}

		if err := bindError[struct {
			Pool *pool `envPrefix:"POOL_"`
		}](t); !strings.Contains(err.Error(), "nest by value") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("a struct nested by value still extends the prefix", func(t *testing.T) {
		type pool struct {
			MaxConns int `env:"MAX_CONNS"`
		}

		got := names(manifested[struct {
			Pool pool `envPrefix:"POOL_"`
		}](t, "confxapp"))
		if len(got) != 1 || got[0] != "CONFXAPP_POOL_MAX_CONNS" {
			t.Fatalf("manifest = %v", got)
		}
	})
}

func TestUnknownLoaderOptionIsRefused(t *testing.T) {
	cases := map[string]string{
		"misspelled required": "HOST,requred",
		"wrong case":          "HOST,notempty",
		"retired option":      "HOST,init",
	}

	for name, tag := range cases {
		t.Run(name, func(t *testing.T) {
			// Built by hand: the tag has to be a literal for the compiler.
			var err error

			switch tag {
			case "HOST,requred":
				err = bindError[struct {
					Host string `env:"HOST,requred"`
				}](t)
			case "HOST,notempty":
				err = bindError[struct {
					Host string `env:"HOST,notempty"`
				}](t)
			default:
				err = bindError[struct {
					Host string `env:"HOST,init"`
				}](t)
			}

			if !strings.Contains(err.Error(), "unknown env option") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestSeparatorTagsApplyOnlyWhereValuesAreSplit(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		err  error
		want string
	}{
		"separator on a scalar": {bindError[struct {
			Count int `env:"COUNT" envSeparator:""`
		}](t), "envSeparator applies to a slice or map"},
		"key separator on a slice": {bindError[struct {
			Names []string `env:"NAMES" envKeyValSeparator:"="`
		}](t), "envKeyValSeparator applies to a map"},
		"separator on a text type": {bindError[struct {
			Price money `env:"PRICE" envSeparator:";"`
		}](t), "envSeparator applies to a slice or map"},
		"separator on a pointer to a slice": {bindError[struct {
			Names *[]string `env:"NAMES" envSeparator:";"`
		}](t), "must refer to a scalar"},
		"separator without a variable": {bindError[struct {
			Names []string `envSeparator:";"`
		}](t), "declares a separator but names no variable"},
		"separator with JSON": {bindError[struct {
			Names []string `env:"NAMES" envFormat:"json" envSeparator:";"`
		}](t), "cannot be combined with envSeparator"},
	}

	for name, tc := range cases {
		if !strings.Contains(tc.err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, tc.err, tc.want)
		}
	}

	if _, err := compileSchema(reflect.TypeFor[struct {
		Names  []string          `env:"NAMES" envSeparator:";"`
		Labels map[string]string `env:"LABELS" envSeparator:";" envKeyValSeparator:"="`
		Hidden []string          `env:"-" envSeparator:";"`
	}](), "CONFXAPP_"); err != nil {
		t.Fatalf("separators where values are split were refused: %v", err)
	}
}

func TestVariableNameMustSuitTheEnvironment(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{
		"equals sign": bindError[struct {
			Value string `env:"bad=name"`
		}](t),
		"equals sign in envPrefix": bindError[struct {
			Pool struct {
				Size int `env:"SIZE"`
			} `envPrefix:"POOL="`
		}](t),
	} {
		if !strings.Contains(err.Error(), "which no environment variable can be named") {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A tag cannot hold NUL in source, so the type is built.
	withNUL := reflect.StructOf([]reflect.StructField{{
		Name: "Value", Type: reflect.TypeFor[string](), Tag: reflect.StructTag("env:\"bad\x00name\""),
	}})
	if _, err := compileSchema(withNUL, "CONFXAPP_"); err == nil || !strings.Contains(err.Error(), "which no environment variable can be named") {
		t.Errorf("NUL: %v", err)
	}
}

func TestRequiredOptionIsSpelledRequired(t *testing.T) {
	t.Parallel()

	err := bindError[struct {
		Host string `env:"HOST,require"`
	}](t)
	if !strings.Contains(err.Error(), `unknown env option "require"; the tag takes required, notEmpty and secret`) {
		t.Fatalf("got %v", err)
	}
}

type recursivePointer *recursivePointer

type pointerCycleConfig struct {
	Value recursivePointer `env:"VALUE"`
}

type pointerCycleSliceConfig struct {
	Values []recursivePointer `env:"VALUES"`
}

type pointerCycleMapConfig struct {
	Values map[string]recursivePointer `env:"VALUES"`
}

type nestedRequiredConfig struct {
	Host string `env:"HOST,notEmpty"`
}

func checkPointerDeclaration[T any](t *testing.T) {
	t.Helper()

	variables, err := singleManifestForTest[T]("app")
	problems := ConfigErrors(err)
	if variables != nil || len(problems) == 0 || problems[0].Kind != ErrorDeclaration || problems[0].InstanceName != "app" {
		t.Fatalf("expected declaration error, got %v, %v", variables, err)
	}

	loader := MakeLoader(WithEnv(nil))
	loader.Register[T]("app")
	if err := loader.Load(); len(ConfigErrors(err)) == 0 {
		t.Fatalf("load accepted declaration: %v", err)
	}
}

func TestPointerSchemaRestrictions(t *testing.T) {
	checkPointerDeclaration[pointerCycleConfig](t)
	checkPointerDeclaration[pointerCycleSliceConfig](t)
	checkPointerDeclaration[pointerCycleMapConfig](t)
	checkPointerDeclaration[struct{ DB **nestedRequiredConfig }](t)
	checkPointerDeclaration[struct{ DB []*nestedRequiredConfig }](t)
	checkPointerDeclaration[struct {
		DB map[string]**nestedRequiredConfig
	}](t)
	checkPointerDeclaration[struct {
		Values map[*string]int `env:"VALUES"`
	}](t)
}

func TestScalarPointersStillLoad(t *testing.T) {
	cfg, err := Load[struct {
		Timeout *time.Duration `env:"TIMEOUT"`
	}]("app", WithEnv(map[string]string{"APP_TIMEOUT": "3s"}))
	if err != nil || cfg.Timeout == nil || *cfg.Timeout != 3*time.Second {
		t.Fatalf("scalar pointers: %+v, %v", cfg, err)
	}
}

func TestRecursiveJSONStructIsRejected(t *testing.T) {
	type node struct {
		Value int
		Next  *node
	}
	checkPointerDeclaration[struct {
		Root node `env:"ROOT" envFormat:"json"`
	}](t)
}

type schemaConfig struct {
	Value countedByte `env:"VALUE"`
}

var schemaDefaultCalls atomic.Int32

func (c *schemaConfig) SetDefaults() { schemaDefaultCalls.Add(1) }

func TestLoaderLoadsWithoutEncoder(t *testing.T) {
	schemaDefaultCalls.Store(0)
	loader := MakeLoader(WithEnv(map[string]string{"CONFXSCHEMA_VALUE": "abcd"}))
	handle := loader.Register[schemaConfig]("confxschema")
	if schemaDefaultCalls.Load() != 0 {
		t.Fatal("registration evaluated defaults")
	}

	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	cfg, err := handle.Value()
	if err != nil || cfg.Value != 4 || schemaDefaultCalls.Load() != 1 {
		t.Fatalf("value %v, %v, defaults calls %d", cfg.Value, err, schemaDefaultCalls.Load())
	}

	typo := WithEnv(map[string]string{"CONFXSCHEMA_VALUE": "abcd", "CONFXSCHEMA_VLAUE": "typo"})
	if _, err := Load[schemaConfig]("confxschema", typo); err == nil || !strings.Contains(err.Error(), "unknown configuration variable") {
		t.Fatalf("schema did not check typo: %v", err)
	}
}

type schemaNested struct {
	Left struct {
		Value string `env:"VALUE"`
	} `envPrefix:"LEFT_"`
	Right struct {
		Value string `env:"VALUE"`
	} `envPrefix:"RIGHT_"`
	Items []string `env:"ITEMS"`
}

func (c *schemaNested) SetDefaults() { c.Items = []string{"default"} }

func TestLoadersDoNotShareValues(t *testing.T) {
	t.Parallel()

	env := map[string]string{"CONFXSCHEMA_LEFT_VALUE": "left", "CONFXSCHEMA_RIGHT_VALUE": "right"}
	first, err := Load[schemaNested]("confxschema", WithEnv(env))
	if err != nil {
		t.Fatal(err)
	}

	first.Items[0] = "mutated"
	env["CONFXSCHEMA_LEFT_VALUE"] = "changed"
	second, err := Load[schemaNested]("confxschema", WithEnv(env))
	if err != nil {
		t.Fatal(err)
	}

	if first.Left.Value != "left" || second.Left.Value != "changed" || second.Right.Value != "right" || second.Items[0] != "default" {
		t.Fatalf("shared config or invalid paths: %+v, %+v", first, second)
	}
}

type invalidDefaults struct {
	Unsupported chan int `env:"UNSUPPORTED"`
}

func (*invalidDefaults) SetDefaults() { panic("invalid declaration must fail before defaults") }

func TestInvalidDeclarationFailsBeforeDefaults(t *testing.T) {
	t.Parallel()

	if _, err := Load[invalidDefaults]("confxschema", WithEnv(nil)); err == nil {
		t.Fatal("invalid config accepted")
	}

	if _, err := singleManifestForTest[invalidDefaults]("confxschema"); err == nil {
		t.Fatal("invalid manifest accepted")
	}
}

func TestSupportedPointerBoundary(t *testing.T) {
	_, err := Load[struct {
		Value **int `env:"VALUE"`
	}]("app", WithEnv(nil))
	if err == nil {
		t.Fatal("pointer chains must be rejected")
	}
}

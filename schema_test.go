package confmaker

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uchaloop/secret/v2"
)

var schemaDefaultCalls atomic.Int32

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
	Host string `env:"HOST,nonempty"`
}

type schemaConfig struct {
	Value countedByte `env:"VALUE"`
}

type schemaNested struct {
	Left struct {
		Value string `env:"VALUE"`
	} `env:"prefix=LEFT_"`
	Right struct {
		Value string `env:"VALUE"`
	} `env:"prefix=RIGHT_"`
	Items []string `env:"ITEMS"`
}

type secretCollectionsConfig struct {
	Tokens []secret.Secret          `env:"TOKENS"`
	Values map[string]secret.Secret `env:"VALUES"`
}

type invalidDefaults struct {
	Unsupported chan int `env:"UNSUPPORTED"`
}

func (c *secretCollectionsConfig) SetDefaults() {
	c.Tokens = []secret.Secret{secret.New("token-default")}
	c.Values = map[string]secret.Secret{"key": secret.New("value-default")}
}

func (c *schemaConfig) SetDefaults() { schemaDefaultCalls.Add(1) }

func (c *schemaNested) SetDefaults() { c.Items = []string{"default"} }

func (*invalidDefaults) SetDefaults() { panic("invalid declaration must fail before defaults") }

func TestBindRejectsACollision(t *testing.T) {
	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	err := bindError[struct {
		Primary pool `env:"prefix=PRIMARY_"`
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
		Primary pool `env:"prefix=PRIMARY_"`
		Replica pool `env:"prefix=REPLICA_"`
	}](t, "confxapp"))
	if len(got) != 2 || got[0] != "CONFXAPP_PRIMARY_MAX_CONNS" || got[1] != "CONFXAPP_REPLICA_MAX_CONNS" {
		t.Fatalf("manifest = %v", got)
	}
}

func TestSecretPublishesNoDefault(t *testing.T) {
	variable := manifested[struct {
		Password secret.Secret `env:"PASSWORD"`
	}](t, "confxapp")[0]
	if len(variable.Default.Text) != 0 || variable.Default.State != DefaultRedacted {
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

	rejected := []string{"my service", "Service", "_service", "service-", "pg/main"}

	for _, name := range rejected {
		t.Run(name, func(t *testing.T) {
			if _, err := singleManifestForTest[declaredKeysConfig](name); err == nil {
				t.Errorf("Manifest accepted %q", name)
			}

			if _, err := Load[declaredKeysConfig](name, WithEnv(nil)); err == nil {
				t.Errorf("Load accepted %q", name)
			}
		})
	}

	tests := []string{"", "service", "read-replica", "daemon_card_publish", "db.main", "pg2"}

	for _, tt := range tests {
		if err := checkName(tt); err != nil {
			t.Errorf("%q rejected: %v", tt, err)
		}
	}
}

func TestUnreadableTypeIsRefusedWhenBound(t *testing.T) {
	type shard struct {
		Host string `env:"HOST"`
	}

	tests := []struct {
		name string
		run  func(*testing.T) error
	}{
		{name: "a dynamic value in a slice", run: func(t *testing.T) error {
			return bindError[struct {
				Shards []any `env:"SHARDS"`
			}](t)
		}},
		{name: "a complex number", run: func(t *testing.T) error {
			return bindError[struct {
				Ratio complex128 `env:"RATIO"`
			}](t)
		}},
		{name: "a nested pointer", run: func(t *testing.T) error {
			return bindError[struct {
				Data []**byte `env:"DATA"`
			}](t)
		}},
		{name: "a map keyed by a struct", run: func(t *testing.T) error {
			return bindError[struct {
				Weights map[shard]int `env:"WEIGHTS"`
			}](t)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(t); !strings.Contains(err.Error(), "field") {
				t.Fatalf("the error does not name the field: %v", err)
			}
		})
	}
}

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

func TestDeclarationErrorsNameTheFieldPath(t *testing.T) {
	t.Run("nested config", func(t *testing.T) {
		type shard struct {
			Host string `env:"HOST"`
		}

		type inner struct {
			Shards []shard
		}

		if err := bindError[struct {
			Cluster inner `env:"prefix=CONFXCLUSTER_"`
		}](t); !strings.Contains(err.Error(), "field Cluster.Shards") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("unreadable type", func(t *testing.T) {
		type inner struct {
			Ratio complex128 `env:"RATIO"`
		}

		if err := bindError[struct {
			Nested inner `env:"prefix=NESTED_"`
		}](t); !strings.Contains(err.Error(), "field Nested.Ratio") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestInvalidFlagsPreserveSecretFields(t *testing.T) {
	tests := []struct {
		name      string
		fieldType reflect.Type
		flags     []string
		wantErr   string
	}{
		{
			name:      "secret after unknown flag",
			fieldType: reflect.TypeFor[string](),
			flags:     []string{"bad", "secret"},
			wantErr:   `unknown env option "bad"`,
		},
		{
			name:      "duplicate secret",
			fieldType: reflect.TypeFor[string](),
			flags:     []string{"secret", "secret"},
			wantErr:   `repeated env option "secret"`,
		},
		{
			name:      "flag error precedes invalid secret collection",
			fieldType: reflect.TypeFor[[]**secret.Secret](),
			flags:     []string{"bad"},
			wantErr:   `unknown env option "bad"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var compiler schemaCompiler

			field := reflect.StructField{Type: tt.fieldType}
			err := compiler.addLeaf(field, fieldSpec{Name: "TOKEN"}, tt.flags)
			if err == nil || err.Error() != tt.wantErr {
				t.Fatalf("addLeaf error = %v, want %q", err, tt.wantErr)
			}
			if len(compiler.fields) != 1 {
				t.Fatalf("got %d fields, want 1", len(compiler.fields))
			}
			spec := compiler.fields[0]
			if spec.Name != "TOKEN" || !spec.IsSecret {
				t.Fatalf("got name %q, secret %t", spec.Name, spec.IsSecret)
			}
			if spec.parse != nil || spec.render != nil || len(spec.format) != 0 {
				t.Fatal("invalid field has a codec")
			}
		})
	}
}

func TestSecretCollectionsAreSensitive(t *testing.T) {
	vars := manifested[secretCollectionsConfig](t, "app")
	if !reflect.DeepEqual(names(vars), []string{"APP_TOKENS", "APP_VALUES"}) {
		t.Fatalf("unexpected collection keys: %v", names(vars))
	}
	for _, v := range vars {
		if !v.Secret || v.Default.State != DefaultRedacted || len(v.Default.Text) != 0 {
			t.Fatalf("expected a redacted default for %s", v.Name)
		}
	}
}

func TestSecretCollectionsLoad(t *testing.T) {
	env := map[string]string{"APP_TOKENS": `["one","two"]`, "APP_VALUES": `{"key":"three"}`}
	cfg, err := Load[secretCollectionsConfig]("app", WithEnv(env))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Tokens) != 2 || cfg.Tokens[0].Reveal() != "one" || cfg.Tokens[1].Reveal() != "two" {
		t.Fatal("unexpected secret slice")
	}
	if len(cfg.Values) != 1 || cfg.Values["key"].Reveal() != "three" {
		t.Fatal("unexpected secret map")
	}
}

func TestUnknownLoaderOptionIsRefused(t *testing.T) {
	tests := []struct {
		name string
		tag  string
	}{
		{name: "misspelled required", tag: "HOST,requred"},
		{name: "wrong case", tag: "HOST,notempty"},
		{name: "retired option", tag: "HOST,init"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error

			switch tt.tag {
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

func checkPointerDeclaration[T any](t *testing.T) {
	t.Helper()

	variables, err := singleManifestForTest[T]("app")
	problems := ConfigErrors(err)
	if variables != nil || len(problems) == 0 || problems[0].Kind != ErrorDeclaration ||
		problems[0].InstanceName != "app" {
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

func TestDirectStructENVFieldIsRejected(t *testing.T) {
	type node struct {
		Value int
		Next  *node
	}
	checkPointerDeclaration[struct {
		Root node `env:"ROOT"`
	}](t)
}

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

	if _, err := Load[schemaConfig](
		"confxschema",
		WithEnv(map[string]string{"CONFXSCHEMA_VALUE": "abcd", "CONFXSCHEMA_VLAUE": "typo"}),
	); err != nil {
		t.Fatalf("undeclared key affected loading: %v", err)
	}
}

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

	if first.Left.Value != "left" || second.Left.Value != "changed" || second.Right.Value != "right" ||
		second.Items[0] != "default" {
		t.Fatalf("shared config or invalid paths: %+v, %+v", first, second)
	}
}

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

func TestDeclarationGrammar(t *testing.T) {
	tests := []string{
		"",
		",required",
		"Host",
		"DB-HOST",
		"ПОРТ",
		"prefix=",
		"prefix=DB",
		"prefix=DB_,secret",
		"-,shared",
		"HOST,prefix=DB_",
		"PORT,",
		"PORT,,secret",
		"PORT, secret",
		"PORT,json",
		"PORT,Required",
		"PORT,secret,secret",
		"PORT,required,nonempty",
	}

	for _, tt := range tests {
		f := reflect.StructField{
			Name: "Value",
			Type: reflect.TypeFor[string](),
			Tag:  reflect.StructTag("env:" + strconv.Quote(tt)),
		}
		_, err := compileSchema(reflect.StructOf([]reflect.StructField{f}), "APP_", false)
		if err == nil || !strings.Contains(err.Error(), "Value") {
			t.Errorf("tag %q: %v", tt, err)
		}
	}
	for _, err := range []error{
		bindError[struct {
			Hidden string `env:"-" envDoc:"description"`
		}](t),
		bindError[struct {
			Hidden string `envDoc:"description"`
		}](t),
		bindError[struct {
			hidden string `env:"VALUE"`
		}](t),
		bindError[struct {
			Nested struct{} `env:"prefix=DB_" envDoc:"description"`
		}](t),
		bindError[struct {
			Time time.Time `env:"prefix=T_"`
		}](t),
	} {
		if len(ConfigErrors(err)[0].FieldPath) == 0 {
			t.Errorf("missing declaration path: %v", err)
		}
	}
}

func TestSharedKeyResolution(t *testing.T) {
	type config struct {
		Host string `env:"SERVICE_HOST,nonempty" envDoc:" host "`
		Pool struct {
			Size int `env:"2FA_SIZE"`
		} `env:"prefix=POOL_,shared"`
		User string `env:"SERVICE_USER,shared" envDefault:"ignored" envPrefix:"ignored"`
	}
	tests := []struct {
		opts []ConfigOption
		keys []string
	}{
		{keys: []string{"APP_SERVICE_HOST", "APP_POOL_2FA_SIZE", "APP_SERVICE_USER"}},
		{
			opts: []ConfigOption{WithPrefix("EU_"), WithSharedFields()},
			keys: []string{"EU_SERVICE_HOST", "POOL_2FA_SIZE", "SERVICE_USER"},
		},
	}

	for _, tt := range tests {
		vars := manifested[config](t, "app", tt.opts...)
		if !reflect.DeepEqual(names(vars), tt.keys) || vars[0].Required || !vars[0].NotEmpty ||
			vars[0].Description != " host " {
			t.Fatal(vars)
		}
	}
}

func TestSharedKeyCollision(t *testing.T) {
	type collision struct {
		Host  string `env:"HOST"`
		Other string `env:"APP_HOST,shared"`
	}
	_, err := Manifest[collision]("app", WithSharedFields())
	if err == nil || !strings.Contains(err.Error(), "APP_HOST") || !strings.Contains(err.Error(), "Other") {
		t.Fatal(err)
	}
}

func TestSharedKeyLeadingDigit(t *testing.T) {
	type digit struct {
		Token string `env:"2FA_TOKEN,shared"`
	}
	if _, err := Manifest[digit]("app", WithSharedFields()); err == nil || !strings.Contains(err.Error(), "2FA_TOKEN") {
		t.Fatal(err)
	}
}

func TestInvalidRegistrationStopsBeforeSharedKeyDecode(t *testing.T) {
	type other struct {
		Token int `env:"TEST_VALUE"`
	}
	tests := []struct {
		name     string
		register func(*Loader)
	}{
		{name: "invalid nested tag", register: func(l *Loader) {
			l.Register[struct {
				Auth struct {
					Value string `env:"VALUE,secret"`
				} `env:"prefix=TEST_" envDoc:"invalid"`
			}]("")
		}},
		{name: "unsupported sibling", register: func(l *Loader) {
			l.Register[struct {
				Token  string   `env:"TEST_VALUE,secret"`
				Broken chan int `env:"BROKEN"`
			}]("")
		}},
		{name: "unsupported secret", register: func(l *Loader) {
			l.Register[struct {
				Token chan int `env:"TEST_VALUE,secret"`
			}]("")
		}},
		{name: "secret pointer collection", register: func(l *Loader) {
			l.Register[struct {
				Token []**secret.Secret `env:"TEST_VALUE"`
			}]("")
		}},
	}

	orders := []struct {
		name           string
		isInvalidFirst bool
	}{
		{name: "valid first"},
		{name: "invalid first", isInvalidFirst: true},
	}

	for _, tt := range tests {
		const input = "private-value"
		for _, order := range orders {
			t.Run(tt.name+"/"+order.name, func(t *testing.T) {
				l := MakeLoader(WithDiagnostics(), WithEnv(map[string]string{"TEST_VALUE": input}))
				if order.isInvalidFirst {
					tt.register(l)
				}
				l.Register[other]("")
				if !order.isInvalidFirst {
					tt.register(l)
				}
				err := l.Load()
				_, isExposed := errors.AsType[*strconv.NumError](err)
				if err == nil || isExposed || strings.Contains(err.Error(), input) {
					t.Fatalf("unsafe error %v", err)
				}
				var isParseError, isDeclarationError bool

				for _, p := range ConfigErrors(err) {
					isParseError = isParseError || p.Kind == ErrorParse && p.VariableName == "TEST_VALUE"
					isDeclarationError = isDeclarationError || p.Kind == ErrorDeclaration
				}
				if isParseError || !isDeclarationError {
					t.Fatalf("expected only declaration errors: %v", err)
				}
				for _, cfg := range l.Report().Configs {
					for _, field := range cfg.Variables {
						if field.Source != SourceUnknown || field.Status != VariableNotProcessed {
							t.Fatalf("unexpected field processing: %+v", field)
						}
					}
				}
			})
		}
	}
}

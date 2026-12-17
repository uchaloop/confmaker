package confmaker

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uchaloop/secret/v2"
)

type benchPool struct {
	MaxConns        int32         `env:"MAX_CONNS"`
	MinConns        int32         `env:"MIN_CONNS"`
	MinIdleConns    int32         `env:"MIN_IDLE_CONNS"`
	MaxConnLifetime time.Duration `env:"MAX_CONN_LIFETIME"`
	MaxConnIdleTime time.Duration `env:"MAX_CONN_IDLE_TIME"`
	HealthPeriod    time.Duration `env:"HEALTH_PERIOD"`
}

type benchConfig struct {
	Host     string            `env:"HOST,nonempty"`
	Database string            `env:"DATABASE,nonempty"`
	User     string            `env:"USER"`
	Password secret.Secret     `env:"PASSWORD"`
	AppName  string            `env:"APP_NAME"`
	Brokers  []string          `env:"BROKERS"`
	Labels   map[string]string `env:"LABELS"`
	Pool     benchPool         `env:"prefix=POOL_"`
}

type benchEndpoints struct {
	Values []jsonEndpoint `env:"VALUES"`
}

func (c *benchConfig) SetDefaults() {
	c.AppName = "bench"
	c.Pool.MaxConns = 4
	c.Pool.MaxConnLifetime = time.Hour
}

func BenchmarkManifest(b *testing.B) {
	b.ReportAllocs()

	for b.Loop() {
		if _, err := singleManifestForTest[benchConfig]("confxbench"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadOne(b *testing.B) {
	tests := []struct {
		name              string
		isPopulated       bool
		isRequiredMissing bool
	}{
		{name: "defaults"},
		{name: "populated", isPopulated: true},
		{name: "missing-required", isRequiredMissing: true},
	}
	modes := []struct {
		name       string
		isCompiled bool
	}{
		{name: "compiled", isCompiled: true},
		{name: "load"},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			env := make(map[string]string)
			if !tt.isRequiredMissing {
				env["CONFXBENCH_HOST"] = "localhost"
				env["CONFXBENCH_DATABASE"] = "test"
			}

			if tt.isPopulated {
				addBenchEnv(env, "CONFXBENCH_")
			}

			fields, err := compileSchema(reflect.TypeFor[benchConfig](), "CONFXBENCH_", false)
			if err != nil {
				b.Fatal(err)
			}

			for _, mode := range modes {
				b.Run(mode.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						var (
							cfg benchConfig
							err error
						)

						if mode.isCompiled {
							setDefaults(&cfg)
							err = applyAndValidateContext(
								context.Background(),
								&cfg,
								fields,
								"confxbench",
								env,
								nil,
								nil,
							)
						} else {
							cfg, err = Load[benchConfig]("confxbench", WithEnv(env))
						}

						if tt.isRequiredMissing {
							if err == nil {
								b.Fatal("missing required values were accepted")
							}
						} else if err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

func addBenchEnv(env map[string]string, prefix string) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "HOST", value: "localhost"},
		{name: "DATABASE", value: "test"},
		{name: "USER", value: "app"},
		{name: "PASSWORD", value: "benchmark-secret"},
		{name: "APP_NAME", value: "worker"},
		{name: "BROKERS", value: `["a:9092","b:9092","c:9092"]`},
		{name: "LABELS", value: `{"env":"test","team":"core"}`},
		{name: "POOL_MAX_CONNS", value: "20"},
		{name: "POOL_MIN_CONNS", value: "2"},
		{name: "POOL_MIN_IDLE_CONNS", value: "1"},
		{name: "POOL_MAX_CONN_LIFETIME", value: "1h"},
		{name: "POOL_MAX_CONN_IDLE_TIME", value: "5m"},
		{name: "POOL_HEALTH_PERIOD", value: "30s"},
	}

	for _, tt := range tests {
		env[prefix+tt.name] = tt.value
	}
}

func BenchmarkLoader(b *testing.B) {
	const instances = 6

	env := make(map[string]string)
	names := make([]string, instances)
	for i := range names {
		names[i] = fmt.Sprintf("confxbench%d", i)
		addBenchEnv(env, defaultPrefix(names[i]))
	}

	register := func() *Loader {
		loader := MakeLoader(WithEnv(env))
		for _, name := range names {
			loader.Register[benchConfig](name)
		}

		return loader
	}

	b.Run("register", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			register()
		}
	})

	b.Run("register+load", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := register().Load(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkMapField(b *testing.B) {
	parts := make([]string, 20)
	for i := range parts {
		parts[i] = fmt.Sprintf(`"label_%d":"value_%d"`, i, i)
	}

	raw := "{" + strings.Join(parts, ",") + "}"

	parse := jsonParser(reflect.TypeFor[map[string]string]())
	b.ReportAllocs()
	for b.Loop() {
		var target map[string]string

		if err := parse(reflect.ValueOf(&target).Elem(), raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadDiagnostics(b *testing.B) {
	tests := []struct {
		name              string
		isReceiverEnabled bool
		isHandlerEnabled  bool
	}{
		{name: "disabled"},
		{name: "receiver", isReceiverEnabled: true},
		{name: "handler", isHandlerEnabled: true},
		{name: "both", isReceiverEnabled: true, isHandlerEnabled: true},
	}

	for _, count := range []int{1, 8} {
		for _, tt := range tests {
			b.Run(fmt.Sprintf("%d/%s", count, tt.name), func(b *testing.B) {
				names := make([]string, count)
				env := make(map[string]string, count*2)
				for i := range names {
					names[i] = fmt.Sprintf("db%d", i)
					prefix := defaultPrefix(names[i])
					env[prefix+"HOST"] = "localhost"
					env[prefix+"DATABASE"] = "app"
				}

				envOption := WithEnv(env)
				handlerOption := WithDiagnosticHandler(func(LoadReport) {})
				b.ReportAllocs()

				for b.Loop() {
					options := []LoaderOption{envOption}
					if tt.isReceiverEnabled {
						options = append(options, WithDiagnostics())
					}

					if tt.isHandlerEnabled {
						options = append(options, handlerOption)
					}

					loader := MakeLoader(options...)
					for _, name := range names {
						loader.Register[benchConfig](name)
					}

					if err := loader.Load(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkSnapshotRegistrations(b *testing.B) {
	type reader struct {
		Token string `env:"TOKEN,shared"`
		Host  string `env:"HOST"`
		Port  int    `env:"PORT"`
	}
	type sensitive struct {
		Token string `env:"TOKEN,shared,secret"`
	}

	tests := []struct {
		name            string
		readers         int
		shared          int
		isSecretPresent bool
	}{
		{name: "plain", readers: 4, shared: 0, isSecretPresent: false},
		{name: "local", readers: 3, shared: 0, isSecretPresent: true},
		{name: "partial", readers: 3, shared: 1, isSecretPresent: true},
		{name: "all-readers", readers: 3, shared: 3, isSecretPresent: true},
		{name: "many-partial", readers: 31, shared: 1, isSecretPresent: true},
		{name: "many-all-readers", readers: 31, shared: 31, isSecretPresent: true},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			loader := MakeLoader(WithEnv(nil))
			for i := range tt.readers {
				name := fmt.Sprintf("reader%d", i)
				if i < tt.shared {
					loader.Register[reader](name, WithSharedFields())
				} else {
					loader.Register[reader](name)
				}
			}
			if tt.isSecretPresent {
				loader.Register[sensitive]("sensitive", WithSharedFields())
			}
			if _, err := loader.Manifest(); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			for b.Loop() {
				snapshotRegistrations(loader.registrations)
			}
		})
	}
}

func (cfg *benchEndpoints) SetDefaults() {
	cfg.Values = []jsonEndpoint{{Host: "local", Delay: time.Second}}
}

func BenchmarkJSONStructCollections(b *testing.B) {
	b.Run("Register", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			loader := MakeLoader()
			loader.Register[benchEndpoints]("")
		}
	})
	for _, size := range []int{1, 32} {
		b.Run(fmt.Sprintf("Load/%d", size), func(b *testing.B) {
			const item = `{"host":"local","delay":"1s"},`

			raw := "[" + strings.TrimSuffix(strings.Repeat(item, size), ",") + "]"
			opt := WithEnv(map[string]string{"VALUES": raw})
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Load[benchEndpoints]("", opt); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("Manifest", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := Manifest[benchEndpoints]("", IncludeDefaults()); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func benchmarkRegistration[T any](b *testing.B) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		loader := MakeLoader()
		loader.Register[T]("")
	}
}

func BenchmarkFieldRegistration(b *testing.B) {
	type scalars struct {
		Host      string        `env:"HOST"`
		Port      int           `env:"PORT"`
		IsEnabled bool          `env:"ENABLED"`
		Timeout   time.Duration `env:"TIMEOUT"`
		Retries   uint16        `env:"RETRIES"`
		Ratio     float64       `env:"RATIO"`
		Name      *string       `env:"NAME"`
		Limit     *int          `env:"LIMIT"`
	}

	b.Run("Scalars", benchmarkRegistration[scalars])
	b.Run("Mixed", benchmarkRegistration[benchConfig])
	b.Run("Collection", benchmarkRegistration[benchEndpoints])
}

func benchmarkKeyLoad[K comparable](b *testing.B) {
	type config struct {
		Values map[K]int `env:"VALUES"`
	}

	parts := make([]string, 64)
	for i := range parts {
		parts[i] = fmt.Sprintf(`"%d":1`, i)
	}
	opt := WithEnv(map[string]string{"VALUES": "{" + strings.Join(parts, ",") + "}"})

	b.ReportAllocs()
	for b.Loop() {
		if _, err := Load[config]("", opt); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkJSONMapKeys(b *testing.B) {
	b.Run("String", benchmarkKeyLoad[string])
	b.Run("JSON", benchmarkKeyLoad[jsonFloatKey])
	b.Run("Stream", benchmarkKeyLoad[streamFloatKey])
}

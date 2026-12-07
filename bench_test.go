package confmaker

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	secret "github.com/uchaloop/confmaker/v3/internal/testsecret"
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
	for _, scenario := range []string{"defaults", "populated", "missing-required"} {
		b.Run(scenario, func(b *testing.B) {
			env := map[string]string{}
			if scenario != "missing-required" {
				env["CONFXBENCH_HOST"] = "localhost"
				env["CONFXBENCH_DATABASE"] = "test"
			}

			if scenario == "populated" {
				addBenchEnv(env, "CONFXBENCH_")
			}

			fields, err := compileSchema(reflect.TypeFor[benchConfig](), "CONFXBENCH_", false)
			if err != nil {
				b.Fatal(err)
			}

			for _, mode := range []string{"compiled", "load"} {
				b.Run(mode, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						var cfg benchConfig
						var err error
						if mode == "compiled" {
							setDefaults(&cfg)
							err = applyAndValidateContext(context.Background(), &cfg, fields, "confxbench", env, nil, nil)
						} else {
							cfg, err = Load[benchConfig]("confxbench", WithEnv(env))
						}

						if scenario == "missing-required" {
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
	for name, value := range map[string]string{
		"HOST": "localhost", "DATABASE": "test",
		"USER": "app", "PASSWORD": "benchmark-secret", "APP_NAME": "worker",
		"BROKERS": `["a:9092","b:9092","c:9092"]`, "LABELS": `{"env":"test","team":"core"}`,
		"POOL_MAX_CONNS": "20", "POOL_MIN_CONNS": "2", "POOL_MIN_IDLE_CONNS": "1",
		"POOL_MAX_CONN_LIFETIME": "1h", "POOL_MAX_CONN_IDLE_TIME": "5m", "POOL_HEALTH_PERIOD": "30s",
	} {
		env[prefix+name] = value
	}
}

func BenchmarkLoader(b *testing.B) {
	const instances = 6

	env := map[string]string{}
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

	parse, err := jsonParser(reflect.TypeFor[map[string]string]())
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		var target map[string]string
		if err := parse(reflect.ValueOf(&target).Elem(), raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadDiagnostics(b *testing.B) {
	for _, count := range []int{1, 8} {
		for _, mode := range []string{"disabled", "receiver", "handler", "both"} {
			b.Run(fmt.Sprintf("%d/%s", count, mode), func(b *testing.B) {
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
					if mode == "receiver" || mode == "both" {
						options = append(options, WithDiagnostics())
					}

					if mode == "handler" || mode == "both" {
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

package confmaker

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type explicitNamedConfig struct {
	Host string `env:"HOST,notEmpty"`
}

func TestExplicitNameAndPrefix(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXDEFAULT_HOST":         "primary",
		"CONFXREPLICA_SERVICE_HOST": "replica",
		"CONFXCUSTOM_HOST":          "custom",
	}

	loader := MakeLoader(WithEnv(env))
	primary := loader.Register[explicitNamedConfig]("confxdefault")
	replica := loader.Register[explicitNamedConfig]("replica", WithPrefix("CONFXREPLICA_SERVICE_"))
	custom := loader.Register[explicitNamedConfig]("confxcustom")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	for handle, want := range map[*Handle[explicitNamedConfig]]string{primary: "primary", replica: "replica", custom: "custom"} {
		if cfg, err := handle.Value(); err != nil || cfg.Host != want {
			t.Errorf("got %+v, %v, want host %q", cfg, err, want)
		}
	}

	variables, err := singleManifestForTest[explicitNamedConfig]("confxdefault")
	if err != nil || variables[0].Name != "CONFXDEFAULT_HOST" {
		t.Fatalf("manifest: %v, %v", variables, err)
	}

	variables, err = singleManifestForTest[explicitNamedConfig]("confxcustom")
	if err != nil || variables[0].Name != "CONFXCUSTOM_HOST" {
		t.Fatalf("manifest: %v, %v", variables, err)
	}
}

func TestMissingAndInvalidNames(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		add  func(*Loader)
		want string
	}{
		{"empty name", func(l *Loader) { l.Register[explicitNamedConfig]("") }, "instance name"},
		{"invalid name", func(l *Loader) { l.Register[explicitNamedConfig]("UPPER") }, "instance name"},
		{"empty prefix", func(l *Loader) { l.Register[explicitNamedConfig]("explicit", WithPrefix("")) }, "environment prefix"},
		{"nil option", func(l *Loader) { l.Register[explicitNamedConfig]("app", nil) }, "option must not be nil"},
		{"pointer type", func(l *Loader) { l.Register[*explicitNamedConfig]("") }, "must be a struct"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loader := MakeLoader(WithEnv(nil))
			tc.add(loader)
			err := loader.Load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLoaderRejectsRepeatedNameAcrossTypes(t *testing.T) {
	t.Parallel()

	for _, prefix := range []string{"CONFXDUPLICATE_", "CONFXOTHER_"} {
		loader := MakeLoader(WithEnv(nil))
		loader.Register[struct {
			Host string `env:"HOST"`
		}]("confxduplicate")
		loader.Register[struct {
			Port int `env:"PORT"`
		}]("confxduplicate", WithPrefix(prefix))
		err := loader.Load()
		if err == nil || !strings.Contains(err.Error(), "registered more than once") {
			t.Fatalf("prefix %s: %v", prefix, err)
		}
	}

	descriptors := []descriptor{
		{instanceName: "same", fields: []fieldSpec{{Name: "CONFX_SHARED"}}},
		{instanceName: "same", fields: []fieldSpec{{Name: "CONFX_SHARED"}}},
	}
	if _, err := claimedVariables(descriptors); err == nil {
		t.Fatal("same-label variable collision accepted")
	}
}

// Invalid types must fail before name/prefix validation, but after malformed
// options. All public entry points must report the same registration error.
func TestRegistrationErrorPrecedence(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		instanceName string
		opts         []ConfigOption
		want         string
	}{
		{"nil option", "app", []ConfigOption{nil}, "a config option must not be nil"},
		{"empty name", "", nil, "a config must be a struct, got int"},
		{"invalid name", "INVALID", nil, "a config must be a struct, got int"},
		{"invalid prefix", "valid", []ConfigOption{WithPrefix("")}, "a config must be a struct, got int"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, manifestErr := singleManifestForTest[int](tc.instanceName, tc.opts...)
			loader := MakeLoader(WithEnv(nil))
			loader.Register[int](tc.instanceName, tc.opts...)
			loaderErr := loader.Load()

			loadOpts := []LoadOption{WithEnv(nil)}
			for _, opt := range tc.opts {
				loadOpts = append(loadOpts, opt)
			}

			_, loadErr := Load[int](tc.instanceName, loadOpts...)

			for entry, err := range map[string]error{"Manifest": manifestErr, "Loader": loaderErr} {
				if entry == "Manifest" && tc.name == "nil option" {
					if err == nil || len(ConfigErrors(err)) == 0 {
						t.Fatal(err)
					}
					continue
				}
				if err == nil || err.Error() != tc.want {
					t.Errorf("%s: got %v, want %q", entry, err, tc.want)
				}
			}
			// Load interprets an untyped nil as an environment option and
			// aggregates that error with the invalid registration.
			wantLoad := tc.want
			if tc.name == "nil option" {
				wantLoad = "a load option must not be nil\na config must be a struct, got int"
			}

			if loadErr == nil || loadErr.Error() != wantLoad {
				t.Errorf("Load: got %v, want %q", loadErr, wantLoad)
			}
		})
	}
}

type prefixConfig struct {
	Host string `env:"HOST,notEmpty"`
	TLS  struct {
		Mode string `env:"MODE"`
	} `envPrefix:"TLS_"`
}

func (prefixConfig) EnvPrefix() string { return "SERVICE_" }

type pointerPrefixConfig struct {
	Host string `env:"HOST"`
}

func (*pointerPrefixConfig) EnvPrefix() string { return "STORE_" }

type panicPrefixConfig struct{}

func (panicPrefixConfig) EnvPrefix() string { panic("prefix callback") }

type invalidPrefixConfig struct{}

func (invalidPrefixConfig) EnvPrefix() string { return "invalid" }

func TestTypePrefix(t *testing.T) {
	for _, tc := range []struct {
		name, prefix, identity string
		opts                   []ConfigOption
	}{
		{name: "", prefix: "SERVICE_", identity: "service"},
		{name: "service", prefix: "SERVICE_", identity: "service"},
		{name: "master", prefix: "MASTER_SERVICE_", identity: "master"},
		{name: "read-replica", prefix: "READ_REPLICA_SERVICE_", identity: "read-replica"},
		{name: "master_service", prefix: "MASTER_SERVICE_SERVICE_", identity: "master_service"},
		{name: "master", prefix: "MASTER_", identity: "master", opts: []ConfigOption{WithPrefix("MASTER_")}},
		{name: "", prefix: "CUSTOM_", identity: "service", opts: []ConfigOption{WithPrefix("CUSTOM_")}},
	} {
		t.Run(tc.prefix+tc.name, func(t *testing.T) {
			l := MakeLoader(WithEnv(map[string]string{tc.prefix + "HOST": "host", tc.prefix + "TLS_MODE": "require"}))
			h := l.Register[prefixConfig](tc.name, tc.opts...)
			if h.Name() != tc.identity {
				t.Fatalf("identity = %q", h.Name())
			}
			if _, err := h.Value(); !errors.Is(err, ErrNotLoaded) {
				t.Fatalf("reading the resolved name started loading: %v", err)
			}
			m, err := l.Manifest()
			if err != nil {
				t.Fatal(err)
			}
			if len(m.Configs) != 1 || m.Configs[0].Prefix != tc.prefix || m.Configs[0].InstanceName != tc.identity {
				t.Fatalf("manifest: %+v", m)
			}
			if err := l.Load(); err != nil {
				t.Fatal(err)
			}
			cfg, err := h.Value()
			if err != nil || cfg.Host != "host" || cfg.TLS.Mode != "require" {
				t.Fatalf("value: %+v, %v", cfg, err)
			}
			cfg, err = Load[prefixConfig](tc.name, WithEnv(map[string]string{tc.prefix + "HOST": "host"}), WithPrefix(tc.prefix))
			if err != nil || cfg.Host != "host" {
				t.Fatalf("Load: %+v %v", cfg, err)
			}
		})
	}
}

func TestPointerTypePrefix(t *testing.T) {
	cfg, err := Load[pointerPrefixConfig]("", WithEnv(map[string]string{"STORE_HOST": "value"}))
	if err != nil || cfg.Host != "value" {
		t.Fatalf("value: %+v %v", cfg, err)
	}
}

func TestTypePrefixConflictsAndUnknownVariables(t *testing.T) {
	for _, name := range []string{"duplicate", "unknown", "invalid"} {
		t.Run(name, func(t *testing.T) {
			l := MakeLoader(WithEnv(map[string]string{"SERVICE_HOST": "host"}))
			switch name {
			case "duplicate":
				l.Register[prefixConfig]("")
				l.Register[prefixConfig]("service")
			case "unknown":
				l = MakeLoader(WithEnv(map[string]string{"SERVICE_HOST": "host", "SERVICE_TYPO": "value"}))
				l.Register[prefixConfig]("")
			case "invalid":
				l.Register[invalidPrefixConfig]("app")
			}
			if err := l.Load(); err == nil {
				t.Fatal("expected registration or load error")
			}
		})
	}
}

func TestTypePrefixCallbackBoundaries(t *testing.T) {
	t.Run("panic propagates", func(t *testing.T) {
		l := MakeLoader(WithEnv(nil))
		func() {
			defer func() {
				if recover() != "prefix callback" {
					t.Error("panic changed")
				}
			}()
			l.Register[panicPrefixConfig]("x")
		}()
		if err := l.Load(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("explicit override", func(t *testing.T) {
		_, err := Load[panicPrefixConfig]("x", WithPrefix("X_"), WithEnv(nil))
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("late registration", func(t *testing.T) {
		l := MakeLoader(WithEnv(nil))
		if err := l.Load(); err != nil {
			t.Fatal(err)
		}
		h := l.Register[panicPrefixConfig]("")
		if _, err := h.Value(); !errors.Is(err, ErrRegisteredAfterLoad) {
			t.Fatal(err)
		}
	})
	t.Run("custom engine", func(t *testing.T) {
		l := MakeLoader(WithEngine(EngineFunc(func(context.Context, LoadRequest) error { return nil })))
		l.Register[panicPrefixConfig]("custom")
		if err := l.Load(); err != nil {
			t.Fatal(err)
		}
		l = MakeLoader(WithEngine(EngineFunc(func(context.Context, LoadRequest) error { t.Fatal("engine called"); return nil })))
		l.Register[panicPrefixConfig]("")
		if err := l.Load(); err == nil {
			t.Fatal("empty engine name accepted")
		}
	})
}

func TestDefaultPrefixDiagnosticsAndManifest(t *testing.T) {
	l := MakeLoader(WithEnv(map[string]string{"SERVICE_HOST": "host"}), WithDiagnostics())
	l.Register[prefixConfig]("")
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
	report := l.Report()
	if len(report.Configs) != 1 || report.Configs[0].InstanceName != "service" {
		t.Fatalf("report: %+v", report)
	}
	manifest, err := Manifest[prefixConfig]("")
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Configs[0].InstanceName != "service" || manifest.Configs[0].Variables[0].Name != "SERVICE_HOST" {
		t.Fatalf("manifest: %+v", manifest)
	}
}

type invalidSchemaPrefixConfig struct {
	Host string `env:"HOST,unsupported"`
}

func (invalidSchemaPrefixConfig) EnvPrefix() string { return "SERVICE_" }

func TestDefaultPrefixInvalidSchemaIdentity(t *testing.T) {
	l := MakeLoader(WithEnv(nil), WithDiagnostics())
	h := l.Register[invalidSchemaPrefixConfig]("")
	if err := l.Load(); err == nil {
		t.Fatal("invalid schema accepted")
	}
	report := l.Report()
	if h.Name() != "service" || report.Configs[0].InstanceName != "service" || report.Configs[0].Prefix != "SERVICE_" {
		t.Fatalf("identity lost: %q %+v", h.Name(), report)
	}
}

package confmaker

import (
	"strings"
	"testing"
)

type explicitNamedConfig struct {
	Host string `env:"HOST,nonempty"`
}

func TestExplicitNameAndPrefix(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(map[string]string{
		"CONFXDEFAULT_HOST":         "primary",
		"CONFXREPLICA_SERVICE_HOST": "replica",
		"CONFXCUSTOM_HOST":          "custom",
	}))
	primary := loader.Register[explicitNamedConfig]("confxdefault")
	replica := loader.Register[explicitNamedConfig]("replica", WithPrefix("CONFXREPLICA_SERVICE_"))
	custom := loader.Register[explicitNamedConfig]("confxcustom")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	for handle, want := range map[*Handle[explicitNamedConfig]]string{
		primary: "primary",
		replica: "replica",
		custom:  "custom",
	} {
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

	tests := []struct {
		name string
		add  func(*Loader)
		want string
	}{
		{
			name: "invalid name",
			add:  func(l *Loader) { l.Register[explicitNamedConfig]("UPPER") },
			want: "instance name",
		},
		{
			name: "nil option",
			add:  func(l *Loader) { l.Register[explicitNamedConfig]("app", nil) },
			want: "option must not be nil",
		},
		{name: "pointer type", add: func(l *Loader) { l.Register[*explicitNamedConfig]("") }, want: "must be a struct"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := MakeLoader(WithEnv(nil))
			tt.add(loader)
			err := loader.Load()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRegistrationErrorPrecedence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		instanceName string
		opts         []ConfigOption
		isNilOption  bool
		want         string
	}{
		{
			name:         "nil option",
			instanceName: "app",
			opts:         []ConfigOption{nil},
			isNilOption:  true,
			want:         "a config option must not be nil",
		},
		{name: "empty name", instanceName: "", opts: nil, want: "a config must be a struct, got int"},
		{name: "invalid name", instanceName: "INVALID", opts: nil, want: "a config must be a struct, got int"},
		{
			name:         "invalid prefix",
			instanceName: "valid",
			opts:         []ConfigOption{WithPrefix("")},
			want:         "a config must be a struct, got int",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, manifestErr := singleManifestForTest[int](tt.instanceName, tt.opts...)
			loader := MakeLoader(WithEnv(nil))
			loader.Register[int](tt.instanceName, tt.opts...)
			loaderErr := loader.Load()

			loadOpts := []LoadOption{WithEnv(nil)}
			for _, opt := range tt.opts {
				loadOpts = append(loadOpts, opt)
			}

			_, loadErr := Load[int](tt.instanceName, loadOpts...)

			for entry, err := range map[string]error{"Manifest": manifestErr, "Loader": loaderErr} {
				if entry == "Manifest" && tt.isNilOption {
					if err == nil || len(ConfigErrors(err)) == 0 {
						t.Fatal(err)
					}
					continue
				}
				if err == nil || err.Error() != tt.want {
					t.Errorf("%s: got %v, want %q", entry, err, tt.want)
				}
			}
			wantLoad := tt.want
			if tt.isNilOption {
				wantLoad = "a load option must not be nil\na config must be a struct, got int"
			}

			if loadErr == nil || loadErr.Error() != wantLoad {
				t.Errorf("Load: got %v, want %q", loadErr, wantLoad)
			}
		})
	}
}

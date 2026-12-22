package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var manifestDefaultsHook func()

type manifestOnlyConfig struct {
	Host string `env:"HOST,nonempty"`
}

type manifestPanicDefaults struct {
	Host string `env:"HOST"`
}

type manifestSnapshotConfig struct {
	Host string `env:"HOST"`
}

type snapshotReader struct {
	Token int `env:"TOKEN,shared"`
	Key   int `env:"KEY,shared"`
}

type snapshotSecrets struct {
	Token string `env:"TOKEN,shared,secret"`
	Key   string `env:"KEY,shared,secret"`
}

func (*manifestOnlyConfig) Validate() error { panic("Manifest called Validate") }

func (*manifestPanicDefaults) SetDefaults() { panic("invalid manifest evaluated defaults") }

func (*manifestSnapshotConfig) SetDefaults() { manifestDefaultsHook() }

func (c *snapshotReader) SetDefaults() {
	c.Token = 1
	c.Key = 2
}

func TestLoaderManifestMatchesSingleConfig(t *testing.T) {
	t.Parallel()
	loader := MakeLoader()
	loader.Register[manifestConfig]("replica", WithPrefix("CUSTOM_"))
	loader.Register[manifestConfig]("primary")
	got, err := loaderManifestForTest(loader)
	if err != nil {
		t.Fatal(err)
	}

	primary, err := singleManifestForTest[manifestConfig]("primary")
	if err != nil {
		t.Fatal(err)
	}

	replica, err := singleManifestForTest[manifestConfig]("replica", WithPrefix("CUSTOM_"))
	if err != nil {
		t.Fatal(err)
	}

	want := []ConfigManifest{
		{
			InstanceName: "primary",
			ShortGoType:  reflect.TypeFor[manifestConfig]().String(),
			GoType:       reflect.TypeFor[manifestConfig]().PkgPath() + ".manifestConfig",
			Variables:    primary,
		},
		{
			InstanceName: "replica",
			ShortGoType:  reflect.TypeFor[manifestConfig]().String(),
			GoType:       reflect.TypeFor[manifestConfig]().PkgPath() + ".manifestConfig",
			Variables:    replica,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestLoaderManifestDoesNotUseLoadOptionsOrValidate(t *testing.T) {
	t.Parallel()
	loader := MakeLoader(WithEnv(map[string]string{"APP_HOST": "env", "APP_TYPO": "x"}))
	handle := loader.Register[manifestOnlyConfig]("app")
	got, err := loaderManifestForTest(loader)
	if err != nil || len(got) != 1 || len(got[0].Variables[0].Default.Text) != 0 {
		t.Fatalf("manifest: %v, %v", got, err)
	}

	invalidOptions := MakeLoader(nil, WithEnv(nil), WithEnv(nil))
	invalidOptions.Register[manifestOnlyConfig]("app")
	if _, err := loaderManifestForTest(invalidOptions); err != nil {
		t.Fatalf("load options affected manifest: %v", err)
	}

	if _, err := handle.Value(); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("handle: %v", err)
	}
}

func TestLoaderManifestKeepsDefaultsSeparateFromLoadedValues(t *testing.T) {
	t.Parallel()
	loader := MakeLoader(WithEnv(map[string]string{"APP_ITEMS": `["loaded"]`}))
	handle := loader.Register[schemaNested]("app")
	before, err := loaderManifestForTest(loader)
	if err != nil {
		t.Fatal(err)
	}
	loader.Register[struct{}]("empty")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	cfg, err := handle.Value()
	if err != nil || len(cfg.Items) != 1 || cfg.Items[0] != "loaded" {
		t.Fatalf("loaded: %+v, %v", cfg, err)
	}

	cfg.Items[0] = "mutated"
	after, err := loaderManifestForTest(loader)
	if err != nil || len(after) != 2 || !reflect.DeepEqual(before[0], after[0]) {
		t.Fatalf("manifest changed: %v, %v", after, err)
	}

	after[0].Variables[0].Name = "MUTATED"
	again, err := loaderManifestForTest(loader)
	if err != nil || !reflect.DeepEqual(before[0], again[0]) {
		t.Fatalf("manifest shares result storage: %v, %v", again, err)
	}

	cfg, err = handle.Value()
	if err != nil || cfg.Items[0] != "mutated" {
		t.Fatalf("manifest changed loaded config: %+v, %v", cfg, err)
	}
}

func TestLoaderManifestRejectsDeclarationsAndConflictsBeforeDefaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		register func(*Loader)
	}{
		{name: "declaration", register: func(l *Loader) { l.Register[invalidDefaults]("invalid") }},
		{name: "name", register: func(l *Loader) { l.Register[manifestPanicDefaults]("guard", WithPrefix("OTHER_")) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := MakeLoader()
			loader.Register[manifestPanicDefaults]("guard")
			tt.register(loader)
			got, err := loaderManifestForTest(loader)
			if err == nil || got != nil {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

func TestLoaderManifestReportsAllRenderErrorsAndDoesNotPreventLoad(t *testing.T) {
	l := MakeLoader(WithEnv(nil))
	l.Register[struct{}]("good")
	l.Register[brokenTextConfig]("z")
	l.Register[brokenTextConfig]("a")
	r, err := l.Manifest(IncludeDefaults())
	if err != nil || len(r.Configs) != 3 || len(r.Problems) != 2 || r.Problems[0].InstanceName != "a" ||
		r.Problems[1].InstanceName != "z" {
		t.Fatalf("%+v %v", r, err)
	}
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
}

func TestLoaderManifestAfterFailedLoad(t *testing.T) {
	t.Parallel()
	loader := MakeLoader(WithEnv(nil))
	handle := loader.Register[manifestOnlyConfig]("app")
	loadErr := loader.Load()
	if loadErr == nil {
		t.Fatal("expected missing required variable")
	}

	got, err := loaderManifestForTest(loader)
	if err != nil || len(got) != 1 {
		t.Fatalf("manifest: %v, %v", got, err)
	}

	if _, err := handle.Value(); err != loadErr {
		t.Fatalf("load result changed: %v", err)
	}
}

func TestEmptyLoaderManifest(t *testing.T) {
	t.Parallel()
	var loader Loader

	got, err := loaderManifestForTest(&loader)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestLoaderManifestSnapshotsBeforeCallback(t *testing.T) {
	withinDeadline(t, func() {
		loader := MakeLoader(WithEnv(nil))
		handle := loader.Register[manifestSnapshotConfig]("first")
		entered, resume := make(chan struct{}), make(chan struct{})
		var once sync.Once

		manifestDefaultsHook = func() { once.Do(func() { close(entered); <-resume }) }
		defer func() { manifestDefaultsHook = nil }()
		var (
			got         []ConfigManifest
			manifestErr error
		)

		done := make(chan struct{})
		go func() { defer close(done); got, manifestErr = loaderManifestForTest(loader) }()
		<-entered
		loader.Register[struct{}]("second")
		if _, err := handle.Value(); !errors.Is(err, ErrNotLoaded) {
			t.Fatalf("handle: %v", err)
		}

		close(resume)
		<-done
		if manifestErr != nil || len(got) != 1 {
			t.Fatalf("snapshot: %v, %v", got, manifestErr)
		}

		var group sync.WaitGroup

		for range 8 {
			group.Go(func() {
				entries, err := loaderManifestForTest(loader)
				if err != nil || len(entries) != 2 {
					t.Errorf("concurrent manifest: %v, %v", entries, err)
				}
			})
		}

		group.Go(func() {
			if err := loader.Load(); err != nil {
				t.Errorf("load: %v", err)
			}
		})
		group.Wait()
	})
}

func TestLoaderManifestNilOption(t *testing.T) {
	t.Parallel()

	loader := MakeLoader()
	loader.Register[manifestPanicDefaults]("app")

	result, err := loader.Manifest(IncludeDefaults(), nil)
	problem, ok := errors.AsType[*ConfigError](err)
	if !ok || problem.Kind != ErrorDeclaration {
		t.Fatalf("expected declaration error, got %v", err)
	}

	if len(result.Configs) != 0 || len(result.Problems) != 0 {
		t.Fatalf("invalid options returned a partial manifest: %+v", result)
	}

	result, err = loader.Manifest()
	if err != nil || len(result.Configs) != 1 {
		t.Fatalf("invalid options changed loader state: %+v, %v", result, err)
	}
}

func TestManifestSchemaRunsNoUserCode(t *testing.T) {
	l := MakeLoader()
	l.Register[manifestPanicDefaults]("app")
	r, err := l.Manifest()
	if err != nil || len(r.Configs) != 1 || r.Configs[0].Variables[0].Default.State != DefaultNotEvaluated {
		t.Fatalf("schema: %+v %v", r, err)
	}
}

func TestManifestPanicDoesNotChangeLoad(t *testing.T) {
	l := MakeLoader(WithDiagnostics())
	l.Register[manifestPanicDefaults]("app")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic swallowed")
			}
		}()
		_, _ = l.Manifest(IncludeDefaults())
	}()
	if l.Report().State != LoadNotStarted {
		t.Fatal(l.Report())
	}
}

func TestManifestSharedKeyRedaction(t *testing.T) {
	type secretConfig struct {
		Token string `env:"TOKEN,secret,shared"`
	}
	type plainConfig struct {
		Token string `env:"TOKEN,shared"`
	}
	tests := []struct {
		name          string
		isSecretFirst bool
	}{
		{name: "secret first", isSecretFirst: true},
		{name: "secret last"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := MakeLoader()
			if tt.isSecretFirst {
				loader.Register[secretConfig]("first", WithSharedFields())
			}
			loader.Register[plainConfig]("", WithSharedFields())
			loader.Register[plainConfig]("probe")
			if !tt.isSecretFirst {
				loader.Register[secretConfig]("first", WithSharedFields())
			}
			r, err := loader.Manifest(IncludeDefaults())
			if err != nil {
				t.Fatal(err)
			}
			for _, cfg := range r.Configs {
				v := cfg.Variables[0]
				isSecret := v.Name == "TOKEN"
				if v.Secret != isSecret || (v.Default.State == DefaultRedacted) != isSecret || v.FieldPath != "Token" ||
					v.Format != "text" {
					t.Fatal(cfg)
				}
			}
		})
	}

	isolated, err := Manifest[plainConfig]("")
	if err != nil || isolated.Configs[0].Variables[0].Secret {
		t.Fatal(isolated, err)
	}
}

func TestLoadAndManifestRegistrationErrorOrder(t *testing.T) {
	t.Parallel()

	type broken struct {
		Port int `env:"PORT,unknown"`
	}
	loader := MakeLoader(WithEnv(nil), WithEnv(nil))
	loader.Register[broken]("second")
	loader.Register[manifestOnlyConfig]("duplicate")
	loader.Register[broken]("first")
	loader.Register[manifestOnlyConfig]("duplicate")

	type problem struct {
		kind                         ErrorKind
		goType, instance, key, field string
	}
	brokenType := reflect.TypeFor[broken]().PkgPath() + ".broken"
	duplicateType := reflect.TypeFor[manifestOnlyConfig]().PkgPath() + ".manifestOnlyConfig"
	want := []problem{
		{kind: ErrorDeclaration, goType: brokenType, instance: "first", key: "FIRST_PORT", field: "Port"},
		{kind: ErrorDeclaration, goType: brokenType, instance: "second", key: "SECOND_PORT", field: "Port"},
		{kind: ErrorConflict, goType: duplicateType, instance: "duplicate"},
	}
	check := func(t *testing.T, err error, expected []problem) {
		t.Helper()
		var got []problem

		for _, p := range ConfigErrors(err) {
			got = append(got, problem{
				kind:     p.Kind,
				goType:   p.GoType,
				instance: p.InstanceName,
				key:      p.VariableName,
				field:    p.FieldPath,
			})
		}
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("problems = %+v, want %+v", got, expected)
		}
	}
	t.Run("Manifest", func(t *testing.T) {
		_, err := loader.Manifest()
		check(t, err, want)
	})
	t.Run("Load", func(t *testing.T) {
		check(t, loader.Load(), append([]problem{{kind: ErrorDeclaration}}, want...))
	})
}

func TestSnapshotRegistrationIsolation(t *testing.T) {
	loader := MakeLoader(WithEnv(nil))
	loader.Register[snapshotReader]("public", WithSharedFields())
	loader.Register[snapshotReader]("other")
	early, err := loader.Manifest(IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}

	loader.Register[snapshotSecrets]("private", WithSharedFields())
	original := loader.registrations
	snapshot := snapshotRegistrations(original)
	if snapshot[0] == original[0] || snapshot[1] != original[1] || snapshot[2] != original[2] {
		t.Fatal("only the public reader should be copied")
	}

	for i := range 2 {
		if !snapshot[0].fields[i].IsSecret || !snapshot[2].fields[i].IsSecret || original[0].fields[i].IsSecret {
			t.Fatal("sensitivity must propagate only inside the snapshot")
		}
		if early.Configs[1].Variables[i].Default.State != DefaultRendered {
			t.Fatal("the earlier manifest changed")
		}
	}

	sortRegistrations(snapshot)
	if original[0].instanceName != "public" || snapshot[0].instanceName != "other" {
		t.Fatal("sorting must be local to the snapshot")
	}
}

func TestConcurrentRegistrationSnapshots(t *testing.T) {
	const input = "invalid-test-token"

	loader := MakeLoader(WithEnv(map[string]string{"TOKEN": input}))
	loader.Register[snapshotReader]("public", WithSharedFields())
	loader.Register[snapshotSecrets]("private", WithSharedFields())

	var wg sync.WaitGroup

	for i := range 8 {
		wg.Go(func() {
			handle := loader.Register[snapshotReader](fmt.Sprintf("other%d", i))
			if !handle.BelongsTo(loader) {
				if _, err := handle.Value(); !errors.Is(err, ErrRegisteredAfterLoad) {
					t.Errorf("unexpected late registration error: %v", err)
				}
			}
		})
		wg.Go(func() {
			if err := loader.Load(); err == nil || strings.Contains(err.Error(), input) {
				t.Error("expected a redacted parse error")
			}
		})
		wg.Go(func() {
			doc, err := loader.Manifest(IncludeDefaults())
			if err != nil {
				t.Error(err)

				return
			}

			count := 0
			for _, cfg := range doc.Configs {
				for i, v := range cfg.Variables {
					if v.Name != "TOKEN" && v.Name != "KEY" {
						continue
					}
					count++
					if !v.Secret || v.Default.State != DefaultRedacted || len(v.Default.Text) != 0 {
						t.Error("shared default was not redacted")
					}
					cfg.Variables[i].Secret = false
				}
			}
			if count != 4 {
				t.Errorf("expected four shared fields, got %d", count)
			}
		})
	}
	wg.Wait()
}

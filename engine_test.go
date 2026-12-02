package confmaker

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestEngineReport(t *testing.T) {
	cause := errors.New("synthetic-sensitive-input")
	var l *Loader
	e := EngineFunc(func(context.Context, LoadRequest) error {
		r := l.Report()
		if r.State != LoadInProgress || len(r.DetailLevel) != 0 || len(r.Configs) != 0 {
			t.Fatalf("%+v", r)
		}
		return cause
	})
	l = MakeLoader(WithEngine(e))
	if r := l.Report(); r.State != LoadDisabled || len(r.DetailLevel) != 0 {
		t.Fatal(r)
	}
	l = MakeLoader(WithEngine(e), WithDiagnostics())
	l.Register[engineConfig]("service/db")
	if r := l.Report(); r.State != LoadNotStarted || len(r.DetailLevel) != 0 {
		t.Fatal(r)
	}
	if err := l.Load(); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	r := l.Report()
	if r.State != LoadFailed || r.DetailLevel != DetailConfig || len(r.Configs) != 1 || r.Configs[0].InstanceName != "service/db" || len(r.Configs[0].Type) == 0 || r.Configs[0].Status != ConfigFailed || len(r.Configs[0].Prefix) != 0 || len(r.Configs[0].Variables) != 0 {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(fmt.Sprint(r), cause.Error()) {
		t.Fatal("error text leaked")
	}
	r.Configs[0].InstanceName = "mutated"
	if l.Report().Configs[0].InstanceName != "service/db" {
		t.Fatal("shared report")
	}
	builtin := MakeLoader(WithEnv(nil), WithDiagnostics())
	if err := builtin.Load(); err != nil {
		t.Fatal(err)
	}
	if builtin.Report().DetailLevel != DetailField {
		t.Fatal(builtin.Report())
	}
}

func TestEnginePanicReport(t *testing.T) {
	callbacks := 0
	token := new(int)
	e := EngineFunc(func(_ context.Context, r LoadRequest) error {
		if r.Name == "b" {
			panic(token)
		}
		return nil
	})
	l := MakeLoader(WithEngine(e), WithDiagnosticHandler(func(LoadReport) { callbacks++ }))
	for _, n := range []string{"c", "b", "a"} {
		l.Register[engineConfig](n)
	}
	func() {
		defer func() {
			if recover() != token {
				t.Fatal("wrong panic")
			}
		}()
		_ = l.Load()
	}()
	r := l.Report()
	if r.State != LoadPanicked || callbacks != 0 || l.Load() != ErrLoadPanicked {
		t.Fatal(r)
	}
	got := []ConfigStatus{r.Configs[0].Status, r.Configs[1].Status, r.Configs[2].Status}
	if !reflect.DeepEqual(got, []ConfigStatus{ConfigSucceeded, ConfigInterrupted, ConfigNotProcessed}) {
		t.Fatal(got)
	}
}

func TestEngineCallbackPublished(t *testing.T) {
	var l *Loader
	var h *Handle[engineConfig]
	token := new(int)
	l = MakeLoader(WithEngine(EngineFunc(func(context.Context, LoadRequest) error { return nil })), WithDiagnosticHandler(func(r LoadReport) {
		if l.Load() != nil || l.Report().State != LoadSucceeded {
			t.Fatal(r)
		}
		if _, err := h.Value(); err != nil {
			t.Fatal(err)
		}
		panic(token)
	}))
	h = l.Register[engineConfig]("x")
	func() {
		defer func() {
			if recover() != token {
				t.Fatal("wrong panic")
			}
		}()
		_ = l.Load()
	}()
	if l.Load() != nil || l.Report().State != LoadSucceeded {
		t.Fatal(l.Report())
	}
}

func TestEngineManifestUnsupported(t *testing.T) {
	l := MakeLoader(WithEngine(EngineFunc(func(context.Context, LoadRequest) error { t.Fatal("backend called"); return nil })))
	for _, registered := range []bool{false, true} {
		if registered {
			l.Register[cancelDefaults]("x")
		}
		for _, opts := range [][]ManifestOption{nil, {IncludeDefaults()}} {
			r, err := l.Manifest(opts...)
			if !errors.Is(err, ErrManifestUnsupported) || !reflect.DeepEqual(r, ManifestResult{}) {
				t.Fatalf("%+v %v", r, err)
			}
		}
	}
}

type engineConfig struct {
	Port      int `env:"PORT,strange"`
	Validated bool
}

func (c *engineConfig) SetDefaults() { c.Port = 9000 }

func (c *engineConfig) Validate() error {
	c.Validated = true
	if c.Port < 0 {
		return errors.New("invalid port")
	}
	return nil
}

type nilEngine struct{}

func (*nilEngine) Load(context.Context, LoadRequest) error { panic("nil engine called") }

func TestEngineLifecycle(t *testing.T) {
	cause := errors.New("backend failed")
	calls := 0
	e := EngineFunc(func(_ context.Context, r LoadRequest) error {
		calls++
		c := r.Target.(*engineConfig)
		if c.Port != 9000 {
			t.Fatal("missing defaults")
		}
		c.Port = 42
		if r.Name == "bad" {
			return cause
		}
		return nil
	})
	l := MakeLoader(WithEngine(e))
	h := l.Register[engineConfig]("service/db primary")
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
	c, err := h.Value()
	if err != nil || c.Port != 42 || !c.Validated {
		t.Fatalf("%+v %v", c, err)
	}
	if err := l.Load(); err != nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	l = MakeLoader(WithEngine(e))
	h = l.Register[engineConfig]("good")
	l.Register[engineConfig]("bad")
	if err := l.Load(); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	if _, err := h.Value(); !errors.Is(err, cause) {
		t.Fatal(err)
	}
}

func TestEngineRegistration(t *testing.T) {
	calls := 0
	e := EngineFunc(func(context.Context, LoadRequest) error { calls++; return nil })
	for _, kind := range []string{"empty", "duplicate", "scalar"} {
		t.Run(kind, func(t *testing.T) {
			l := MakeLoader(WithEngine(e))
			switch kind {
			case "empty":
				l.Register[engineConfig]("")
			case "duplicate":
				l.Register[engineConfig]("same")
				l.Register[engineConfig]("same")
			case "scalar":
				l.Register[int]("scalar")
			}
			if l.Load() == nil {
				t.Fatal("expected error")
			}
		})
	}
	if calls != 0 {
		t.Fatal(calls)
	}
}

func TestEngineOptions(t *testing.T) {
	e := EngineFunc(func(context.Context, LoadRequest) error { t.Fatal("backend called"); return nil })
	var p *nilEngine
	var f EngineFunc
	cases := [][]LoaderOption{{WithEngine(nil)}, {WithEngine(p)}, {WithEngine(f)}, {WithEngine(e), WithEngine(e)}, {WithEngine(e), WithEnv(nil)}, {WithEnv(nil), WithEngine(e)}, {WithEngine(e), AllowUnknown()}, {AllowUnknown(), WithEngine(e)}}
	for i, opts := range cases {
		l := MakeLoader(opts...)
		if l.Load() == nil {
			t.Fatalf("case %d", i)
		}
	}
	l := MakeLoader(WithEngine(e))
	l.Register[engineConfig]("x", WithPrefix("X_"))
	if l.Load() == nil {
		t.Fatal("prefix accepted")
	}
}

type duplicateIdentityConfig struct{}

var duplicateIdentityCalls int

func (*duplicateIdentityConfig) SetDefaults() { duplicateIdentityCalls++ }

func (*duplicateIdentityConfig) Validate() error { duplicateIdentityCalls++; return nil }

func TestEngineDuplicateIdentityIncludesInvalidDeclarations(t *testing.T) {
	for _, builtin := range []bool{true, false} {
		duplicateIdentityCalls = 0
		opts := []LoaderOption{WithDiagnostics()}
		if builtin {
			opts = append(opts, WithEnv(nil))
		} else {
			opts = append(opts, WithEngine(EngineFunc(func(context.Context, LoadRequest) error { t.Fatal("backend called"); return nil })))
		}
		l := MakeLoader(opts...)
		l.Register[int]("same")
		l.Register[duplicateIdentityConfig]("same")
		err := l.Load()
		if err == nil || !strings.Contains(err.Error(), "same") || duplicateIdentityCalls != 0 {
			t.Fatalf("builtin=%v calls=%d err=%v", builtin, duplicateIdentityCalls, err)
		}
		isFound := false
		for _, p := range l.Report().Problems {
			if p.Kind == ErrorConflict {
				isFound = true
			}
		}
		if !isFound {
			t.Fatal("missing identity conflict", l.Report())
		}
	}
}

type engineValidationConfig struct {
	cause error
}

func (c *engineValidationConfig) Validate() error {
	return c.cause
}

func TestEngineValidationError(t *testing.T) {
	t.Parallel()

	cause := errors.New("invalid configuration")
	calls := 0
	loader := MakeLoader(WithEngine(EngineFunc(func(_ context.Context, req LoadRequest) error {
		calls++
		cfg, isOK := req.Target.(*engineValidationConfig)
		if !isOK {
			t.Fatalf("unexpected target type: %T", req.Target)
		}

		cfg.cause = cause

		return nil
	})))
	handle := loader.Register[engineValidationConfig]("app")

	err := loader.Load()
	if !errors.Is(err, cause) {
		t.Fatalf("validation cause lost: %v", err)
	}

	var problem *ConfigError
	if !errors.As(err, &problem) || problem.Kind != ErrorValidation || problem.InstanceName != "app" {
		t.Fatalf("unexpected validation error: %v", err)
	}

	cfg, err := handle.Value()
	if !errors.Is(err, cause) || cfg.cause != nil {
		t.Fatalf("failed configuration exposed: %+v, %v", cfg, err)
	}

	if err := loader.Load(); !errors.Is(err, cause) || calls != 1 {
		t.Fatalf("load result was not retained: calls=%d, error=%v", calls, err)
	}
}

package confmaker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type contextConfig struct{ Port int }

var contextHook func() error

func (*contextConfig) Validate() error {
	if contextHook != nil {
		return contextHook()
	}
	return nil
}

func TestLoadContextPreCanceled(t *testing.T) {
	calls := 0
	contextHook = func() error { calls++; return nil }
	defer func() { contextHook = nil }()
	l := MakeLoader()
	l.Register[contextConfig]("x")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.LoadContext(ctx); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("%v %d", err, calls)
	}
	if err := l.Load(); err != nil || calls != 1 {
		t.Fatalf("%v %d", err, calls)
	}
}

func TestLoadContextWaiterCanceled(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	contextHook = func() error { close(entered); <-release; return nil }
	defer func() { contextHook = nil }()
	l := MakeLoader()
	h := l.Register[contextConfig]("x")
	result := make(chan error, 1)
	go func() { result <- l.Load() }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.LoadContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		t.Fatalf("owner stopped: %v", err)
	default:
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if _, err := h.Value(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadContextOwnerCanceled(t *testing.T) {
	entered := make(chan struct{})
	calls, callbacks := 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	contextHook = func() error {
		calls++
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	defer func() { contextHook = nil }()
	l := MakeLoader(WithDiagnosticHandler(func(LoadReport) { callbacks++ }))
	h := l.Register[contextConfig]("x")
	result := make(chan error, 1)
	go func() { result <- l.LoadContext(ctx) }()
	<-entered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := l.Load(); !errors.Is(err, context.Canceled) || calls != 1 || callbacks != 1 {
		t.Fatalf("%v %d %d", err, calls, callbacks)
	}
	if _, err := h.Value(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

type cancelDefaults struct{}

var stageCancel context.CancelFunc

func (*cancelDefaults) SetDefaults() { stageCancel() }

type cancelValidation struct{}

func (*cancelValidation) Validate() error { stageCancel(); return nil }

func TestLoadContextPublishedResult(t *testing.T) {
	l := MakeLoader()
	l.Register[contextConfig]("x")
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.LoadContext(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadContext[contextConfig](ctx, "x")
	if !errors.Is(err, context.Canceled) || cfg.Port != 0 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestLoadContextRetainsEarlierErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cause := errors.New("earlier backend error")
	calls := 0
	contextHook = func() error {
		calls++
		if calls == 1 {
			return cause
		}
		cancel()
		return context.Canceled
	}
	defer func() { contextHook = nil }()
	l := MakeLoader(WithDiagnostics())
	for _, n := range []string{"a", "b", "c"} {
		l.Register[contextConfig](n)
	}
	err := l.LoadContext(ctx)
	if !errors.Is(err, cause) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	r := l.Report()
	if r.State != LoadFailed || r.Configs[0].Status != ConfigFailed || r.Configs[1].Status != ConfigInterrupted || r.Configs[2].Status != ConfigNotProcessed {
		t.Fatalf("%+v", r)
	}
}

func TestLoadContextBuiltinCanceledBeforeValidate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stageCancel = cancel
	l := MakeLoader(WithEnv(nil), WithDiagnostics())
	h := l.Register[cancelDefaults]("a")
	l.Register[struct{}]("b")
	if err := l.LoadContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := h.Value(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if l.Report().State != LoadFailed {
		t.Fatal(l.Report())
	}
}

func TestLoadContextCancellationReportBoundaries(t *testing.T) {
	for _, isBuiltin := range []bool{false, true} {
		for _, stage := range []string{"defaults", "validation"} {
			t.Run(fmt.Sprintf("builtin=%v/%s", isBuiltin, stage), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				stageCancel = cancel
				opts := []LoaderOption{WithDiagnostics()}
				if isBuiltin {
					opts = append(opts, WithEnv(nil))
				} else {
				}
				l := MakeLoader(opts...)
				if stage == "defaults" {
					l.Register[cancelDefaults]("a")
				} else {
					l.Register[cancelValidation]("a")
				}
				l.Register[struct{}]("b")
				if err := l.LoadContext(ctx); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				want := ConfigInterrupted
				if stage == "validation" {
					want = ConfigSucceeded
				}
				r := l.Report()
				if r.Configs[0].Status != want || r.Configs[1].Status != ConfigNotProcessed {
					t.Fatalf("%+v", r)
				}
			})
		}
	}
}

type cancelText string

func (v *cancelText) UnmarshalText(raw []byte) error {
	*v = cancelText(raw)
	stageCancel()
	return nil
}

type cancelTextConfig struct {
	Value cancelText `env:"VALUE"`
	Next  cancelText `env:"NEXT"`
}

var errUnexpectedTextValidation = errors.New("Validate must not run after decoder cancellation")

func (*cancelTextConfig) Validate() error {
	return errUnexpectedTextValidation
}

func TestLoadContextCanceledDuringUnmarshalText(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	previousCancel := stageCancel
	t.Cleanup(func() { stageCancel = previousCancel })
	decodeCalls := 0
	stageCancel = func() {
		decodeCalls++
		cancel()
	}

	loader := MakeLoader(WithDiagnostics(), WithEnv(map[string]string{
		"APP_VALUE": "decoded",
		"APP_NEXT":  "must be skipped",
	}))
	handle := loader.Register[cancelTextConfig]("app")
	loader.Register[cancelTextConfig]("later")

	err := loader.LoadContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("LoadContext error = %v, want context.Canceled", err)
	}
	if count := strings.Count(err.Error(), context.Canceled.Error()); count != 1 {
		t.Fatalf("cancellation reported %d times: %v", count, err)
	}
	report := loader.Report()
	if len(report.Configs) != 2 || report.Configs[0].InstanceName != "app" || report.Configs[0].Status != ConfigInterrupted || report.Configs[1].Status != ConfigNotProcessed {
		t.Fatalf("unexpected configuration diagnostics: %+v", report)
	}
	fields := report.Configs[0].Variables
	if len(fields) != 2 ||
		fields[0].Name != "APP_VALUE" || fields[0].Status != VariableSucceeded || fields[0].Source != SourceEnv ||
		fields[1].Name != "APP_NEXT" || fields[1].Status != VariableNotProcessed || fields[1].Source != SourceUnknown {
		t.Fatalf("unexpected field diagnostics: %+v", fields)
	}
	if errors.Is(err, errUnexpectedTextValidation) {
		t.Fatalf("Validate ran after decoder cancellation: %v", err)
	}
	if decodeCalls != 1 {
		t.Fatalf("decoder calls = %d, want 1", decodeCalls)
	}

	cfg, err := handle.Value()
	if !errors.Is(err, context.Canceled) || cfg != (cancelTextConfig{}) {
		t.Fatalf("Value = %+v, %v; want zero config and context.Canceled", cfg, err)
	}
	if err := loader.Load(); !errors.Is(err, context.Canceled) || decodeCalls != 1 {
		t.Fatalf("repeated Load = %v, decoder calls = %d; want cancellation without retry", err, decodeCalls)
	}
}

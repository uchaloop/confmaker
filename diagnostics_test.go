package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var diagnosticValidationEntered, diagnosticValidationRelease chan struct{}

var diagnosticDefaultsCalls int

type diagnosticConfig struct {
	Default  int    `env:"DEFAULT"`
	IsZero   bool   `env:"ZERO"`
	Input    int    `env:"INPUT"`
	Required string `env:"REQUIRED,required"`
	Empty    string `env:"EMPTY,nonempty"`
}

type diagnosticValidation struct {
	Token string `env:"TOKEN,secret"`
}

type diagnosticWaitConfig struct{}

type diagnosticPanics struct{}

type diagnosticDefaultsConfig struct{}

type panicField string

func (c *diagnosticConfig) SetDefaults() { c.Default = 7 }

func (diagnosticValidation) Validate() error { return errors.New("private-validation-value") }

func (diagnosticWaitConfig) Validate() error {
	close(diagnosticValidationEntered)
	<-diagnosticValidationRelease

	return nil
}

func (diagnosticPanics) Validate() error { panic("original panic") }

func (*diagnosticDefaultsConfig) SetDefaults() { diagnosticDefaultsCalls++ }

func (*panicField) UnmarshalText([]byte) error { panic("decode") }

func TestDiagnosticSourcesAndErrors(t *testing.T) {
	loader := MakeLoader(
		WithDiagnostics(),
		WithEnv(map[string]string{"APP_INPUT": "private-invalid-value", "APP_EMPTY": ""}),
	)
	loader.Register[diagnosticConfig]("app")

	err := loader.Load()
	if err == nil {
		t.Fatal("expected load error")
	}

	report := loader.Report()
	if report.State != LoadFailed || len(report.Configs) != 1 || len(report.Problems) != 3 {
		t.Fatal(report)
	}

	config := report.Configs[0]
	if config.Status != ConfigFailed {
		t.Fatal(config)
	}

	sources := map[string]ValueSource{
		"APP_DEFAULT":  SourceDefault,
		"APP_ZERO":     SourceZero,
		"APP_INPUT":    SourceEnv,
		"APP_REQUIRED": SourceMissing,
		"APP_EMPTY":    SourceEnv,
	}
	for _, field := range config.Variables {
		if field.Source != sources[field.Name] {
			t.Fatal(field)
		}

		expectedStatus := VariableSucceeded
		if field.Name == "APP_INPUT" || field.Name == "APP_REQUIRED" || field.Name == "APP_EMPTY" {
			expectedStatus = VariableFailed
		}

		if field.Status != expectedStatus {
			t.Fatal(field)
		}
	}

	if strings.Contains(fmt.Sprintf("%+v", report), "private-invalid-value") {
		t.Fatal("value leaked")
	}

	report.Configs[0].Variables[0].Name = "changed"
	report.Problems[0].Kind = "changed"
	if reflect.DeepEqual(report, loader.Report()) {
		t.Fatal("report aliases internal data")
	}

	if loader.Load() != err {
		t.Fatal("load error changed")
	}
}

func TestDiagnosticValidation(t *testing.T) {
	var captured LoadReport

	_, err := Load[diagnosticValidation](
		"app",
		WithDiagnosticHandler(func(r LoadReport) { captured = r }),
		WithEnv(map[string]string{"APP_TOKEN": "private-env-value"}),
	)

	report := captured
	if err == nil ||
		report.Configs[0].Status != ConfigFailed ||
		report.Configs[0].Variables[0].Status != VariableSucceeded ||
		report.Problems[0].Kind != ErrorValidation {
		t.Fatal(report, err)
	}

	if p := report.Problems[0]; p.GoType != report.Configs[0].GoType ||
		len(p.GoType) == 0 ||
		p.InstanceName != "app" ||
		len(p.VariableName) != 0 ||
		len(p.FieldPath) != 0 {
		t.Fatal(p)
	}

	if strings.Contains(fmt.Sprintf("%+v", report), "private-") {
		t.Fatal("value leaked")
	}
}

func TestDiagnosticHandlerReadsCompletedLoad(t *testing.T) {
	var (
		loader *Loader
		handle *Handle[struct{}]
	)

	callbackCalls := 0
	loader = MakeLoader(WithDiagnostics(), WithEnv(nil), WithDiagnosticHandler(func(report LoadReport) {
		callbackCalls++
		if report.State != LoadSucceeded || loader.Report().State != LoadSucceeded {
			t.Fatal(report)
		}

		if err := loader.Load(); err != nil {
			t.Fatal(err)
		}

		if _, err := handle.Value(); err != nil {
			t.Fatal(err)
		}

		report.Configs[0].InstanceName = "changed"
	}))
	handle = loader.Register[struct{}]("app")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	if callbackCalls != 1 || loader.Report().Configs[0].InstanceName != "app" {
		t.Fatal(callbackCalls, loader.Report())
	}
}

func TestDiagnosticConflictAndInvalidRegistration(t *testing.T) {
	loader := MakeLoader(WithDiagnostics(), WithEnv(nil))
	loader.Register[diagnosticConfig]("app")
	loader.Register[diagnosticConfig]("app")
	loader.Register[int]("invalid")
	if loader.Load() == nil {
		t.Fatal("expected conflict")
	}

	report := loader.Report()
	if len(report.Configs) != 3 {
		t.Fatal(report)
	}

	for _, c := range report.Configs {
		if c.InstanceName == "invalid" && c.Status != ConfigFailed {
			t.Fatal(c)
		}

		for _, v := range c.Variables {
			if v.Status != VariableNotProcessed || v.Source != SourceUnknown {
				t.Fatal(v)
			}
		}
	}
}

func TestDiagnosticOptions(t *testing.T) {
	tests := [][]LoaderOption{
		{WithDiagnosticHandler(nil)},
		{WithDiagnosticHandler(func(LoadReport) {}), WithDiagnosticHandler(func(LoadReport) {})},
	}

	for _, tt := range tests {
		if p := ConfigErrors(MakeLoader(tt...).Load()); len(p) == 0 || p[0].Kind != ErrorDeclaration {
			t.Fatal(p)
		}
	}
}

func TestDiagnosticConcurrentReaders(t *testing.T) {
	loader := MakeLoader(WithDiagnostics(), WithEnv(nil))
	loader.Register[diagnosticWaitConfig]("app")
	entered, release := make(chan struct{}), make(chan struct{})
	diagnosticValidationEntered, diagnosticValidationRelease = entered, release
	done := make(chan error, 1)
	go func() { done <- loader.Load() }()
	<-entered
	var readers sync.WaitGroup

	for range 8 {
		readers.Go(func() {
			for range 100 {
				if report := loader.Report(); report.State != LoadInProgress || len(report.Configs) != 0 {
					t.Error(report)
				}
			}
		})
	}

	readers.Wait()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if loader.Report().State != LoadSucceeded {
		t.Fatal(loader.Report())
	}
}

func TestDiagnosticPanic(t *testing.T) {
	loader := MakeLoader(
		WithDiagnostics(),
		WithEnv(nil),
		WithDiagnosticHandler(func(LoadReport) { t.Error("handler called after panic") }),
	)
	loader.Register[diagnosticPanics]("app")
	func() {
		defer func() {
			if recover() != "original panic" {
				t.Error("panic changed")
			}
		}()
		_ = loader.Load()
	}()
	if loader.Report().State != LoadPanicked || !errors.Is(loader.Load(), ErrLoadPanicked) {
		t.Fatal(loader.Report())
	}
}

func TestDiagnosticHandlerPanicKeepsResult(t *testing.T) {
	loader := MakeLoader(
		WithDiagnostics(),
		WithEnv(nil),
		WithDiagnosticHandler(func(LoadReport) { panic("handler panic") }),
	)
	func() {
		defer func() {
			if recover() != "handler panic" {
				t.Error("panic changed")
			}
		}()
		_ = loader.Load()
	}()
	if loader.Report().State != LoadSucceeded || loader.Load() != nil {
		t.Fatal(loader.Report())
	}
}

func TestDiagnosticsDoNotRepeatProcessing(t *testing.T) {
	loader := MakeLoader(WithDiagnostics(), WithEnv(nil))
	handle := loader.Register[diagnosticDefaultsConfig]("app")

	if _, err := loaderManifestForTest(loader); err != nil {
		t.Fatal(err)
	}

	if loader.Report().State != LoadNotStarted {
		t.Fatal("manifest collected load report")
	}

	diagnosticDefaultsCalls = 0
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	if _, err := handle.Value(); err != nil {
		t.Fatal(err)
	}

	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	if diagnosticDefaultsCalls != 1 {
		t.Fatal("defaults called", diagnosticDefaultsCalls, "times")
	}
}

func TestDiagnosticsPreserveLoadResult(t *testing.T) {
	env := WithEnv(map[string]string{"APP_REQUIRED": "present", "APP_EMPTY": "present", "APP_INPUT": "42"})
	expected, err := Load[diagnosticConfig]("app", env)
	if err != nil {
		t.Fatal(err)
	}

	var captured LoadReport

	actual, err := Load[diagnosticConfig]("app", env, WithDiagnosticHandler(func(r LoadReport) { captured = r }))
	if err != nil || actual != expected || captured.State != LoadSucceeded {
		t.Fatal(actual, err, captured)
	}
}

func TestDiagnosticPanicPreservesCompletedProblems(t *testing.T) {
	loader := MakeLoader(WithDiagnostics(), WithEnv(nil))
	loader.Register[diagnosticValidation]("first")
	loader.Register[diagnosticPanics]("second")
	func() {
		defer func() { _ = recover() }()

		_ = loader.Load()
	}()

	report := loader.Report()
	if report.State != LoadPanicked || len(report.Problems) != 1 || report.Problems[0].Kind != ErrorValidation {
		t.Fatal(report)
	}
}

func TestDiagnosticHandlerCannotMutatePublishedSlices(t *testing.T) {
	loader := MakeLoader(
		WithEnv(nil),
		WithDiagnostics(),
		WithDiagnosticHandler(func(report LoadReport) {
			report.Configs[0].Variables[0].Name = "changed"
			report.Problems[0].Kind = ErrorConflict
		}),
	)
	loader.Register[diagnosticConfig]("app")

	if err := loader.Load(); err == nil {
		t.Fatal("expected required variable errors")
	}

	report := loader.Report()
	if report.Configs[0].Variables[0].Name != "APP_DEFAULT" || report.Problems[0].Kind != ErrorRequired {
		t.Fatal("handler changed published report", report)
	}
}

func TestLoaderReportStates(t *testing.T) {
	disabled := MakeLoader(WithEnv(nil))
	if disabled.Report().State != LoadDisabled {
		t.Fatal(disabled.Report())
	}
	_ = disabled.Load()
	if disabled.Report().State != LoadDisabled {
		t.Fatal(disabled.Report())
	}
	enabled := MakeLoader(WithEnv(nil), WithDiagnostics(), WithDiagnostics())
	if enabled.Report().State != LoadNotStarted {
		t.Fatal(enabled.Report())
	}
	if err := enabled.Load(); err != nil {
		t.Fatal(err)
	}
	if enabled.Report().State != LoadSucceeded {
		t.Fatal(enabled.Report())
	}
}

func TestLoaderPanicReport(t *testing.T) {
	l := MakeLoader(
		WithEnv(nil),
		WithDiagnostics(),
		WithDiagnosticHandler(func(LoadReport) { t.Error("callback on panic") }),
	)
	l.Register[diagnosticPanics]("app")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic swallowed")
			}
		}()
		_ = l.Load()
	}()
	r := l.Report()
	if r.State != LoadPanicked || r.Configs[0].Status != ConfigInterrupted || !errors.Is(l.Load(), ErrLoadPanicked) {
		t.Fatalf("panic result: %+v", r)
	}
}

func TestDiagnosticCallbackPublication(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var l *Loader

	l = MakeLoader(WithEnv(nil), WithDiagnosticHandler(func(r LoadReport) {
		if r.State != LoadSucceeded || l.Report().State != LoadSucceeded || l.Load() != nil {
			t.Error("result not published")
		}
		close(entered)
		<-release
	}))
	go func() { done <- l.Load() }()
	<-entered
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPanicMarksActiveField(t *testing.T) {
	type config struct {
		A string     `env:"A"`
		B panicField `env:"B"`
		C string     `env:"C"`
	}
	l := MakeLoader(WithEnv(map[string]string{"APP_A": "a", "APP_B": "b"}), WithDiagnostics())
	l.Register[config]("app")
	func() {
		defer func() {
			if recover() != "decode" {
				t.Error("wrong panic")
			}
		}()
		_ = l.Load()
	}()
	r := l.Report()
	v := r.Configs[0].Variables
	if r.Configs[0].Status != ConfigInterrupted ||
		v[0].Status != VariableSucceeded ||
		v[1].Status != VariableInterrupted ||
		v[2].Status != VariableNotProcessed {
		t.Fatal(r)
	}
}

func TestPanicReportPreservesEarlierFieldProblems(t *testing.T) {
	type config struct {
		A int        `env:"A"`
		B panicField `env:"B"`
	}
	l := MakeLoader(WithDiagnostics(), WithEnv(map[string]string{"APP_A": "bad", "APP_B": "panic"}))
	l.Register[config]("app")
	func() { defer func() { _ = recover() }(); _ = l.Load() }()
	r := l.Report()
	if len(r.Problems) != 1 || r.Problems[0].Kind != ErrorParse || r.Problems[0].VariableName != "APP_A" {
		t.Fatalf("lost earlier problem: %+v", r)
	}
	if r.Configs[0].Status != ConfigInterrupted {
		t.Fatalf("interrupted status lost: %+v", r)
	}
}

func TestPanicReportDoesNotOverwriteExecutionStatus(t *testing.T) {
	type untouched struct {
		Value int `env:"VALUE"`
	}
	l := MakeLoader(WithDiagnostics(), WithEnv(map[string]string{"APP_TYPO": "x", "LATER_TYPO": "y"}))
	l.Register[diagnosticPanics]("app")
	l.Register[untouched]("later")
	func() { defer func() { _ = recover() }(); _ = l.Load() }()
	r := l.Report()
	if len(r.Problems) != 0 || r.Configs[0].Status != ConfigInterrupted || r.Configs[1].Status != ConfigNotProcessed {
		t.Fatalf("incorrect panic report: %+v", r)
	}
}

func TestReportReflectsPublishedLoadState(t *testing.T) {
	l := MakeLoader(WithDiagnostics())
	l.mu.Lock()
	l.state = loadActive
	l.mu.Unlock()
	if l.Report().State != LoadInProgress {
		t.Fatal(l.Report())
	}
}

func TestAnonymousDiagnosticsMatchManifest(t *testing.T) {
	type anon = struct {
		Limit int `env:"LIMIT,required"`
	}
	l := MakeLoader(WithEnv(nil), WithDiagnostics())
	l.Register[anon]("worker")
	m, err := l.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if l.Load() == nil {
		t.Fatal("missing required key accepted")
	}
	r := l.Report()
	wantType := m.Configs[0].GoType
	if !strings.Contains(wantType, "Limit int") || !strings.Contains(wantType, "LIMIT,required") ||
		r.Configs[0].GoType != wantType || r.Problems[0] != (LoadProblem{
		Kind:         ErrorRequired,
		GoType:       wantType,
		InstanceName: "worker",
		VariableName: "WORKER_LIMIT",
		FieldPath:    "Limit",
	}) {
		t.Fatal(m, r)
	}
}

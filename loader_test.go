package confmaker

import (
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var loaderDefaultCalls atomic.Int32

var (
	callbackDefaults atomic.Pointer[func()]
	callbackValidate atomic.Pointer[func()]
)

type loaderConfig struct {
	Host string `env:"HOST,nonempty"`
}

type loaderOtherConfig struct {
	Port int `env:"PORT,required"`
}

type callbackConfig struct {
	Host string `env:"HOST"`
}

type lateConfig struct {
	Host string `env:"HOST"`
}

func (*loaderConfig) SetDefaults() { loaderDefaultCalls.Add(1) }

func (*callbackConfig) SetDefaults() {
	if hook := callbackDefaults.Load(); hook != nil {
		(*hook)()
	}
}

func (callbackConfig) Validate() error {
	if hook := callbackValidate.Load(); hook != nil {
		(*hook)()
	}

	return nil
}

func (*lateConfig) SetDefaults() { panic("SetDefaults ran for a late registration") }

func TestValueBeforeLoad(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(nil))
	handle := loader.Register[loaderConfig]("confxloader")

	if _, err := handle.Value(); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("got %v, want ErrNotLoaded", err)
	}
}

func TestRegisterAfterLoad(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(map[string]string{
		"CONFXLOADER_HOST": "db",
	}))
	first := loader.Register[loaderConfig]("confxloader")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	late := loader.Register[loaderOtherConfig]("confxother")
	if _, err := late.Value(); !errors.Is(err, ErrRegisteredAfterLoad) {
		t.Fatalf("got %v, want ErrRegisteredAfterLoad", err)
	}

	if err := loader.Load(); err != nil {
		t.Fatalf("a late registration changed the result: %v", err)
	}

	if cfg, err := first.Value(); err != nil || cfg.Host != "db" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

func TestRegisterRejectsCompletedLoadDuringPreparation(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(nil))
	option := configOption(func(*configSettings) {
		if err := loader.Load(); err != nil {
			t.Fatal(err)
		}
	})

	handle := loader.Register[lateConfig]("late", option)
	checkRejectedRegistration(t, loader, handle, 0)
}

func TestRegisterRejectsActiveLoadDuringPreparation(t *testing.T) {
	loader := MakeLoader(WithEnv(map[string]string{"FIRST_HOST": "db"}))
	first := loader.Register[callbackConfig]("first")
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)

	defaults := func() {
		close(started)
		<-release
	}
	callbackDefaults.Store(&defaults)
	t.Cleanup(func() { callbackDefaults.Store(nil) })

	resume := sync.OnceFunc(func() { close(release) })
	defer resume()

	option := configOption(func(*configSettings) {
		go func() { done <- loader.Load() }()

		select {
		case <-started:
		case err := <-done:
			t.Fatalf("load finished before SetDefaults: %v", err)
		}
	})

	handle := loader.Register[lateConfig]("late", option)
	resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	checkRejectedRegistration(t, loader, handle, 1)
	if cfg, err := first.Value(); err != nil || cfg.Host != "db" {
		t.Fatalf("got %+v, %v, want the original host", cfg, err)
	}
}

func checkRejectedRegistration(t *testing.T, loader *Loader, handle *Handle[lateConfig], wantConfigs int) {
	t.Helper()

	if _, err := handle.Value(); !errors.Is(err, ErrRegisteredAfterLoad) {
		t.Fatalf("got %v, want ErrRegisteredAfterLoad", err)
	}
	if handle.BelongsTo(loader) {
		t.Fatal("rejected handle belongs to the loader")
	}
	if err := loader.Load(); err != nil {
		t.Fatalf("rejected registration changed the load result: %v", err)
	}

	manifest, err := loader.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Configs) != wantConfigs {
		t.Fatalf("got %d registrations, want %d", len(manifest.Configs), wantConfigs)
	}
	for _, cfg := range manifest.Configs {
		if cfg.InstanceName == "late" {
			t.Fatal("rejected registration appeared in the manifest")
		}
	}
}

func TestFailedLoadHandsOutNoValues(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(map[string]string{
		"CONFXLOADER_HOST": "db",
		"CONFXOTHER_PORT":  "eighty",
	}))
	good := loader.Register[loaderConfig]("confxloader")
	loader.Register[loaderOtherConfig]("confxother")

	err := loader.Load()
	if err == nil {
		t.Fatal("expected the load to fail")
	}

	cfg, valueErr := good.Value()
	if !errors.Is(valueErr, err) || cfg != (loaderConfig{}) {
		t.Fatalf("a config that loaded was handed out from a failed set: %+v, %v", cfg, valueErr)
	}
}

func TestLoadRunsOnce(t *testing.T) {
	t.Setenv("CONFXLOADER_HOST", "db")
	loaderDefaultCalls.Store(0)

	loader := MakeLoader()
	handle := loader.Register[loaderConfig]("confxloader")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CONFXLOADER_HOST", "changed")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	cfg, err := handle.Value()
	if err != nil || cfg.Host != "db" || loaderDefaultCalls.Load() != 1 {
		t.Fatalf("got %+v, %v, defaults calls %d", cfg, err, loaderDefaultCalls.Load())
	}
}

func TestLoaderIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(map[string]string{
		"CONFXLOADER_HOST": "db",
	}))
	handle := loader.Register[loaderConfig]("confxloader")

	var wg sync.WaitGroup

	for range 8 {
		wg.Go(func() {
			loader.Register[loaderOtherConfig]("confxother")
			_ = loader.Load()
			_, _ = handle.Value()
		})
	}

	wg.Wait()
}

func TestLoadReportsErrorsFromEveryValidConfig(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(map[string]string{
		"CONFXLOADER_HSOT": "typo",
		"CONFXOTHER_PORT":  "eighty",
	}))
	loader.Register[loaderConfig]("confxloader")
	loader.Register[loaderOtherConfig]("confxother")
	loader.Register[loaderOtherConfig]("")

	err := loader.Load()
	if err == nil {
		t.Fatal("expected the load to fail")
	}

	for _, want := range []string{
		`config "confxloader": required variable "CONFXLOADER_HOST" is not set`,
		`config "confxother": variable "CONFXOTHER_PORT"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("report misses %q:\n%v", want, err)
		}
	}
}

func TestNilLoaderOptionIsReported(t *testing.T) {
	t.Parallel()

	err := MakeLoader(nil, WithEnv(nil)).Load()
	if err == nil || !strings.Contains(err.Error(), "load option must not be nil") {
		t.Fatalf("got %v", err)
	}
}

func TestEmptyLoaderLoads(t *testing.T) {
	t.Parallel()

	if err := MakeLoader().Load(); err != nil {
		t.Fatal(err)
	}

	if err := MakeLoader(WithEnv(nil)).Load(); err != nil {
		t.Fatal(err)
	}
}

func withinDeadline(t *testing.T, run func()) {
	t.Helper()

	isFinished := make(chan struct{})
	go func() {
		defer close(isFinished)
		run()
	}()

	select {
	case <-isFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("the loader deadlocked")
	}
}

func waitForBlockedLoad(t *testing.T) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	buf := make([]byte, 1<<20)
	for time.Now().Before(deadline) {
		stacks := string(buf[:runtime.Stack(buf, true)])
		for goroutine := range strings.SplitSeq(stacks, "\n\n") {
			if strings.Contains(goroutine, "[chan receive") &&
				strings.Contains(goroutine, "confmaker/v3.(*Loader).Load(") {
				return
			}
		}

		runtime.Gosched()
	}

	t.Fatal("no Load started waiting")
}

func TestUserCodeMayUseTheLoaderWhileItLoads(t *testing.T) {
	loader := MakeLoader(WithEnv(map[string]string{"CONFXCALLBACK_HOST": "db"}))
	handle := loader.Register[callbackConfig]("confxcallback")

	var valueErr, lateErr error

	validate := func() {
		_, valueErr = handle.Value()
		_, lateErr = loader.Register[loaderConfig]("confxlate").Value()
	}

	callbackValidate.Store(&validate)
	t.Cleanup(func() { callbackValidate.Store(nil) })

	withinDeadline(t, func() {
		if err := loader.Load(); err != nil {
			t.Error(err)
		}
	})

	if !errors.Is(valueErr, ErrNotLoaded) || !errors.Is(lateErr, ErrRegisteredAfterLoad) {
		t.Fatalf("during load: Value %v, late Register %v", valueErr, lateErr)
	}

	if cfg, err := handle.Value(); err != nil || cfg.Host != "db" {
		t.Fatalf("after load: %+v, %v", cfg, err)
	}
}

func TestConcurrentLoadWaitsForTheResult(t *testing.T) {
	loader := MakeLoader(WithEnv(map[string]string{"CONFXCALLBACK_HOST": "db"}))
	loader.Register[callbackConfig]("confxcallback")

	started, release := make(chan struct{}), make(chan struct{})
	defaults := func() {
		close(started)
		<-release
	}

	callbackDefaults.Store(&defaults)
	t.Cleanup(func() { callbackDefaults.Store(nil) })

	first := make(chan error)
	go func() { first <- loader.Load() }()
	<-started

	second := make(chan error)
	go func() { second <- loader.Load() }()
	waitForBlockedLoad(t)

	select {
	case err := <-second:
		t.Fatalf("a second Load returned before the first finished: %v", err)
	default:
	}

	close(release)
	withinDeadline(t, func() {
		if err1, err2 := <-first, <-second; err1 != nil || err2 != nil {
			t.Errorf("results: %v, %v", err1, err2)
		}
	})
}

func TestPanicDuringLoadFinishesTheLoad(t *testing.T) {
	loader := MakeLoader(WithEnv(nil))
	handle := loader.Register[callbackConfig]("confxcallback")

	started, release := make(chan struct{}), make(chan struct{})
	defaults := func() {
		close(started)
		<-release
		panic("defaults exploded")
	}

	callbackDefaults.Store(&defaults)
	t.Cleanup(func() { callbackDefaults.Store(nil) })

	recovered := make(chan any)
	go func() {
		defer func() { recovered <- recover() }()
		_ = loader.Load()
	}()

	<-started

	waitResult := make(chan error)
	go func() { waitResult <- loader.Load() }()
	waitForBlockedLoad(t)
	close(release)

	withinDeadline(t, func() {
		if <-recovered == nil {
			t.Error("the panic did not reach the Load that ran it")
		}

		if err := <-waitResult; !errors.Is(err, ErrLoadPanicked) {
			t.Errorf("waiting Load: %v", err)
		}

		if err := loader.Load(); !errors.Is(err, ErrLoadPanicked) {
			t.Errorf("Load after the panic: %v", err)
		}

		if _, err := handle.Value(); !errors.Is(err, ErrLoadPanicked) {
			t.Errorf("Value after the panic: %v", err)
		}
	})
}

func TestLateRegisterRunsNoUserCode(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(nil))
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	if _, err := loader.Register[lateConfig]("late").Value(); !errors.Is(err, ErrRegisteredAfterLoad) {
		t.Fatalf("got %v", err)
	}
}

func TestConflictReportDoesNotDependOnRegistrationOrder(t *testing.T) {
	t.Parallel()

	var reports []string

	tests := [][]string{
		{"CONFXA_", "CONFXB_", "CONFXA_", "CONFXB_"},
		{"CONFXB_", "CONFXA_", "CONFXB_", "CONFXA_"},
	}

	for _, tt := range tests {
		loader := MakeLoader(WithEnv(nil))
		for _, prefix := range tt {
			loader.Register[loaderConfig]("confxsame", WithPrefix(prefix))
		}

		err := loader.Load()
		if err == nil {
			t.Fatalf("expected registration errors for order %v", tt)
		}
		reports = append(reports, err.Error())
	}

	if reports[0] != reports[1] {
		t.Fatalf("reports differ:\n%s\n---\n%s", reports[0], reports[1])
	}
}

func TestInvalidRegistrationDoesNotHideOtherConfigs(t *testing.T) {
	t.Parallel()

	loader := MakeLoader(WithEnv(nil))
	loader.Register[loaderConfig]("")
	loader.Register[loaderOtherConfig]("confxother")

	err := loader.Load()
	for _, want := range []string{
		`required variable "HOST" is not set`,
		`required variable "CONFXOTHER_PORT" is not set`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("report misses %q: %v", want, err)
		}
	}
}

func TestReportDoesNotDependOnRegistrationOrder(t *testing.T) {
	t.Parallel()

	adds := []func(*Loader){
		func(l *Loader) { l.Register[loaderOtherConfig]("") },
		func(l *Loader) { l.Register[loaderConfig]("") },
		func(l *Loader) { l.Register[loaderConfig]("Invalid") },
		func(l *Loader) { l.Register[loaderConfig]("app", nil) },
		func(l *Loader) { l.Register[loaderOtherConfig]("confxother") },
	}

	var reports []string

	tests := [][]int{{0, 1, 2, 3, 4}, {4, 3, 2, 1, 0}, {2, 0, 4, 1, 3}}

	for _, tt := range tests {
		loader := MakeLoader(WithEnv(nil))
		for _, i := range tt {
			adds[i](loader)
		}

		err := loader.Load()
		if err == nil {
			t.Fatalf("expected registration errors for order %v", tt)
		}
		reports = append(reports, err.Error())
	}

	for _, report := range reports[1:] {
		if report != reports[0] {
			t.Fatalf("reports differ:\n%s\n---\n%s", reports[0], report)
		}
	}
}

func TestZeroHandle(t *testing.T) {
	t.Parallel()

	var handle Handle[loaderConfig]

	if _, err := handle.Value(); err == nil || !strings.Contains(err.Error(), "belongs to no loader") {
		t.Fatalf("got %v", err)
	}
}

func TestCopiedHandleSharesTypedResult(t *testing.T) {
	type config struct {
		Host string `env:"HOST"`
	}
	loader := MakeLoader(WithEnv(map[string]string{"APP_HOST": "database"}))
	handle := loader.Register[config]("app")
	copied := *handle
	if _, err := copied.Value(); !errors.Is(err, ErrNotLoaded) {
		t.Fatalf("before Load: %v", err)
	}

	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	tests := []*Handle[config]{handle, &copied}

	for _, tt := range tests {
		value, err := tt.Value()
		if err != nil || value.Host != "database" {
			t.Fatalf("after Load: %+v, %v", value, err)
		}
	}
}

func TestHandleRegistrationMetadata(t *testing.T) {
	loader := MakeLoader(WithEnv(nil))
	handle := loader.Register[struct{}]("replica", WithPrefix("READ_"))
	if handle.Name() != "replica" || !handle.BelongsTo(loader) || handle.BelongsTo(MakeLoader()) ||
		handle.BelongsTo(nil) {
		t.Fatal("incorrect metadata")
	}

	var nilHandle *Handle[struct{}]

	if len(nilHandle.Name()) != 0 || nilHandle.BelongsTo(loader) {
		t.Fatal("nil metadata")
	}

	zero := new(Handle[struct{}])
	if len(zero.Name()) != 0 || zero.BelongsTo(loader) {
		t.Fatal("zero metadata")
	}

	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	late := loader.Register[struct{}]("late")
	if late.BelongsTo(loader) {
		t.Fatal("late handle must not appear registered")
	}
}

func TestConflictStopsLoadBeforeDefaults(t *testing.T) {
	loaderDefaultCalls.Store(0)
	loader := MakeLoader(WithEnv(nil))
	loader.Register[loaderConfig]("app")
	loader.Register[loaderConfig]("app")

	if err := loader.Load(); err == nil {
		t.Fatal("expected conflict")
	}

	if loaderDefaultCalls.Load() != 0 {
		t.Fatal("conflict evaluated defaults")
	}
}

func TestHandleValueWithoutOwner(t *testing.T) {
	loader := MakeLoader(WithEnv(nil))
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		handle *Handle[loaderConfig]
		isLate bool
	}{
		{name: "nil", handle: nil},
		{name: "zero", handle: &Handle[loaderConfig]{}},
		{name: "late", handle: loader.Register[loaderConfig]("late"), isLate: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, err := tt.handle.Value()
			if value != (loaderConfig{}) ||
				err == nil ||
				errors.Is(err, ErrRegisteredAfterLoad) != tt.isLate {
				t.Fatalf("unexpected value %v or error %v", value, err)
			}
		})
	}
}

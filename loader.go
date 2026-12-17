package confmaker

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
)

type loaderState int

const (
	registrationOpen loaderState = iota
	loadActive
	loaded
)

var (
	// ErrNotLoaded is returned by [Handle.Value] until [Loader.Load] has finished.
	ErrNotLoaded = errors.New("configuration is not loaded; call Load first")
	// ErrRegisteredAfterLoad is returned by [Handle.Value] for a config added
	// with [Loader.Register] once Load had started.
	ErrRegisteredAfterLoad = errors.New("config registered after Load started; register every config before loading")
)

// ErrLoadPanicked is the result of a load that user code panicked out of. The
// panic itself propagates from the Load call that ran it.
var ErrLoadPanicked = errors.New("configuration loading panicked")

// Loader loads a set of configs together: configs are registered with
// [Loader.Register], loaded with [Loader.Load], and read with [Handle.Value].
//
// A Loader is safe for concurrent use and holds no lock while user code runs:
// SetDefaults, Validate and unmarshalers may call
// Register on that Loader or Value on its handles. They must not call Load
// recursively: it would wait for the load already in progress.
type Loader struct {
	env    envSettings
	envErr error

	mu            sync.Mutex
	state         loaderState
	registrations []*registration
	done          chan struct{}
	err           error
	report        LoadReport
}

// Published registrations and their field descriptors are immutable.
// The fill closure writes only to the value owned by the handle.
type registration struct {
	descriptor
	err      error
	fill     func(context.Context, any, []fieldSpec, environment, *ConfigReport, *LoadReport) error
	rootType reflect.Type
}

// Handle is a config registered with [Loader.Register], read with [Handle.Value]. The
// zero Handle and a nil handle belong to no loader. Value returns zero T and an error for both.
type Handle[T any] struct {
	loader *Loader
	value  *T
	name   string
	err    error
}

// MakeLoader returns an empty [Loader]. opts configure the whole load: [WithEnv],
// [WithDiagnostics] and [WithDiagnosticHandler].
// A nil option is reported by [Loader.Load].
func MakeLoader(opts ...LoaderOption) *Loader {
	l := &Loader{}
	for _, opt := range opts {
		if opt == nil {
			l.envErr = makeConfigError(ErrorDeclaration, "", "", errors.New("a load option must not be nil"))

			continue
		}

		opt.applyEnv(&l.env)
	}

	l.envErr = errors.Join(l.envErr, l.env.diagnosticErr)

	return l
}

func makeDefaults[T any]() any {
	cfg := new(T)
	setDefaults(cfg)

	return cfg
}

// Register registers a struct config of type T and returns its [Handle].
// Names are optional and unique per Go type. A named registration derives its
// default ENV prefix from its name. WithPrefix overrides this prefix.
// Names contain lowercase letters, digits, _ - . and start/end with a letter or digit.
//
// An invalid registration, such as a bad tag, is reported by
// [Loader.Load] or [Loader.Manifest]. Once Load has started, Register
// registers nothing and calls no method of T; the handle's Value returns
// [ErrRegisteredAfterLoad].
func (l *Loader) Register[T any](name string, opts ...ConfigOption) *Handle[T] {
	l.mu.Lock()
	isOpen := l.state == registrationOpen
	l.mu.Unlock()

	if !isOpen {
		return &Handle[T]{err: ErrRegisteredAfterLoad}
	}

	r := &registration{rootType: reflect.TypeFor[T]()}
	r.descriptor, r.err = makeDescriptor[T](name, opts)
	r.err = attributeType(r.goType, r.err)
	value := new(T)
	if r.err == nil {
		r.fill = func(
			ctx context.Context,
			defaults any,
			fields []fieldSpec,
			env environment,
			report *ConfigReport,
			loadReport *LoadReport,
		) error {
			cfg := defaults.(*T)
			var onPanic func(error)

			if loadReport != nil {
				onPanic = func(err error) {
					recordLoadProblems(loadReport, attributeType(r.goType, wrapConfigError(r.instanceName, err)))
				}
			}
			if err := applyAndValidateContext(ctx, cfg, fields, r.instanceName, env, report, onPanic); err != nil {
				return err
			}

			*value = *cfg

			return nil
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.state != registrationOpen {
		return &Handle[T]{err: ErrRegisteredAfterLoad}
	}

	l.registrations = append(l.registrations, r)

	return &Handle[T]{loader: l, value: value, name: name}
}

// Load checks loader options, registration declarations and conflicts together.
// Any error at this stage stops loading before ENV lookup, SetDefaults, decoding
// or Validate. With valid declarations, Load collects field errors and runs
// Validate for each configuration whose fields decoded successfully.
// A configured diagnostic handler receives the final report on success or error.
//
// Load runs once. Calling it again returns the same error, or nil, without
// reading the environment again; a call made while another goroutine loads waits
// for that result. If user code panics during the load, the panic propagates from
// the Load that ran it, and later calls return an error.
func (l *Loader) Load() error { return l.LoadContext(context.Background()) }

// LoadContext starts the one-shot load or waits for its published result.
// The initiating context controls loading; a waiter's cancellation only stops
// that wait. Cancellation after starting is final. Cancellation before starting
// leaves the loader available. Published results take precedence over cancellation.
// User methods run synchronously and cannot be forcibly interrupted. ctx must not be nil.
func (l *Loader) LoadContext(ctx context.Context) error {
	if ctx == nil {
		panic("nil context")
	}
	l.mu.Lock()
	switch l.state {
	case loaded:
		defer l.mu.Unlock()

		return l.err
	case loadActive:
		done := l.done
		l.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}

		l.mu.Lock()
		defer l.mu.Unlock()

		if l.state == loaded {
			return l.err
		}

		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		l.mu.Unlock()

		return err
	}

	l.state = loadActive
	l.done = make(chan struct{})
	registrations := l.registrations
	l.mu.Unlock()

	registrations = snapshotRegistrations(registrations)
	sortRegistrations(registrations)

	var (
		report      *LoadReport
		err         error
		isCompleted bool
	)

	if l.env.isDiagnosticsEnabled {
		report = makeLoadReport(registrations)
	}

	defer func() {
		if !isCompleted {
			err = ErrLoadPanicked
		}
		if report != nil {
			setLoadReportState(report, err, isCompleted)
		}

		l.mu.Lock()
		l.err = err
		l.state = loaded
		if report != nil {
			l.report = *report
		}

		close(l.done)
		l.mu.Unlock()

		if report != nil && isCompleted && l.env.diagnosticHandler != nil {
			l.env.diagnosticHandler(cloneLoadReport(*report))
		}
	}()

	err = l.load(ctx, registrations, report)
	if cause := ctx.Err(); cause != nil && !errors.Is(err, cause) {
		err = errors.Join(err, cause)
	}
	isCompleted = true

	return err
}

func (l *Loader) load(ctx context.Context, registrations []*registration, report *LoadReport) error {
	var errs []error

	if report != nil {
		defer func() {
			for _, err := range errs {
				recordLoadProblems(report, err)
			}
		}()
	}

	if l.envErr != nil {
		errs = append(errs, l.envErr)
	}

	if l.env.isEnvRepeated {
		errs = append(errs, makeConfigError(
			ErrorDeclaration,
			"",
			"",
			errors.New("WithEnv is given more than once; pass one complete environment"),
		))
	}

	errs = appendRegistrationErrors(errs, registrations, report)
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	env := l.env.env
	if env == nil {
		env = osEnvironment(registrations)
	}

	configs := make([]any, len(registrations))
	for i, registration := range registrations {
		if ctx.Err() != nil {
			return errors.Join(errs...)
		}
		if report != nil {
			report.Configs[i].Status = ConfigInterrupted
		}
		configs[i] = registration.defaults()
		if ctx.Err() != nil {
			return errors.Join(errs...)
		}
		if report != nil {
			report.Configs[i].Status = ConfigNotProcessed
		}
	}

	for i, registration := range registrations {
		if ctx.Err() != nil {
			return errors.Join(errs...)
		}
		var configReport *ConfigReport

		if report != nil {
			configReport = &report.Configs[i]
			configReport.Status = ConfigInterrupted
		}

		err := registration.fill(ctx, configs[i], registration.fields, env, configReport, report)
		err = attributeType(registration.goType, err)
		setConfigReportStatus(configReport, ctx, err)

		if err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func sortRegistrations(registrations []*registration) {
	slices.SortStableFunc(registrations, func(a, b *registration) int {
		return cmp.Or(
			cmp.Compare(a.instanceName, b.instanceName),
			cmp.Compare(a.prefix, b.prefix),
			cmp.Compare(a.goType, b.goType),
			cmp.Compare(errorText(a.err), errorText(b.err)),
		)
	})
}

func errorText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// Load loads one config of type T, as a [Loader] with a single registration would.
// By default, an empty name reads base ENV keys and a nonempty name supplies
// the instance prefix. [WithPrefix] overrides the prefix in either case.
// Only declared keys are read.
// On error Load returns the zero T.
//
//	cfg, err := confmaker.Load[store.Config]("store")
//	cfg, err := confmaker.Load[store.Config]("replica", confmaker.WithEnv(vars))
func Load[T any](name string, opts ...LoadOption) (T, error) {
	return LoadContext[T](context.Background(), name, opts...)
}

// LoadContext loads one configuration with the cancellation rules of Loader.LoadContext.
// It returns zero T on error. ctx must not be nil.
func LoadContext[T any](ctx context.Context, name string, opts ...LoadOption) (T, error) {
	var (
		configOpts []ConfigOption
		envOpts    []LoaderOption
	)

	for _, opt := range opts {
		switch opt := opt.(type) {
		case ConfigOption:
			configOpts = append(configOpts, opt)
		case LoaderOption:
			envOpts = append(envOpts, opt)
		default:
			envOpts = append(envOpts, nil)
		}
	}

	loader := MakeLoader(envOpts...)
	handle := loader.Register[T](name, configOpts...)

	if err := loader.LoadContext(ctx); err != nil {
		var cfg T

		return cfg, err
	}

	return handle.Value()
}

// Name returns the original registration name, including an empty name.
// A nil or zero handle has no name.
func (h *Handle[T]) Name() string {
	if h == nil {
		return ""
	}

	return h.name
}

// BelongsTo reports whether this handle was registered with loader. Nil, zero
// and rejected late handles belong to no loader. This does not load or validate.
func (h *Handle[T]) BelongsTo(loader *Loader) bool {
	return h != nil && loader != nil && h.loader == loader
}

// Value returns the loaded config, or an error:
//
//   - [ErrNotLoaded] until [Loader.Load] has finished;
//   - the error Load returned, when any config of the set failed - even if this
//     config loaded on its own;
//   - [ErrRegisteredAfterLoad] for a config added once Load had started.
//
// A nil or zero handle returns the zero value of T and an error.
// The struct is returned by value, but maps, slices and pointers inside it are
// shared by every caller. Treat a loaded config as read-only.
func (h *Handle[T]) Value() (T, error) {
	var cfg T

	if h != nil && h.err != nil {
		return cfg, h.err
	}
	if h == nil || h.loader == nil {
		return cfg, errors.New("handle belongs to no loader; get one from Loader.Register")
	}

	h.loader.mu.Lock()
	defer h.loader.mu.Unlock()

	switch {
	case h.loader.state != loaded:
		return cfg, ErrNotLoaded
	case h.loader.err != nil:
		return cfg, h.loader.err
	}

	return *h.value, nil
}

func setDefaults[T any](cfg *T) {
	if d, isOK := any(cfg).(interface{ SetDefaults() }); isOK {
		d.SetDefaults()
	}
}

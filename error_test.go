package confmaker

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

var errValidationCause = errors.New("invalid pool size")

type structuredValidationConfig struct{}

func (structuredValidationConfig) Validate() error { return fmt.Errorf("pool: %w", errValidationCause) }

func TestStructuredLoadErrors(t *testing.T) {
	_, err := Load[struct {
		Required string `env:"REQUIRED,required"`
		Empty    string `env:"EMPTY,nonempty"`
		Pool     struct {
			Size int `env:"SIZE"`
		} `env:"prefix=POOL_"`
	}]("app", WithEnv(map[string]string{
		"APP_EMPTY": "", "APP_POOL_SIZE": "bad", "APP_UNKNOWN": "ignored-value",
	}))
	problems := ConfigErrors(fmt.Errorf("startup: %w", err))
	wantKinds := []ErrorKind{ErrorRequired, ErrorEmpty, ErrorParse}
	if len(problems) != len(wantKinds) {
		t.Fatalf("problems: %#v; %v", problems, err)
	}

	for i, kind := range wantKinds {
		if problems[i].Kind != kind {
			t.Fatalf("problem %d: %+v", i, problems[i])
		}
	}

	for _, problem := range problems {
		if problem.InstanceName != "app" || len(problem.VariableName) == 0 || len(problem.FieldPath) == 0 {
			t.Fatalf("missing context: %#v", problem)
		}
	}

	if problems[2].FieldPath != "Pool.Size" || problems[2].VariableName != "APP_POOL_SIZE" {
		t.Fatalf("nested context: %#v", problems[2])
	}

	first, ok := errors.AsType[*ConfigError](err)
	if !ok || first != problems[0] {
		t.Fatal("errors.AsType does not find first problem")
	}
}

func TestStructuredValidationCause(t *testing.T) {
	_, err := Load[structuredValidationConfig]("app", WithEnv(nil))
	problems := ConfigErrors(err)
	if len(problems) != 1 || problems[0].Kind != ErrorValidation || problems[0].InstanceName != "app" {
		t.Fatalf("validation: %v, %#v", err, problems)
	}

	if !errors.Is(err, errValidationCause) {
		t.Fatal("validation cause lost")
	}

	if len(problems[0].VariableName) != 0 || len(problems[0].FieldPath) != 0 {
		t.Fatal("invented validation field")
	}
}

func TestStructuredDeclarationsAndConflicts(t *testing.T) {
	_, err := singleManifestForTest[struct {
		One string `env:"ONE,unsupported"`
		Two string `env:"TWO,unknown"`
	}]("app")
	problems := ConfigErrors(err)
	if len(problems) != 2 {
		t.Fatalf("schema: %v", err)
	}

	for i, field := range []string{"One", "Two"} {
		if problems[i].Kind != ErrorDeclaration || problems[i].FieldPath != field || problems[i].InstanceName != "app" {
			t.Fatalf("schema context: %#v", problems[i])
		}
	}

	_, err = singleManifestForTest[struct {
		One string `env:"VALUE"`
		Two string `env:"VALUE"`
	}]("app")
	problems = ConfigErrors(err)
	if len(problems) != 1 || problems[0].Kind != ErrorConflict || problems[0].VariableName != "APP_VALUE" {
		t.Fatalf("collision: %v", err)
	}

	loader := MakeLoader()
	loader.Register[struct{}]("app")
	loader.Register[struct{}]("app")
	_, err = loaderManifestForTest(loader)
	problems = ConfigErrors(err)
	if len(problems) != 1 {
		t.Fatalf("registration conflicts: %v", err)
	}

	for _, problem := range problems {
		if problem.Kind != ErrorConflict {
			t.Fatalf("conflict: %#v", problem)
		}
	}

	_, err = singleManifestForTest[int]("app")
	problems = ConfigErrors(err)
	if len(problems) != 1 || problems[0].Kind != ErrorDeclaration || problems[0].InstanceName != "app" {
		t.Fatalf("type: %v", err)
	}
}

func TestConfigErrorsTraversal(t *testing.T) {
	first := &ConfigError{Kind: ErrorRequired}
	second := &ConfigError{Kind: ErrorEmpty}
	tree := fmt.Errorf("outer: %w", errors.Join(first, fmt.Errorf("nested: %w", second), first))
	if got := ConfigErrors(tree); !reflect.DeepEqual(got, []*ConfigError{first, second, first}) {
		t.Fatalf("order: %#v", got)
	}

	if ConfigErrors(nil) != nil || ConfigErrors(errors.New("ordinary")) != nil {
		t.Fatal("unexpected problems")
	}
}

func TestStructuredParseCauseAndSecret(t *testing.T) {
	errPrivateValue := errors.New("private value")
	field := fieldSpec{Name: "APP_TOKEN", Type: "token", field: "Token"}
	err := wrapConfigError("app", describeParseError(field, errPrivateValue))
	if !errors.Is(err, errPrivateValue) {
		t.Fatal("ordinary parse cause lost")
	}

	field.IsSecret = true
	err = wrapConfigError("app", describeParseError(field, errPrivateValue))
	if errors.Is(err, errPrivateValue) {
		t.Fatal("secret parse cause exposed")
	}

	problems := ConfigErrors(err)
	if len(problems) != 1 || problems[0].Kind != ErrorParse || problems[0].InstanceName != "app" {
		t.Fatalf("secret context: %v", err)
	}

	for current := err; current != nil; current = errors.Unwrap(current) {
		if current.Error() == errPrivateValue.Error() {
			t.Fatal("secret in error chain")
		}
	}
}

func TestStructuredDefaultRender(t *testing.T) {
	r, err := Manifest[brokenTextConfig]("app", IncludeDefaults())
	if err != nil ||
		len(r.Problems) != 1 ||
		r.Problems[0].Kind != ErrorDefaultRender ||
		r.Problems[0].FieldPath != "Value" ||
		r.Problems[0].InstanceName != "app" {
		t.Fatalf("%+v %v", r, err)
	}
}

func ExampleConfigErrors() {
	_, err := Load[struct {
		URL string `env:"URL,nonempty"`
	}]("api", WithEnv(map[string]string{}))
	for _, problem := range ConfigErrors(err) {
		fmt.Println(problem.Kind, problem.InstanceName, problem.VariableName, problem.FieldPath)
	}
	// Output: required api API_URL URL
}

func TestStructuredLoadOptions(t *testing.T) {
	loader := MakeLoader(nil, WithEnv(map[string]string{}), WithEnv(map[string]string{}))
	problems := ConfigErrors(loader.Load())
	if len(problems) != 2 {
		t.Fatalf("options: %#v", problems)
	}

	for _, problem := range problems {
		if problem.Kind != ErrorDeclaration || len(problem.InstanceName) != 0 {
			t.Fatalf("option context: %#v", problem)
		}
	}
}

func TestScalarParseErrorsPreserveCause(t *testing.T) {
	tests := []struct {
		name    string
		target  reflect.Type
		raw     string
		cause   error
		message string
	}{
		{
			name:    "bool",
			target:  reflect.TypeFor[bool](),
			raw:     "bad",
			cause:   strconv.ErrSyntax,
			message: `"bad" is not a boolean`,
		},
		{
			name:    "int syntax",
			target:  reflect.TypeFor[int8](),
			raw:     "bad",
			cause:   strconv.ErrSyntax,
			message: `"bad" is not int8`,
		},
		{
			name:    "int range",
			target:  reflect.TypeFor[int8](),
			raw:     "128",
			cause:   strconv.ErrRange,
			message: `"128" is not int8`,
		},
		{
			name:    "uint syntax",
			target:  reflect.TypeFor[uint8](),
			raw:     "-1",
			cause:   strconv.ErrSyntax,
			message: `"-1" is not uint8`,
		},
		{
			name:    "uint range",
			target:  reflect.TypeFor[uint8](),
			raw:     "256",
			cause:   strconv.ErrRange,
			message: `"256" is not uint8`,
		},
		{
			name:    "float syntax",
			target:  reflect.TypeFor[float32](),
			raw:     "bad",
			cause:   strconv.ErrSyntax,
			message: `"bad" is not float32`,
		},
		{
			name:    "float range",
			target:  reflect.TypeFor[float32](),
			raw:     "1e100",
			cause:   strconv.ErrRange,
			message: `"1e100" is not float32`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parse, err := scalarParser(tt.target)
			if err != nil {
				t.Fatal(err)
			}

			err = parse(reflect.New(tt.target).Elem(), tt.raw)
			numberError, ok := errors.AsType[*strconv.NumError](err)
			if err == nil ||
				err.Error() != tt.message ||
				!errors.Is(err, tt.cause) ||
				!ok ||
				numberError.Num != tt.raw {
				t.Fatalf("message or cause lost: %v", err)
			}

			secretError := describeParseError(
				fieldSpec{Name: "APP_SECRET", Type: tt.target.String(), IsSecret: true},
				err,
			)
			_, isExposed := errors.AsType[*strconv.NumError](secretError)
			if isExposed || errors.Is(secretError, tt.cause) ||
				strings.Contains(secretError.Error(), tt.raw) {
				t.Fatalf("secret cause exposed: %v", secretError)
			}
		})
	}
}

func TestDurationParseErrorPreservesCause(t *testing.T) {
	err := parseDuration(reflect.New(reflect.TypeFor[time.Duration]()).Elem(), "bad")
	if err == nil || err.Error() != `"bad" is not a duration such as "30s" or "5m"` {
		t.Fatalf("message: %v", err)
	}

	cause := errors.Unwrap(err)
	_, expected := time.ParseDuration("bad")
	if cause == nil || cause.Error() != expected.Error() {
		t.Fatalf("cause: %v", cause)
	}
}

func TestLoadPreservesCollectionParseCauses(t *testing.T) {
	_, err := Load[struct {
		Values []int8           `env:"VALUES"`
		Limits map[string]uint8 `env:"LIMITS"`
	}]("app", WithEnv(map[string]string{"APP_VALUES": "128", "APP_LIMITS": "max:bad"}))
	problems := ConfigErrors(err)
	if len(problems) != 2 {
		t.Fatalf("problems: %v", err)
	}

	for _, problem := range problems {
		if problem.Kind != ErrorParse || problem.InstanceName != "app" {
			t.Fatal(problem)
		}
	}
}

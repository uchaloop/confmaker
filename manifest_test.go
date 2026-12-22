package confmaker

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/uchaloop/secret/v2"
)

type manifestConfig struct {
	Host string `env:"HOST"`
	Pool struct {
		MaxConns int32 `env:"MAX_CONNS"`
	} `env:"prefix=POOL_"`
	Timeout  time.Duration `env:"TIMEOUT"`
	Labels   map[string]string
	Password secret.Secret `env:"PASSWORD,required"`
}

type Embedded struct {
	Shared string `env:"SHARED"`
}

type unexportedEmbedded struct {
	Ignored string `env:"IGNORED"`
}

type manifestV2Config struct {
	Broken   brokenText `env:"BROKEN"`
	Zero     int        `env:"ZERO"`
	Password string     `env:"PASSWORD,secret"`
	Good     string     `env:"GOOD"`
}

type emptyRendered int

type emptyRenderedConfig struct {
	Value emptyRendered `env:"VALUE"`
}

func (c *manifestConfig) SetDefaults() {
	c.Pool.MaxConns = 2
	c.Timeout = 30 * time.Second
}

func (c *manifestV2Config) SetDefaults() {
	c.Broken = 1
	c.Password = "do-not-disclose"
	c.Good = "hello"
}

func (*emptyRendered) UnmarshalText([]byte) error { return nil }

func (emptyRendered) MarshalText() ([]byte, error) { return []byte{}, nil }

func (c *emptyRenderedConfig) SetDefaults() { c.Value = 1 }

func manifested[T any](t *testing.T, name string, opts ...ConfigOption) []Variable {
	t.Helper()

	variables, err := singleManifestForTest[T](name, opts...)
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}

	return variables
}

func bindError[T any](t *testing.T) error {
	t.Helper()

	if _, err := singleManifestForTest[T]("confxapp"); err != nil {
		return err
	}

	t.Fatal("expected the declaration to be rejected")

	return nil
}

func names(variables []Variable) []string {
	out := make([]string, 0, len(variables))
	for _, variable := range variables {
		out = append(out, variable.Name)
	}

	return out
}

func TestManifestListsVariablesInDeclarationOrder(t *testing.T) {
	got := names(manifested[manifestConfig](t, "confxservice"))

	want := []string{
		"CONFXSERVICE_HOST", "CONFXSERVICE_POOL_MAX_CONNS", "CONFXSERVICE_TIMEOUT", "CONFXSERVICE_PASSWORD",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	for i, name := range want {
		if got[i] != name {
			t.Errorf("variable %d = %q, want %q", i, got[i], name)
		}
	}
}

func TestManifestReportsFieldMetadata(t *testing.T) {
	byName := make(map[string]Variable)
	for _, variable := range manifested[manifestConfig](t, "confxservice") {
		byName[variable.Name] = variable
	}

	pool := byName["CONFXSERVICE_POOL_MAX_CONNS"]
	if pool.Default.Text != "2" || pool.Default.State != DefaultRendered {
		t.Errorf("the default from SetDefaults was not reported: %+v", pool)
	}

	if pool.Type != "int32" {
		t.Errorf("type = %q, want int32", pool.Type)
	}

	if timeout := byName["CONFXSERVICE_TIMEOUT"]; timeout.Default.Text != "30s" {
		t.Errorf("timeout default = %q, want 30s", timeout.Default.Text)
	}

	if host := byName["CONFXSERVICE_HOST"]; (host.Default.State == DefaultRendered) || host.Required || host.Secret {
		t.Errorf("a plain field without a default was misreported: %+v", host)
	}

	password := byName["CONFXSERVICE_PASSWORD"]
	if !password.Required || password.NotEmpty || !password.Secret {
		t.Errorf("the secret is not reported as required, possibly empty, and secret: %+v", password)
	}
}

func TestManifestSeparatesRequireFromNotEmpty(t *testing.T) {
	want := map[string][2]bool{
		"CONFXAPP_OPTIONAL":  {false, false},
		"CONFXAPP_REQUIRE":   {true, false},
		"CONFXAPP_NOT_EMPTY": {false, true},
	}

	for _, variable := range manifested[struct {
		Optional string `env:"OPTIONAL"`
		Require  string `env:"REQUIRE,required"`
		NotEmpty string `env:"NOT_EMPTY,nonempty"`
	}](t, "confxapp") {
		if got := [2]bool{variable.Required, variable.NotEmpty}; got != want[variable.Name] {
			t.Errorf("%s: Required, NotEmpty = %v, want %v", variable.Name, got, want[variable.Name])
		}
	}
}

func TestManifestHonoursWithPrefix(t *testing.T) {
	got := names(manifested[manifestConfig](t, "confxanalytics", WithPrefix("CONFXREPORTING_")))

	if got[0] != "CONFXREPORTING_HOST" {
		t.Fatalf("first variable = %q, want the overridden prefix", got[0])
	}
}

func TestLoadAcceptsManifestKeys(t *testing.T) {
	t.Parallel()

	env := make(map[string]string)
	for _, variable := range manifested[manifestConfig](t, "confxservice") {
		env[variable.Name] = "1"
	}

	env["CONFXSERVICE_HOST"] = "db:5432"
	env["CONFXSERVICE_TIMEOUT"] = "1s"

	if _, err := Load[manifestConfig]("confxservice", WithEnv(env)); err != nil {
		t.Fatalf("a variable the manifest lists was rejected by Load: %v", err)
	}
}

func TestManifestVariableNamesAndDefaultText(t *testing.T) {
	var out strings.Builder

	for _, variable := range manifested[manifestConfig](t, "confxservice") {
		out.WriteString(variable.Name)
		out.WriteString("=")
		out.WriteString(variable.Default.Text)
		out.WriteString("\n")
	}

	const want = "CONFXSERVICE_HOST=\n" +
		"CONFXSERVICE_POOL_MAX_CONNS=2\n" +
		"CONFXSERVICE_TIMEOUT=30s\n" +
		"CONFXSERVICE_PASSWORD=\n"

	if out.String() != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestManifestOmitsSecretValueFromDefault(t *testing.T) {
	variables := manifested[manifestV2Config](t, "confxapp")
	for _, variable := range variables {
		if variable.Name != "CONFXAPP_PASSWORD" {
			continue
		}
		if !variable.Secret || variable.Default.State != DefaultRedacted || len(variable.Default.Text) != 0 {
			t.Fatal("expected a redacted password default")
		}

		return
	}
	t.Fatal("password field missing from manifest")
}

func TestManifestListsNestedAndEmbeddedFields(t *testing.T) {
	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	got := make(map[string]Variable)
	for _, variable := range manifested[struct {
		Embedded
		unexportedEmbedded
		Host    string        `env:"HOST"`
		Pool    pool          `env:"prefix=POOL_"`
		Pass    secret.Secret `env:"PASSWORD,nonempty"`
		Skipped string
	}](t, "confxapp") {
		got[variable.Name] = variable
	}

	for _, want := range []string{"CONFXAPP_SHARED", "CONFXAPP_HOST", "CONFXAPP_POOL_MAX_CONNS", "CONFXAPP_PASSWORD"} {
		if _, isOK := got[want]; !isOK {
			t.Errorf("the walk did not report %q, got %v", want, keys(got))
		}
	}

	if len(got) != 4 {
		t.Errorf("the walk reported extra variables: %v", keys(got))
	}

	if !got["CONFXAPP_PASSWORD"].Secret || !got["CONFXAPP_PASSWORD"].NotEmpty {
		t.Error("the secret was not reported as secret and required")
	}
}

func TestLoadUsesManifestVariables(t *testing.T) {
	t.Parallel()

	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	type config struct {
		Embedded
		unexportedEmbedded
		Host string `env:"HOST"`
		Pool pool   `env:"prefix=POOL_"`
	}

	env := make(map[string]string)
	for _, variable := range manifested[config](t, "confxapp") {
		env[variable.Name] = "7"
	}

	env["CONFXAPP_HOST"] = "db:5432"
	env["CONFXAPP_SHARED"] = "shared"
	env["CONFXAPP_IGNORED"] = "ignored"

	parsed, err := Load[config]("confxapp", WithEnv(env))
	if err != nil {
		t.Fatalf("fill: %v", err)
	}

	if parsed.Host != "db:5432" || parsed.Shared != "shared" || parsed.Pool.MaxConns != 7 {
		t.Fatalf("a described variable did not fill its field: %+v", parsed)
	}

	if len(parsed.Ignored) != 0 {
		t.Fatal("a field the manifest omits was filled anyway")
	}
}

func TestLoadSkipsIgnoredFields(t *testing.T) {
	t.Parallel()

	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	type config struct {
		Host   string `env:"HOST"`
		Hidden pool   `env:"-"`
	}

	parsed, err := Load[config](
		"confxapp",
		WithEnv(map[string]string{
			"CONFXAPP_HOST":             "db:5432",
			"CONFXAPP_HIDDEN_MAX_CONNS": "2",
		}),
	)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}

	if parsed.Hidden.MaxConns != 0 {
		t.Fatal(`a field marked env:"-" was filled`)
	}

	if got := names(manifested[config](t, "confxapp")); len(got) != 1 || got[0] != "CONFXAPP_HOST" {
		t.Fatalf("manifest = %v, want only APP_HOST", got)
	}
}

func TestManifestIgnoresEnvDefault(t *testing.T) {
	vars := manifested[struct {
		Timeout time.Duration `env:"TIMEOUT" envDefault:"30s"`
	}](t, "app")
	if vars[0].Default.State != DefaultZero {
		t.Fatal(vars)
	}
}

func TestBindRejectsNonStruct(t *testing.T) {
	if err := bindError[*manifestConfig](t); !strings.Contains(err.Error(), "must be a struct") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBindReportsEveryProblemAtOnce(t *testing.T) {
	type pool struct {
		MaxConns int `env:"MAX_CONNS"`
	}

	err := bindError[struct {
		Timeout time.Duration `env:"TIMEOUT,invalid"`
		Pool    *pool         `env:"prefix=POOL_"`
	}](t)
	if !strings.Contains(err.Error(), "Timeout") || !strings.Contains(err.Error(), "Pool") {
		t.Fatalf("only one of two problems was reported: %v", err)
	}
}

func keys(m map[string]Variable) []string {
	out := make([]string, 0, len(m))
	for name := range m {
		out = append(out, name)
	}

	return out
}

func TestManifestDefaultStates(t *testing.T) {
	r, err := Manifest[manifestV2Config]("app", IncludeDefaults())
	if err != nil || len(r.Problems) != 1 {
		t.Fatalf("result: %+v %v", r, err)
	}
	v := r.Configs[0].Variables
	if len(v) != 4 || v[0].Default.State != DefaultUnrenderable ||
		v[1].Default.State != DefaultZero ||
		v[2].Default.State != DefaultRedacted ||
		v[3].Default.State != DefaultRendered || v[3].Default.Text != "hello" {
		t.Fatal(v)
	}
	if strings.Contains(fmt.Sprint(r), "do-not-disclose") {
		t.Fatal("leaked secret")
	}
}

func TestManifestRenderedEmptyText(t *testing.T) {
	r, err := Manifest[emptyRenderedConfig]("app", IncludeDefaults())
	if err != nil || r.Configs[0].Variables[0].Default.State != DefaultRendered ||
		len(r.Configs[0].Variables[0].Default.Text) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

func singleManifestForTest[T any](name string, opts ...ConfigOption) ([]Variable, error) {
	options := []DescribeOption{IncludeDefaults()}
	for _, o := range opts {
		options = append(options, o)
	}
	r, err := Manifest[T](name, options...)
	if err != nil {
		return nil, err
	}

	return r.Configs[0].Variables, nil
}

func loaderManifestForTest(l *Loader) ([]ConfigManifest, error) {
	r, err := l.Manifest(IncludeDefaults())

	return r.Configs, err
}

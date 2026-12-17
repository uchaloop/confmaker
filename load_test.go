package confmaker

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uchaloop/secret/v2"
)

var errPoolValidationCause = errors.New("min_conns exceeds max_conns")

type widgetConfig struct {
	Endpoint string `env:"ENDPOINT"`
	Label    string
	Limit    int32         `env:"LIMIT"`
	Token    secret.Secret `env:"TOKEN,required"`
}

type ptrValidatedConfig struct {
	Endpoint string `env:"ENDPOINT"`
}

type validatedAfterEnv struct {
	Endpoint string `env:"ENDPOINT"`
}

type defaultedConfig struct {
	Host    string        `env:"HOST"`
	Timeout time.Duration `env:"TIMEOUT"`
	Retries int           `env:"RETRIES"`
}

type poolValidationConfig struct{}

type loadConfigType struct {
	Host string `env:"HOST,nonempty"`
	Port int    `env:"PORT"`
}

func (c widgetConfig) Validate() error {
	if len(c.Endpoint) == 0 {
		return errors.New("endpoint is required")
	}

	return nil
}

func loadWidget(env map[string]string, name string, opts ...ConfigOption) (widgetConfig, error) {
	loadOpts := []LoadOption{WithEnv(env)}
	for _, opt := range opts {
		loadOpts = append(loadOpts, opt)
	}

	return Load[widgetConfig](name, loadOpts...)
}

func TestLoadReadsPrefixedVariables(t *testing.T) {
	t.Parallel()

	cfg, err := loadWidget(
		map[string]string{
			"ALPHA_ENDPOINT": "alpha:9000",
			"ALPHA_LIMIT":    "20",
			"ALPHA_TOKEN":    "s3cr3t",
		},
		"alpha",
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if cfg.Endpoint != "alpha:9000" {
		t.Errorf("endpoint = %q, want alpha:9000", cfg.Endpoint)
	}

	if cfg.Limit != 20 {
		t.Errorf("limit = %d, want 20", cfg.Limit)
	}

	if cfg.Token.Reveal() != "s3cr3t" {
		t.Error("token not filled from ALPHA_TOKEN")
	}
}

func TestLoadLeavesUntaggedFieldsZero(t *testing.T) {
	t.Parallel()

	cfg, err := Load[widgetConfig](
		"alpha",
		WithEnv(map[string]string{
			"ALPHA_ENDPOINT": "alpha:9000",
			"ALPHA_TOKEN":    "s3cr3t",
			"ALPHA_LABEL":    "primary",
		}),
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if len(cfg.Label) != 0 {
		t.Fatalf("label = %q, want zero: a field without an env tag is not filled", cfg.Label)
	}
}

func TestInstancesReadTheirOwnPrefix(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"ALPHA_ENDPOINT": "alpha:9000",
		"ALPHA_TOKEN":    "alpha-secret",
		"BETA_ENDPOINT":  "beta:9000",
		"BETA_TOKEN":     "beta-secret",
	}

	alpha, err := loadWidget(env, "alpha")
	if err != nil {
		t.Fatalf("build alpha: %v", err)
	}

	beta, err := loadWidget(env, "beta")
	if err != nil {
		t.Fatalf("build beta: %v", err)
	}

	if alpha.Token.Reveal() != "alpha-secret" || beta.Token.Reveal() != "beta-secret" {
		t.Fatalf("instances read each other's variables: alpha=%q beta=%q", alpha.Endpoint, beta.Endpoint)
	}
}

func TestPrefixFromDashedName(t *testing.T) {
	t.Parallel()

	cfg, err := loadWidget(
		map[string]string{
			"READ_REPLICA_ENDPOINT": "read:9000",
			"READ_REPLICA_TOKEN":    "s3cr3t",
		},
		"read-replica",
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if cfg.Endpoint != "read:9000" {
		t.Fatalf("endpoint = %q, want the dashed name mapped to READ_REPLICA_", cfg.Endpoint)
	}
}

func TestWithPrefixOverridesName(t *testing.T) {
	t.Parallel()

	cfg, err := loadWidget(
		map[string]string{
			"CONFXREPORTING_ENDPOINT": "reporting:9000",
			"CONFXREPORTING_TOKEN":    "s3cr3t",
		},
		"analytics",
		WithPrefix("CONFXREPORTING_"),
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if cfg.Endpoint != "reporting:9000" {
		t.Fatalf("endpoint = %q, want the overridden prefix", cfg.Endpoint)
	}
}

func TestInvalidPrefixIsRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		prefix string
	}{
		{name: "empty", prefix: ""},
		{name: "no trailing _", prefix: "REPORTING"},
		{name: "lower case", prefix: "reporting_"},
		{name: "stray character", prefix: "REPORTING-"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := loadWidget(nil, "alpha", WithPrefix(tt.prefix)); err == nil {
				t.Fatalf("prefix %q was accepted", tt.prefix)
			}
		})
	}
}

func TestRequiredSecretMustBeSet(t *testing.T) {
	t.Parallel()

	_, err := loadWidget(
		map[string]string{
			"ALPHA_ENDPOINT": "alpha:9000",
		},
		"alpha",
	)
	if err == nil {
		t.Fatal("expected an error when the required secret is unset")
	}
}

func TestValidateFailureFailsLoad(t *testing.T) {
	t.Parallel()

	_, err := loadWidget(
		map[string]string{
			"ALPHA_TOKEN": "s3cr3t",
		},
		"alpha",
	)
	if err == nil {
		t.Fatal("expected Validate to fail the build")
	}
}

func (c *ptrValidatedConfig) Validate() error {
	return errors.New("always invalid")
}

func TestPointerReceiverValidateRuns(t *testing.T) {
	t.Parallel()

	if _, err := Load[ptrValidatedConfig](
		"service",
		WithEnv(map[string]string{
			"SERVICE_ENDPOINT": "e",
		}),
	); err == nil {
		t.Fatal("expected pointer-receiver Validate to run and fail the build")
	}
}

func (c validatedAfterEnv) Validate() error {
	if c.Endpoint != "valid" {
		return errors.New("endpoint was not populated before validation")
	}

	return nil
}

func TestValidateRunsAfterEnvironment(t *testing.T) {
	t.Parallel()

	if _, err := Load[validatedAfterEnv](
		"service",
		WithEnv(map[string]string{
			"SERVICE_ENDPOINT": "valid",
		}),
	); err != nil {
		t.Fatalf("load: %v", err)
	}
}

func TestNestedStructPrefix(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXSERVICE_HOST":           "db:5432",
		"CONFXSERVICE_POOL_MAX_CONNS": "4",
	}

	type poolConfig struct {
		MaxConns int32 `env:"MAX_CONNS"`
	}

	got, err := Load[struct {
		Host string     `env:"HOST"`
		Pool poolConfig `env:"prefix=POOL_"`
	}]("confxservice", WithEnv(env))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if got.Pool.MaxConns != 4 {
		t.Fatalf("pool.max_conns = %d, want 4 from SERVICE_POOL_MAX_CONNS", got.Pool.MaxConns)
	}
}

func TestSecretWithoutEnvTagStaysZero(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CUSTOM_ENDPOINT": "localhost:9000",
		"CUSTOM_PASSWORD": "from-env",
	}

	got, err := Load[struct {
		Endpoint    string        `env:"ENDPOINT,required"`
		FromEnv     secret.Secret `env:"PASSWORD"`
		WithoutEnv  secret.Secret `json:"password" yaml:"password"`
		WithoutTags secret.Secret
	}]("ignored", WithEnv(env), WithPrefix("CUSTOM_"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if got.FromEnv.Reveal() != "from-env" {
		t.Fatal("Secret with an env tag was not populated")
	}

	if !got.WithoutEnv.IsZero() || !got.WithoutTags.IsZero() {
		t.Fatal("Secret without an env tag was populated")
	}
}

func (c *defaultedConfig) SetDefaults() {
	c.Host = "localhost:5432"
	c.Timeout = 30 * time.Second
	c.Retries = 3
}

func TestSetDefaultsSurvivesAnUnsetVariable(t *testing.T) {
	t.Parallel()

	cfg, err := Load[defaultedConfig]("confxapp", WithEnv(nil))
	if err != nil {
		t.Fatalf("fill: %v", err)
	}

	if cfg.Host != "localhost:5432" || cfg.Timeout != 30*time.Second || cfg.Retries != 3 {
		t.Fatalf("an unset variable overwrote its default: %+v", cfg)
	}
}

func TestSetVariableOverridesTheDefault(t *testing.T) {
	t.Parallel()

	cfg, err := Load[defaultedConfig](
		"confxapp",
		WithEnv(map[string]string{
			"CONFXAPP_HOST":    "db:5432",
			"CONFXAPP_RETRIES": "5",
		}),
	)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}

	if cfg.Host != "db:5432" || cfg.Retries != 5 {
		t.Fatalf("the environment did not override the default: %+v", cfg)
	}

	if cfg.Timeout != 30*time.Second {
		t.Fatalf("an untouched field lost its default: %v", cfg.Timeout)
	}
}

func TestEmptyVariableAssignsTheEmptyValue(t *testing.T) {
	t.Parallel()

	cfg, err := Load[defaultedConfig](
		"confxapp",
		WithEnv(map[string]string{
			"CONFXAPP_HOST": "",
		}),
	)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}

	if len(cfg.Host) != 0 {
		t.Fatalf("a variable set to empty kept its default: %q", cfg.Host)
	}
}

func TestNotEmptyRejectsAnEmptyVariable(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXAPP_HOST": "",
	}

	_, err := Load[struct {
		Host string `env:"HOST,nonempty"`
	}]("confxapp", WithEnv(env))
	if err == nil {
		t.Fatal("an empty value passed notEmpty")
	}
}

func TestRequiredIsAboutTheVariableNotTheValue(t *testing.T) {
	t.Parallel()

	type config struct {
		Host string `env:"HOST,required"`
	}

	fields, err := compileSchema(reflect.TypeFor[config](), "CONFXAPP_", false)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config{Host: "seeded"}
	if err := applyAndValidateContext(context.Background(), &cfg, fields, "confxapp", nil, nil, nil); err == nil {
		t.Fatal("a seeded value satisfied required")
	}
}

func TestLoadReportsEveryFieldProblemAtOnce(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXAPP_RETRIES": "many",
	}

	_, err := Load[struct {
		Host    string `env:"HOST,required"`
		Retries int    `env:"RETRIES"`
	}]("confxapp", WithEnv(env))
	if err == nil {
		t.Fatal("expected both problems to fail the build")
	}

	if !strings.Contains(err.Error(), "CONFXAPP_HOST") || !strings.Contains(err.Error(), "CONFXAPP_RETRIES") {
		t.Fatalf("only one of two problems was reported: %v", err)
	}
}

func TestSecretReadsAnyText(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXAPP_COUNT": "s3cr3t",
	}

	cfg, err := Load[struct {
		Count secret.Secret `env:"COUNT"`
	}]("confxapp", WithEnv(env))
	if err != nil {
		t.Fatalf("a secret decodes any text: %v", err)
	}

	if cfg.Count.Reveal() != "s3cr3t" {
		t.Fatal("the secret was not decoded")
	}
}

func (poolValidationConfig) Validate() error {
	return fmt.Errorf("pool: %w", errors.Join(errors.New("max_conns must be positive"), errPoolValidationCause))
}

func TestLoadPreservesValidationContextAndCause(t *testing.T) {
	_, err := Load[poolValidationConfig]("store", WithEnv(nil))
	if !errors.Is(err, errPoolValidationCause) {
		t.Fatal("validation cause was lost", err)
	}

	for _, expected := range []string{
		`config "store": pool: max_conns must be positive`,
		`config "store": min_conns exceeds max_conns`,
	} {
		if !strings.Contains(err.Error(), expected) {
			t.Fatalf("missing %q in %v", expected, err)
		}
	}
}

func (c *loadConfigType) SetDefaults() { c.Port = 5432 }

func TestLoadTakesBothKindsOfOption(t *testing.T) {
	t.Parallel()

	cfg, err := Load[loadConfigType](
		"confxreplica",
		WithEnv(map[string]string{"CONFXREPLICA_HOST": "replica"}),
		WithPrefix("CONFXREPLICA_"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Host != "replica" || cfg.Port != 5432 {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadUsesExplicitName(t *testing.T) {
	t.Parallel()

	cfg, err := Load[loadConfigType](
		"confxload",
		WithEnv(map[string]string{"CONFXLOAD_HOST": "db", "CONFXLOAD_PORT": "6432"}),
	)
	if err != nil || cfg.Host != "db" || cfg.Port != 6432 {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := Load[loadConfigType]("confxload", WithEnv(map[string]string{"CONFXLOAD_HOST": "", "CONFXLOAD_PORT": "x"}))
	for _, want := range []string{
		`config "confxload": variable "CONFXLOAD_HOST" is set but empty`,
		`config "confxload": variable "CONFXLOAD_PORT"`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("report misses %q: %v", want, err)
		}
	}
}

func TestLoadRefusesNilAndInvalidRegistrations(t *testing.T) {
	t.Parallel()

	if _, err := Load[loadConfigType](
		"confxload",
		nil,
	); err == nil || !strings.Contains(err.Error(), "load option must not be nil") {
		t.Fatalf("nil option: %v", err)
	}

	if _, err := Load[envConfig](
		"",
		WithEnv(nil),
	); err == nil || !strings.Contains(err.Error(), `required variable "HOST"`) {
		t.Fatalf("missing name: %v", err)
	}
}

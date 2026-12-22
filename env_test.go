package confmaker

import (
	"os"
	"strings"
	"testing"

	"github.com/uchaloop/secret/v2"
)

type envConfig struct {
	Host string `env:"HOST,required"`
	Port int    `env:"PORT"`
}

type snapshotConfig struct {
	Host string `env:"HOST"`
}

type declaredKeysConfig struct {
	Host string        `env:"HOST"`
	Port int           `env:"PORT"`
	Pass secret.Secret `env:"PASSWORD,required"`
}

func (*snapshotConfig) SetDefaults() {
	_ = os.Setenv("CONFXSNAPSHOT_HOST", "set during load")
}

func (c *declaredKeysConfig) SetDefaults() {
	c.Port = 5432
}

func TestWithEnvIsTheWholeEnvironment(t *testing.T) {
	t.Setenv("CONFXENV_PORT", "9999")

	cfg, err := Load[envConfig]("confxenv", WithEnv(map[string]string{"CONFXENV_HOST": "db"}))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Host != "db" || cfg.Port != 0 {
		t.Fatalf("got %+v, want only the map's values", cfg)
	}
}

func TestWithEnvCopiesTheMap(t *testing.T) {
	t.Parallel()

	vars := map[string]string{"CONFXENV_HOST": "db"}
	option := WithEnv(vars)
	vars["CONFXENV_HOST"] = "changed"
	vars["CONFXENV_PORT"] = "not a number"

	cfg, err := Load[envConfig]("confxenv", option)
	if err != nil || cfg.Host != "db" {
		t.Fatalf("a change after WithEnv reached the load: %+v, %v", cfg, err)
	}
}

func TestWithEnvNilIsEmpty(t *testing.T) {
	t.Setenv("CONFXENV_HOST", "from the process")

	_, err := Load[envConfig]("confxenv", WithEnv(nil))
	if err == nil || !strings.Contains(err.Error(), `required variable "CONFXENV_HOST" is not set`) {
		t.Fatalf("nil did not load an empty environment: %v", err)
	}
}

func TestWithEnvGivenTwiceIsReported(t *testing.T) {
	t.Parallel()

	env := WithEnv(map[string]string{"CONFXENV_HOST": "db"})
	_, err := Load[envConfig]("confxenv", env, env)
	if err == nil || !strings.Contains(err.Error(), "WithEnv is given more than once") {
		t.Fatalf("got %v", err)
	}
}

func TestProcessEnvironmentIsTakenOnce(t *testing.T) {
	t.Setenv("CONFXSNAPSHOT_HOST", "before load")

	cfg, err := Load[snapshotConfig]("confxsnapshot")
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Host != "before load" {
		t.Fatalf("host = %q, want the value from before the load started", cfg.Host)
	}
}

func TestProcessEnvironmentPreservesEqualsInValues(t *testing.T) {
	t.Setenv("CONFXENV_EQUALS", "a=b")

	loaded, err := Load[struct {
		Value string `env:"EQUALS"`
	}]("confxenv")
	if err != nil {
		t.Fatal(err)
	}

	if loaded.Value != "a=b" {
		t.Fatalf("value = %q, want a=b", loaded.Value)
	}
}

func loadDeclaredKeys(env map[string]string) error {
	if _, err := Load[declaredKeysConfig]("confxservice", WithEnv(env)); err != nil {
		return err
	}

	return nil
}

func TestCheckAcceptsDeclaredVariables(t *testing.T) {
	t.Parallel()

	if err := loadDeclaredKeys(map[string]string{
		"CONFXSERVICE_HOST":     "db:5432",
		"CONFXSERVICE_PASSWORD": "s3cr3t",
	}); err != nil {
		t.Fatalf("declared variables rejected: %v", err)
	}
}

func TestIgnoreUndeclaredKeys(t *testing.T) {
	if err := loadDeclaredKeys(map[string]string{
		"CONFXSERVICE_PASSWORD": "ok",
		"CONFXSERVICE_PROT":     "bad",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSharedFieldRegistrations(t *testing.T) {
	type cfg struct {
		User string `env:"USER,shared"`
		Host string `env:"HOST,required"`
	}
	type logCfg struct {
		User string `env:"USER"`
	}
	l := MakeLoader(WithEnv(map[string]string{
		"USER":         "u",
		"PRIMARY_HOST": "a",
		"CUSTOM_HOST":  "b",
		"HOST":         "fallback",
	}))
	a := l.Register[cfg]("primary", WithSharedFields())
	b := l.Register[cfg]("replica", WithPrefix("CUSTOM_"), WithSharedFields())
	c := l.Register[logCfg]("primary", WithPrefix(""))
	if err := l.Load(); err != nil {
		t.Fatal(err)
	}
	av, _ := a.Value()
	bv, _ := b.Value()
	cv, _ := c.Value()
	if av.Host != "a" || bv.Host != "b" || av.User != "u" || bv.User != "u" || cv.User != "u" {
		t.Fatal(av, bv, cv)
	}
}

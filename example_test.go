package confmaker_test

import (
	"fmt"
	"time"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/secret/v2"
)

type StoreConfig struct {
	Host    string        `env:"HOST,nonempty"`
	Timeout time.Duration `env:"TIMEOUT"`
}

func (c *StoreConfig) SetDefaults() {
	c.Timeout = 30 * time.Second
}

func (c StoreConfig) Validate() error {
	if c.Timeout <= 0 {
		return fmt.Errorf("timeout must be positive, got %s", c.Timeout)
	}

	return nil
}

// Load reads one config. WithEnv stands in for the process environment here, so
// the example runs the same everywhere; an application calls Load without it.
func ExampleLoad() {
	cfg, err := confmaker.Load[StoreConfig]("store", confmaker.WithEnv(map[string]string{
		"STORE_HOST": "db:5432",
	}))
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(cfg.Host, cfg.Timeout)

	// Output:
	// db:5432 30s
}

// Only declared ENV keys are read. The misspelling leaves STORE_HOST absent.
func ExampleLoad_errors() {
	_, err := confmaker.Load[StoreConfig]("store", confmaker.WithEnv(map[string]string{
		"STORE_HSOT":    "db:5432",
		"STORE_TIMEOUT": "0s",
	}))

	problem := confmaker.ConfigErrors(err)[0]
	fmt.Println(problem.Kind, problem.VariableName)

	// Output:
	// required STORE_HOST
}

// A Loader loads several configs, here two instances of one type, and reports
// their problems together.
func ExampleLoader() {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{
		"STORE_HOST":   "db:5432",
		"REPLICA_HOST": "replica:5432",
	}))

	primary := loader.Register[StoreConfig]("store")
	replica := loader.Register[StoreConfig]("replica")

	if err := loader.Load(); err != nil {
		fmt.Println(err)

		return
	}

	primaryCfg, err := primary.Value()
	if err != nil {
		fmt.Println(err)

		return
	}

	replicaCfg, err := replica.Value()
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(primaryCfg.Host, replicaCfg.Host)

	// Output:
	// db:5432 replica:5432
}

// Manifest lists the variables and their defaults without reading the
// environment. The output is ENV names and values, not an escaped shell script.
func ExampleManifest() {
	variables, err := confmaker.Manifest[StoreConfig]("store", confmaker.IncludeDefaults())
	if err != nil {
		fmt.Println(err)

		return
	}

	for _, v := range variables.Configs[0].Variables {
		fmt.Printf("%s=%s\n", v.Name, v.Default.Text)
	}

	// Output:
	// STORE_HOST=
	// STORE_TIMEOUT=30s
}

// The instance name stays primary while WithPrefix selects DATABASE_* variables.
func ExampleWithPrefix() {
	cfg, err := confmaker.Load[StoreConfig]("primary",
		confmaker.WithPrefix("DATABASE_"),
		confmaker.WithEnv(map[string]string{"DATABASE_HOST": "db:5432"}),
	)
	if err != nil {
		fmt.Println(err)

		return
	}

	variables, err := confmaker.Manifest[StoreConfig]("primary", confmaker.WithPrefix("DATABASE_"))
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println(cfg.Host, variables.Configs[0].Variables[0].Name)

	// Output:
	// db:5432 DATABASE_HOST
}

// Manifest describes the registered set without reading required ENV values.
func ExampleLoader_Manifest() {
	loader := confmaker.MakeLoader()
	loader.Register[StoreConfig]("store")
	loader.Register[StoreConfig]("replica", confmaker.WithPrefix("REPLICA_STORE_"))

	configs, err := loader.Manifest(confmaker.IncludeDefaults())
	if err != nil {
		fmt.Println(err)

		return
	}

	for _, config := range configs.Configs {
		fmt.Println(config.InstanceName)
		for _, variable := range config.Variables {
			fmt.Printf("%s=%s\n", variable.Name, variable.Default.Text)
		}
	}

	// Output:
	// replica
	// REPLICA_STORE_HOST=
	// REPLICA_STORE_TIMEOUT=30s
	// store
	// STORE_HOST=
	// STORE_TIMEOUT=30s
}

func ExampleLoader_Report() {
	loader := confmaker.MakeLoader(
		confmaker.WithDiagnostics(),
		confmaker.WithEnv(map[string]string{"STORE_HOST": "db:5432"}),
	)
	loader.Register[StoreConfig]("store")

	fmt.Println(loader.Report().State)

	if err := loader.Load(); err != nil {
		fmt.Println(err)

		return
	}

	report := loader.Report()
	fmt.Println(report.State, report.Configs[0].InstanceName)

	// Output:
	// not_started
	// succeeded store
}

func ExampleSensitiveValue() {
	type Config struct {
		Password secret.Secret `env:"PASSWORD"`
	}
	document, err := confmaker.Manifest[Config]("")
	if err != nil {
		panic(err)
	}
	field := document.Configs[0].Variables[0]
	fmt.Println(field.Name, field.Secret, field.Default.State)
	// Output: PASSWORD true redacted
}

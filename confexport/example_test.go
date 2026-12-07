package confexport_test

import (
	"fmt"
	"os"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confexport"
)

func ExampleWriteEnvExample() {
	document, err := confmaker.Manifest[struct {
		Host string `env:"HOST"`
	}]("app")
	if err != nil {
		fmt.Println(err)

		return
	}

	if err := confexport.WriteEnvExample(os.Stdout, document); err != nil {
		fmt.Println(err)
	}

	// Output:
	// # Configuration: "app"
	// # APP_HOST=
}

type endpoint struct {
	URL string `env:"URL,nonempty" envDoc:"Service endpoint"`
}

func ExampleWriteMarkdown() {
	manifest, err := confmaker.Manifest[endpoint]("api")
	if err != nil {
		panic(err)
	}
	if err := confexport.WriteMarkdown(os.Stdout, manifest); err != nil {
		panic(err)
	}
	// Output:
	// # Configuration manifest
	//
	// ## `confexport_test.endpoint` (`api`)
	//
	// | ENV | Field | Type | Requirement | Secret | Default | Description |
	// | --- | --- | --- | --- | --- | --- | --- |
	// | `API_URL` | `URL` | `string` | Required, non-empty | No | — | Service endpoint |
}

func ExampleWriteJSON() {
	document, err := confmaker.MakeLoader().Manifest()
	if err != nil {
		panic(err)
	}
	if err := confexport.WriteJSON(os.Stdout, document); err != nil {
		panic(err)
	}

	// Output:
	// {
	//   "version": 3,
	//   "configs": [],
	//   "problems": []
	// }
}

package confcli

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confexport"
)

type exampleErrorWriter struct{ err error }

type describeConfig struct {
	Host string `env:"HOST"`
}

type shortHelpWriter struct{}

func (w exampleErrorWriter) Write([]byte) (int, error) { return 0, w.err }

func (c *describeConfig) SetDefaults() {
	c.Host = "localhost"
}

func (shortHelpWriter) Write(data []byte) (int, error) {
	return len(data) / 2, nil
}

func TestDescribeFlag(t *testing.T) {
	tests := []struct {
		format string
		write  func(io.Writer, confmaker.ManifestResult) error
	}{
		{format: "env", write: confexport.WriteEnvExample},
		{format: "markdown", write: confexport.WriteMarkdown},
		{format: "json", write: confexport.WriteJSON},
	}

	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			flags := flag.NewFlagSet("test", flag.ContinueOnError)
			describe := MakeDescribeFlag(flags)
			if describe.Requested() {
				t.Fatal("requested before parsing")
			}

			if err := flags.Parse([]string{"-describe=" + tt.format}); err != nil {
				t.Fatal(err)
			}

			if !describe.Requested() {
				t.Fatal("request lost")
			}

			loader := confmaker.MakeLoader()
			handle := loader.Register[struct {
				Host string `env:"HOST"`
			}]("app")
			manifest, err := loader.Manifest()
			if err != nil {
				t.Fatal(err)
			}
			var got, want bytes.Buffer

			if err := describe.Write(&got, manifest); err != nil {
				t.Fatal(err)
			}

			err = tt.write(&want, manifest)
			if err != nil || got.String() != want.String() {
				t.Fatalf("export differs: %v", err)
			}

			if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
				t.Fatalf("loaded config: %v", err)
			}

			errWriter := errors.New("writer failure")
			if err := describe.Write(exampleErrorWriter{err: errWriter}, manifest); !errors.Is(err, errWriter) {
				t.Fatalf("writer error: %v", err)
			}
		})
	}
}

func TestDescribeFlagInvalidOrAbsent(t *testing.T) {
	tests := [][]string{nil, {"-describe=xml"}, {"-describe="}, {"-describe"}}

	for _, tt := range tests {
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		describe := MakeDescribeFlag(flags)
		err := flags.Parse(tt)
		if (err != nil) != (len(tt) != 0) {
			t.Fatalf("parse %v: %v", tt, err)
		}

		if describe.Requested() {
			t.Fatal("unexpected request")
		}

		var output bytes.Buffer

		if err := describe.Write(&output, confmaker.ManifestResult{}); err == nil || output.Len() != 0 {
			t.Fatalf("missing format: %v", err)
		}
	}
	first, second := flag.NewFlagSet("first", flag.ContinueOnError), flag.NewFlagSet("second", flag.ContinueOnError)
	a, b := MakeDescribeFlag(first), MakeDescribeFlag(second)
	if err := first.Parse([]string{"-describe=json"}); err != nil {
		t.Fatal(err)
	}

	if !a.Requested() || b.Requested() {
		t.Fatal("flag sets share state")
	}
}

func TestDescribe(t *testing.T) {
	tests := []string{"env", "markdown", "json"}

	for _, tt := range tests {
		t.Run(tt, func(t *testing.T) {
			loader := confmaker.MakeLoader()
			handle := loader.Register[describeConfig]("app")

			var output bytes.Buffer

			isHandled, err := Describe(loader, []string{"-describe=" + tt}, &output, confmaker.IncludeDefaults())
			if err != nil || !isHandled || !bytes.Contains(output.Bytes(), []byte("localhost")) {
				t.Fatalf("description: handled=%v, err=%v, output=%s", isHandled, err, &output)
			}

			if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
				t.Fatalf("loaded configuration: %v", err)
			}

			output.Reset()
			if _, err := Describe(loader, []string{"-describe=" + tt}, &output); err != nil {
				t.Fatal(err)
			}

			if bytes.Contains(output.Bytes(), []byte("localhost")) {
				t.Fatal("defaults included without explicit option")
			}
		})
	}
}

func TestDescribeArguments(t *testing.T) {
	tests := [][]string{nil, {"-help"}, {"-describe=xml"}, {"-unknown"}, {"extra"}, {"-describe=json", "extra"}}

	for _, tt := range tests {
		var output bytes.Buffer

		isHandled, err := Describe(nil, tt, &output)
		isErrorExpected := len(tt) > 0 && tt[0] != "-help"
		if (err != nil) != isErrorExpected {
			t.Fatalf("args %v: %v", tt, err)
		}

		if !isErrorExpected && isHandled != (len(tt) > 0) {
			t.Fatalf("args %v: handled=%v", tt, isHandled)
		}
	}
}

func TestDescribeErrors(t *testing.T) {
	errOutput := errors.New("output unavailable")
	writer := exampleErrorWriter{err: errOutput}
	if _, err := Describe(confmaker.MakeLoader(), []string{"-describe=json"}, writer); !errors.Is(err, errOutput) {
		t.Fatalf("writer error: %v", err)
	}

	if _, err := Describe(nil, []string{"-help"}, writer); !errors.Is(err, errOutput) {
		t.Fatalf("help writer error: %v", err)
	}

	loader := confmaker.MakeLoader()
	loader.Register[int]("invalid")
	if _, err := Describe(loader, []string{"-describe=json"}, io.Discard); err == nil {
		t.Fatal("manifest error lost")
	}
}

func TestDescribeHelpShortWrite(t *testing.T) {
	isHandled, err := Describe(nil, []string{"-help"}, shortHelpWriter{})
	if isHandled || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("handled=%v, error=%v; want false and short write", isHandled, err)
	}
}

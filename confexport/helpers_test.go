package confexport

import (
	"io"

	"github.com/uchaloop/confmaker/v3"
)

type testLoader struct{ *confmaker.Loader }

type invalidDefaultText string

func makeTestLoader(opts ...confmaker.LoaderOption) *testLoader {
	return &testLoader{Loader: confmaker.MakeLoader(opts...)}
}

func (l *testLoader) WriteEnvExample(w io.Writer) error {
	manifest, err := l.Manifest(confmaker.IncludeDefaults())
	if err != nil {
		return err
	}

	return WriteEnvExample(w, manifest)
}

func (l *testLoader) WriteManifestJSON(w io.Writer) error {
	manifest, err := l.Manifest(confmaker.IncludeDefaults())
	if err != nil {
		return err
	}

	return WriteJSON(w, manifest)
}

func (l *testLoader) WriteManifestMarkdown(w io.Writer) error {
	manifest, err := l.Manifest(confmaker.IncludeDefaults())
	if err != nil {
		return err
	}

	return WriteMarkdown(w, manifest)
}

func singleManifestForTest[T any](name string) ([]confmaker.Variable, error) {
	manifest, err := confmaker.Manifest[T](name, confmaker.IncludeDefaults())
	if err != nil {
		return nil, err
	}

	return manifest.Configs[0].Variables, nil
}

func (*invalidDefaultText) UnmarshalText([]byte) error { return nil }

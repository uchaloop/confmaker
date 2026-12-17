package confexport

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"

	"github.com/uchaloop/confmaker/v3"
)

type configManifestJSON struct {
	InstanceName string         `json:"instanceName"`
	GoType       string         `json:"goType"`
	Variables    []variableJSON `json:"variables"`
}

type variableJSON struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Type        string      `json:"type"`
	Required    bool        `json:"required"`
	NotEmpty    bool        `json:"notEmpty"`
	Secret      bool        `json:"secret"`
	Default     defaultJSON `json:"default"`
	FieldPath   string      `json:"fieldPath"`
	Format      string      `json:"format"`
}

type defaultJSON struct {
	State confmaker.DefaultState `json:"state"`
	Text  *string                `json:"text,omitzero"`
}

type problemJSON struct {
	GoType       string              `json:"goType"`
	Kind         confmaker.ErrorKind `json:"kind"`
	InstanceName string              `json:"instanceName"`
	VariableName string              `json:"variableName"`
	FieldPath    string              `json:"fieldPath"`
}

// WriteJSON writes version 3 JSON from a prepared manifest. It preserves default
// states and render problems without running user methods. Encoding failures
// leave the writer untouched; writer errors may leave partial output.
func WriteJSON(writer io.Writer, manifest confmaker.ManifestResult) error {
	document := struct {
		Version  int                  `json:"version"`
		Configs  []configManifestJSON `json:"configs"`
		Problems []problemJSON        `json:"problems"`
	}{
		Version: 3,
		Configs: make([]configManifestJSON, 0, len(manifest.Configs)),
	}

	for _, config := range manifest.Configs {
		entry := configManifestJSON{
			InstanceName: config.InstanceName,
			GoType:       config.GoType,
			Variables:    make([]variableJSON, 0, len(config.Variables)),
		}

		for _, variable := range config.Variables {
			field := variableJSON{
				Name:        variable.Name,
				Description: variable.Description,
				Type:        variable.Type,
				Required:    variable.Required,
				NotEmpty:    variable.NotEmpty,
				Secret:      variable.Secret,
				Default:     defaultJSON{State: variable.Default.State},
				FieldPath:   variable.FieldPath,
				Format:      variable.Format,
			}

			if variable.Secret {
				field.Default.State = confmaker.DefaultRedacted
			} else if variable.Default.State == confmaker.DefaultRendered {
				field.Default.Text = &variable.Default.Text
			}

			entry.Variables = append(entry.Variables, field)
		}

		document.Configs = append(document.Configs, entry)
	}

	for _, p := range manifest.Problems {
		document.Problems = append(document.Problems, problemJSON{
			Kind:         p.Kind,
			GoType:       p.GoType,
			InstanceName: p.InstanceName,
			VariableName: p.VariableName,
			FieldPath:    p.FieldPath,
		})
	}

	data, err := json.Marshal(document, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}

	data = append(data, '\n')
	n, err := writer.Write(data)
	if err != nil {
		return err
	}

	if n != len(data) {
		return io.ErrShortWrite
	}

	return nil
}

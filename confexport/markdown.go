package confexport

import (
	"fmt"
	"io"
	"strings"

	"github.com/uchaloop/confmaker/v3"
)

// WriteMarkdown writes a prepared manifest as escaped Markdown tables.
// Unrenderable defaults are marked; no user methods or ENV reads occur.
// Writer errors may leave partial output.
func WriteMarkdown(writer io.Writer, manifest confmaker.ManifestResult) error {
	var output strings.Builder

	output.WriteString("# Configuration manifest\n")
	shortTypes := make(map[string]string)
	for _, config := range manifest.Configs {
		short := shortType(config)
		if previous, ok := shortTypes[short]; ok && previous != config.GoType {
			shortTypes[short] = ""
		} else {
			shortTypes[short] = config.GoType
		}
	}
	for _, config := range manifest.Configs {
		title := shortType(config)
		isAnonymous := strings.HasPrefix(config.GoType, "struct {") || config.GoType == "struct{}"
		if isAnonymous {
			title = "struct"
		} else if len(shortTypes[title]) == 0 {
			title = config.GoType
		}
		fmt.Fprintf(&output, "\n## %s", manifestMarkdownCode(title))
		if len(config.InstanceName) != 0 {
			fmt.Fprintf(&output, " (%s)", manifestMarkdownCode(config.InstanceName))
		}
		output.WriteString("\n\n")
		if isAnonymous {
			fence := "```"
			for strings.Contains(config.GoType, fence) {
				fence += "`"
			}
			fmt.Fprintf(&output, "%sgo\n%s\n%s\n\n", fence, config.GoType, fence)
		}
		output.WriteString("| ENV | Field | Type | Requirement | Secret | Default | Description |\n")
		output.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
		for _, variable := range config.Variables {
			requirement := "Optional"
			if variable.NotEmpty {
				requirement = "Required, non-empty"
			} else if variable.Required {
				requirement = "Required"
			}

			secret := "No"
			if variable.Secret {
				secret = "Yes"
			}

			defaultText := "-"
			if variable.Default.State == confmaker.DefaultUnrenderable {
				defaultText = "Cannot render"
			}
			if !variable.Secret && (variable.Default.State == confmaker.DefaultRendered) {
				defaultText = escapeManifestMarkdownText(variable.Default.Text)
			}

			fmt.Fprintf(
				&output,
				"| %s | %s | %s | %s | %s | %s | %s |\n",
				manifestMarkdownCode(variable.Name),
				manifestMarkdownCode(variable.FieldPath),
				manifestMarkdownCode(variable.Type),
				requirement,
				secret,
				defaultText,
				escapeManifestMarkdownText(variable.Description),
			)
		}
	}

	n, err := io.WriteString(writer, output.String())
	if err != nil {
		return err
	}

	if n != output.Len() {
		return io.ErrShortWrite
	}

	return nil
}

func escapeManifestMarkdownText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	var output strings.Builder

	for _, char := range value {
		switch {
		case char == '\n':
			output.WriteString("<br>")
		case char < 32 || char == 127:
			fmt.Fprintf(&output, "&#92;u%04x", char)
		case strings.ContainsRune("&<>|`\\*_[]!#", char):
			fmt.Fprintf(&output, "&#%d;", char)
		default:
			output.WriteRune(char)
		}
	}

	return output.String()
}

func manifestMarkdownCode(value string) string {
	for _, char := range value {
		if char < 32 || char == 127 || char == '`' || char == '|' {
			return escapeManifestMarkdownText(value)
		}
	}

	if len(value) == 0 || strings.TrimSpace(value) != value {
		return escapeManifestMarkdownText(value)
	}

	return "`" + value + "`"
}

func shortType(config confmaker.ConfigManifest) string {
	if len(config.ShortGoType) != 0 {
		return config.ShortGoType
	}
	full := config.GoType
	base, _, _ := strings.Cut(full, "[")

	return full[strings.LastIndexByte(base, '/')+1:]
}

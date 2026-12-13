// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDocumentFieldNamesAgreeAcrossYAMLAndJSON is the guard that lets one set
// of document types serve both authoring surfaces. A board is authored as YAML
// and transported as JSON, so every field must carry the same name in both. A
// yaml tag that is missing or spelled differently would make a board the CLI
// accepts fail on the server, or silently drop a field, which is the class of
// drift this shared package exists to eliminate.
func TestDocumentFieldNamesAgreeAcrossYAMLAndJSON(t *testing.T) {
	documentTypes := []reflect.Type{
		reflect.TypeFor[Dashboard](),
		reflect.TypeFor[Section](),
		reflect.TypeFor[Row](),
		reflect.TypeFor[Widget](),
		reflect.TypeFor[NamedQuery](),
		reflect.TypeFor[Variable](),
		reflect.TypeFor[GlanceConfig](),
		reflect.TypeFor[ColourThresholds](),
		reflect.TypeFor[ThresholdRule](),
		reflect.TypeFor[DiagramBinding](),
		reflect.TypeFor[StateMapping](),
		reflect.TypeFor[TableColumn](),
		reflect.TypeFor[TableSort](),
		reflect.TypeFor[WidgetAnnotation](),
		reflect.TypeFor[FunnelStep](),
	}

	for _, documentType := range documentTypes {
		t.Run(documentType.Name(), func(t *testing.T) {
			for field := range documentType.Fields() {
				jsonTag, hasJSON := field.Tag.Lookup("json")
				require.True(t, hasJSON, "%s.%s has no json tag", documentType.Name(), field.Name)

				yamlTag, hasYAML := field.Tag.Lookup("yaml")
				require.True(t, hasYAML,
					"%s.%s has no yaml tag, so it cannot be authored in a dashboards.yaml",
					documentType.Name(), field.Name)

				jsonName := strings.Split(jsonTag, ",")[0]
				yamlName := strings.Split(yamlTag, ",")[0]
				assert.Equal(t, jsonName, yamlName,
					"%s.%s is %q in JSON but %q in YAML", documentType.Name(), field.Name, jsonName, yamlName)

				assert.Equal(t,
					strings.Contains(jsonTag, ",omitempty"),
					strings.Contains(yamlTag, ",omitempty"),
					"%s.%s disagrees on omitempty between json and yaml", documentType.Name(), field.Name)
			}
		})
	}
}

// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
)

// Lint returns advisory findings for a dashboard that already validates. It is
// independent of Validate so that a board is never rejected for a convention,
// and it is safe to call on a document that does not validate.
func (d Dashboard) Lint() ValidationWarnings {
	var warnings ValidationWarnings

	for _, section := range d.Sections {
		for rowIndex, row := range section.Rows {
			for widgetIndex, widget := range row.Widgets {
				if widget.Type == WidgetTypeDiagram {
					for bindingIndex, binding := range widget.Bindings {
						if binding.Formula == "" || binding.Unit != "" {
							continue
						}
						expression, err := formula.Parse(binding.Formula)
						if err != nil {
							continue
						}
						if !d.formulaDivides(expression, make(map[string]struct{})) {
							continue
						}
						warnings = append(warnings, ValidationWarning{
							SectionID:   section.ID,
							RowIndex:    new(rowIndex),
							WidgetIndex: new(widgetIndex),
							Field:       fmt.Sprintf("bindings[%d].unit", bindingIndex),
							Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
						})
					}
					continue
				}
				if widget.Formula != "" && widget.Unit == "" {
					if expression, err := formula.Parse(widget.Formula); err == nil && d.formulaDivides(expression, make(map[string]struct{})) {
						warnings = append(warnings, ValidationWarning{
							SectionID:   section.ID,
							RowIndex:    new(rowIndex),
							WidgetIndex: new(widgetIndex),
							Field:       "unit",
							Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
						})
					}
				}
				for columnIndex, column := range widget.Columns {
					if column.Formula == "" || column.Unit != "" {
						continue
					}
					expression, err := formula.Parse(column.Formula)
					if err != nil {
						continue
					}
					if !d.formulaDivides(expression, make(map[string]struct{})) {
						continue
					}
					warnings = append(warnings, ValidationWarning{
						SectionID:   section.ID,
						RowIndex:    new(rowIndex),
						WidgetIndex: new(widgetIndex),
						Field:       fmt.Sprintf("columns[%d].unit", columnIndex),
						Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
					})
				}
			}
		}
	}

	return warnings
}

// formulaDivides reports whether expression divides, following references into
// named formulas. visited guards against a reference cycle, which Validate
// rejects but Lint must survive.
func (d Dashboard) formulaDivides(expression formula.Expr, visited map[string]struct{}) bool {
	if formula.HasDivision(expression) {
		return true
	}
	for _, reference := range formula.QueryRefs(expression) {
		text, declared := d.Formulas[reference]
		if !declared {
			continue
		}
		if _, seen := visited[reference]; seen {
			continue
		}
		visited[reference] = struct{}{}
		referenced, err := formula.Parse(text)
		if err != nil {
			continue
		}
		if d.formulaDivides(referenced, visited) {
			return true
		}
	}
	return false
}

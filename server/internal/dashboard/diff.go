// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
)

// WidgetChange identifies a widget added, removed, or changed within a dashboard section.
type WidgetChange struct {
	Section string     `json:"section" doc:"Section ID containing the widget."`
	Row     int        `json:"row" doc:"Zero-based row index within the section."`
	Widget  int        `json:"widget" doc:"Zero-based widget index within the row."`
	Type    WidgetType `json:"type,omitempty" doc:"Widget visualization type."`
	Title   string     `json:"title,omitempty" doc:"Optional widget display title."`
}

// Diff describes structural changes between an existing dashboard and a submitted revision.
type Diff struct {
	SectionsAdded   []string       `json:"sections_added" doc:"Section IDs added by this submission."`
	SectionsRemoved []string       `json:"sections_removed" doc:"Section IDs removed by this submission."`
	WidgetsAdded    []WidgetChange `json:"widgets_added" doc:"Widgets added by this submission."`
	WidgetsRemoved  []WidgetChange `json:"widgets_removed" doc:"Widgets removed by this submission."`
	WidgetsChanged  []WidgetChange `json:"widgets_changed" doc:"Widgets modified at an existing section, row, and widget position."`
}

// ComputeDiff calculates sections added/removed and widgets added/removed/changed
// between previous (nil when creating a new dashboard) and next.
func ComputeDiff(previous *Dashboard, next Dashboard) Diff {
	diff := Diff{
		SectionsAdded:   []string{},
		SectionsRemoved: []string{},
		WidgetsAdded:    []WidgetChange{},
		WidgetsRemoved:  []WidgetChange{},
		WidgetsChanged:  []WidgetChange{},
	}

	prevSections := make(map[string]Section)
	if previous != nil {
		for _, section := range previous.Sections {
			prevSections[section.ID] = section
		}
	}

	nextSections := make(map[string]Section, len(next.Sections))
	for _, section := range next.Sections {
		nextSections[section.ID] = section

		prevSection, existed := prevSections[section.ID]
		if !existed {
			diff.SectionsAdded = append(diff.SectionsAdded, section.ID)
			diff.WidgetsAdded = append(diff.WidgetsAdded, sectionWidgetChanges(section)...)
			continue
		}

		maxRows := max(len(prevSection.Rows), len(section.Rows))
		for rowIndex := range maxRows {
			switch {
			case rowIndex >= len(prevSection.Rows):
				for widgetIndex, widget := range section.Rows[rowIndex].Widgets {
					diff.WidgetsAdded = append(diff.WidgetsAdded, newWidgetChange(section.ID, rowIndex, widgetIndex, widget))
				}
			case rowIndex >= len(section.Rows):
				for widgetIndex, widget := range prevSection.Rows[rowIndex].Widgets {
					diff.WidgetsRemoved = append(diff.WidgetsRemoved, newWidgetChange(section.ID, rowIndex, widgetIndex, widget))
				}
			default:
				prevWidgets := prevSection.Rows[rowIndex].Widgets
				nextWidgets := section.Rows[rowIndex].Widgets
				maxWidgets := max(len(prevWidgets), len(nextWidgets))
				for widgetIndex := range maxWidgets {
					switch {
					case widgetIndex >= len(prevWidgets):
						diff.WidgetsAdded = append(diff.WidgetsAdded, newWidgetChange(section.ID, rowIndex, widgetIndex, nextWidgets[widgetIndex]))
					case widgetIndex >= len(nextWidgets):
						diff.WidgetsRemoved = append(diff.WidgetsRemoved, newWidgetChange(section.ID, rowIndex, widgetIndex, prevWidgets[widgetIndex]))
					case !widgetsEqual(prevWidgets[widgetIndex], nextWidgets[widgetIndex]):
						diff.WidgetsChanged = append(diff.WidgetsChanged, newWidgetChange(section.ID, rowIndex, widgetIndex, nextWidgets[widgetIndex]))
					}
				}
			}
		}
	}

	if previous != nil {
		for _, prevSection := range previous.Sections {
			if _, stillPresent := nextSections[prevSection.ID]; stillPresent {
				continue
			}
			diff.SectionsRemoved = append(diff.SectionsRemoved, prevSection.ID)
			diff.WidgetsRemoved = append(diff.WidgetsRemoved, sectionWidgetChanges(prevSection)...)
		}
	}

	slices.Sort(diff.SectionsAdded)
	slices.Sort(diff.SectionsRemoved)
	sortWidgetChanges(diff.WidgetsAdded)
	sortWidgetChanges(diff.WidgetsRemoved)
	sortWidgetChanges(diff.WidgetsChanged)

	return diff
}

func sectionWidgetChanges(section Section) []WidgetChange {
	var changes []WidgetChange
	for rowIndex, row := range section.Rows {
		for widgetIndex, widget := range row.Widgets {
			changes = append(changes, newWidgetChange(section.ID, rowIndex, widgetIndex, widget))
		}
	}
	return changes
}

func newWidgetChange(sectionID string, rowIndex, widgetIndex int, widget Widget) WidgetChange {
	return WidgetChange{
		Section: sectionID,
		Row:     rowIndex,
		Widget:  widgetIndex,
		Type:    widget.Type,
		Title:   widget.Title,
	}
}

func sortWidgetChanges(changes []WidgetChange) {
	slices.SortFunc(changes, func(left, right WidgetChange) int {
		if c := cmp.Compare(left.Section, right.Section); c != 0 {
			return c
		}
		if c := cmp.Compare(left.Row, right.Row); c != 0 {
			return c
		}
		return cmp.Compare(left.Widget, right.Widget)
	})
}

func widgetsEqual(left, right Widget) bool {
	leftJSON, errLeft := json.Marshal(left)
	rightJSON, errRight := json.Marshal(right)
	if errLeft != nil || errRight != nil {
		return false
	}
	return bytes.Equal(leftJSON, rightJSON)
}

// WidgetCount returns the total number of widgets across every section and row.
func (d Dashboard) WidgetCount() int {
	total := 0
	for _, section := range d.Sections {
		for _, row := range section.Rows {
			total += len(row.Widgets)
		}
	}
	return total
}

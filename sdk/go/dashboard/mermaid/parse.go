// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

// Parse parses a Mermaid diagram using DefaultLimits.
func Parse(source string) (*Document, error) {
	return ParseWithOptions(source, Options{})
}

// ParseWithOptions parses a Mermaid diagram with optional tighter resource limits.
func ParseWithOptions(source string, options Options) (*Document, error) {
	limits := resolveLimits(options)
	prep, err := preprocess(source, limits)
	if err != nil {
		return nil, err
	}

	syntax, keyword, headerEnd, detectErr := detectFromPreprocessed(prep)
	if detectErr != nil {
		return nil, detectErr
	}

	switch syntax {
	case SyntaxFlowchart:
		if err := checkNoObserveIDComments(prep); err != nil {
			return nil, err
		}
		model, targets, parseErr := parseFlowchart(prep, headerEnd, limits)
		if parseErr != nil {
			return nil, parseErr
		}
		return &Document{
			Syntax:        syntax,
			HeaderKeyword: keyword,
			Flowchart:     model,
			Targets:       targets,
		}, nil

	case SyntaxArchitecture:
		if err := checkNoObserveIDComments(prep); err != nil {
			return nil, err
		}
		model, targets, parseErr := parseArchitecture(prep, headerEnd, limits)
		if parseErr != nil {
			return nil, parseErr
		}
		return &Document{
			Syntax:        syntax,
			HeaderKeyword: keyword,
			Architecture:  model,
			Targets:       targets,
		}, nil

	case SyntaxSequence:
		model, targets, parseErr := parseSequence(prep, headerEnd, limits)
		if parseErr != nil {
			return nil, parseErr
		}
		return &Document{
			Syntax:        syntax,
			HeaderKeyword: keyword,
			Sequence:      model,
			Targets:       targets,
		}, nil

	case SyntaxState:
		if err := checkNoObserveIDComments(prep); err != nil {
			return nil, err
		}
		model, targets, parseErr := parseState(prep, headerEnd, limits)
		if parseErr != nil {
			return nil, parseErr
		}
		return &Document{
			Syntax:        syntax,
			HeaderKeyword: keyword,
			State:         model,
			Targets:       targets,
		}, nil

	default:
		return nil, newError(
			DiagnosticUnsupportedSyntax,
			NoSpan,
			keyword,
			"unsupported mermaid diagram syntax "+quoteToken(keyword),
		)
	}
}

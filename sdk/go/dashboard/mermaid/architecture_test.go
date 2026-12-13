// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArchitectureEpicExampleAndTargetInventory(t *testing.T) {
	source := `architecture-beta
    group prod(cloud)[Production]
    service api(server)[API] in prod
    service db(database)[Orders] in prod
    api:R -- L:db
`
	doc, err := Parse(source)
	require.NoError(t, err)
	require.NotNil(t, doc.Architecture)

	assert.Equal(t, SyntaxArchitecture, doc.Syntax)
	assert.Equal(t, "architecture-beta", doc.HeaderKeyword)
	require.Len(t, doc.Architecture.Groups, 1)
	require.Len(t, doc.Architecture.Services, 2)
	require.Len(t, doc.Architecture.Edges, 1)

	assert.Equal(t, "prod", doc.Architecture.Groups[0].ID)
	assert.Equal(t, "cloud", doc.Architecture.Groups[0].Icon)
	assert.Equal(t, "Production", doc.Architecture.Groups[0].Label)
	assert.Equal(t, "api:R--L:db", doc.Architecture.Edges[0].Selector)

	require.Len(t, doc.Targets.Bindable, 4)
	assert.Equal(t, "prod", doc.Targets.Bindable[0].ID)
	assert.Equal(t, TargetArchitectureGroup, doc.Targets.Bindable[0].Kind)
	assert.Equal(t, "api", doc.Targets.Bindable[1].ID)
	assert.Equal(t, TargetArchitectureService, doc.Targets.Bindable[1].Kind)
	assert.Equal(t, "db", doc.Targets.Bindable[2].ID)
	assert.Equal(t, TargetArchitectureService, doc.Targets.Bindable[2].Kind)
	assert.Equal(t, "api:R--L:db", doc.Targets.Bindable[3].ID)
	assert.Equal(t, TargetArchitectureConnection, doc.Targets.Bindable[3].Kind)
	assert.Empty(t, doc.Targets.Ambiguous)
}

func TestArchitectureFullFeaturesAndAmbiguity(t *testing.T) {
	source := `architecture
    title Core Deployment
    accTitle: Core Infra
    accDescr: Production cluster topology
    group vpc(cloud)[VPC]
    group app(logos:aws-vpc)[App Tier] in vpc
    service edge(internet)[Edge] in vpc
    service gw "GW"[Gateway] in app
    service worker(mdi:server-network)["` + "`Worker`" + `"] in app
    junction split in app
    align row edge gw worker
    edge:R --> L:gw
    gw{group}:R <--[gRPC]--> L:worker
    gw:B -[async]- T:split
    edge:R -- L:gw
`
	doc, err := Parse(source)
	require.NoError(t, err)
	arch := doc.Architecture
	assert.Equal(t, "architecture", doc.HeaderKeyword)
	assert.Equal(t, "Core Deployment", arch.Title)
	assert.Equal(t, "Core Infra", arch.AccTitle)
	assert.Equal(t, "Production cluster topology", arch.AccDescr)
	require.Len(t, arch.Groups, 2)
	require.Len(t, arch.Services, 3)
	require.Len(t, arch.Junctions, 1)
	require.Len(t, arch.Alignments, 1)
	require.Len(t, arch.Edges, 4)

	assert.Equal(t, "GW", arch.Services[1].IconText)
	assert.True(t, arch.Services[2].LabelMarkdown)
	assert.True(t, arch.Edges[1].LeftGroup)
	assert.True(t, arch.Edges[1].LeftArrow)
	assert.True(t, arch.Edges[1].RightArrow)
	assert.Equal(t, "gRPC", arch.Edges[1].Label)

	// Junction is structural, not bindable.
	_, ok := doc.Targets.Lookup("split")
	assert.False(t, ok)

	// Duplicate `edge:R--L:gw` moves to Ambiguous.
	_, ok = doc.Targets.Lookup("edge:R--L:gw")
	assert.False(t, ok)
	ambig, isAmbig := doc.Targets.IsAmbiguous("edge:R--L:gw")
	require.True(t, isAmbig)
	assert.Equal(t, TargetArchitectureConnection, ambig.Kind)
	assert.Len(t, ambig.Spans, 2)
}

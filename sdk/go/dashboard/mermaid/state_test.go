// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStateEpicExampleAndTargetInventory(t *testing.T) {
	source := `stateDiagram-v2
    [*] --> Lobby
    Lobby --> Matchmaking: queue
    Matchmaking --> Playing: matched
    Playing --> Lobby: return
    Lobby --> [*]
`
	doc, err := Parse(source)
	require.NoError(t, err)
	require.NotNil(t, doc.State)

	assert.Equal(t, SyntaxState, doc.Syntax)
	assert.Equal(t, "stateDiagram-v2", doc.HeaderKeyword)
	assert.Equal(t, "TB", doc.State.Direction)
	require.Len(t, doc.State.Transitions, 5)
	assert.Equal(t, "[*]->Lobby", doc.State.Transitions[0].Selector)
	assert.Equal(t, "Lobby->Matchmaking:queue", doc.State.Transitions[1].Selector)
	assert.Equal(t, "Matchmaking->Playing:matched", doc.State.Transitions[2].Selector)
	assert.Equal(t, "Playing->Lobby:return", doc.State.Transitions[3].Selector)
	assert.Equal(t, "Lobby->[*]", doc.State.Transitions[4].Selector)

	// [*] start/end markers are NOT bindable targets; 3 states + 5 transitions = 8 bindable targets.
	assert.Len(t, doc.Targets.Bindable, 8)
	assert.Empty(t, doc.Targets.Ambiguous)

	_, hasStart := doc.Targets.Lookup("root_start")
	assert.False(t, hasStart)
	_, hasEnd := doc.Targets.Lookup("root_end")
	assert.False(t, hasEnd)

	lobby, ok := doc.Targets.Lookup("Lobby")
	require.True(t, ok)
	assert.Equal(t, TargetState, lobby.Kind)

	matched, ok := doc.Targets.Lookup("Matchmaking->Playing:matched")
	require.True(t, ok)
	assert.Equal(t, TargetStateTransition, matched.Kind)
}

func TestStateCompositesConcurrencyPseudoStatesNotesAndAmbiguity(t *testing.T) {
	source := `stateDiagram-v2
    direction LR
    hide empty description
    state "Active Session" as Active {
        [*] --> NumLockOff
        NumLockOff --> NumLockOn : toggle
        --
        [*] --> CapsLockOff
        CapsLockOff --> CapsLockOn : toggle
    }
    state fork_node <<fork>>
    state join_node [[join]]
    state choice_node <<choice>>
    [*] --> fork_node
    fork_node --> Active
    Active --> join_node
    join_node --> choice_node
    choice_node --> Done : ok
    choice_node --> Done : retry
    note right of Active
        Tracks lock states
        across two regions
    end note
    note "Floating note" as N1
    classDef activeCls fill:#f00
    class Active activeCls
`
	doc, err := Parse(source)
	require.NoError(t, err)
	st := doc.State
	assert.Equal(t, "LR", st.Direction)
	assert.True(t, st.HideEmptyDescription)
	require.Len(t, st.Regions, 2)
	assert.Equal(t, "Active:region1", st.Regions[0].ID)
	assert.Equal(t, "Active:region2", st.Regions[1].ID)
	require.Len(t, st.Notes, 2)
	assert.Equal(t, "Tracks lock states\nacross two regions", st.Notes[0].Text)
	assert.True(t, st.Notes[1].Floating)

	// Pseudo-states must NOT be bindable.
	for _, pseudo := range []string{"fork_node", "join_node", "choice_node"} {
		_, ok := doc.Targets.Lookup(pseudo)
		assert.False(t, ok, "pseudo-state %s should not be bindable", pseudo)
	}
	// Distinct parallel labels stay distinct and bindable.
	_, ok1 := doc.Targets.Lookup("choice_node->Done:ok")
	_, ok2 := doc.Targets.Lookup("choice_node->Done:retry")
	assert.True(t, ok1)
	assert.True(t, ok2)
	assert.Empty(t, doc.Targets.Ambiguous)

	// Duplicate transition selector moves to Ambiguous.
	ambigSrc := `stateDiagram-v2
    Lobby --> Matchmaking: queue
    Lobby --> Matchmaking: queue
`
	ambigDoc, err := Parse(ambigSrc)
	require.NoError(t, err)
	_, ok := ambigDoc.Targets.Lookup("Lobby->Matchmaking:queue")
	assert.False(t, ok)
	ambig, isAmbig := ambigDoc.Targets.IsAmbiguous("Lobby->Matchmaking:queue")
	require.True(t, isAmbig)
	assert.Equal(t, TargetStateTransition, ambig.Kind)
	assert.Len(t, ambig.Spans, 2)
}

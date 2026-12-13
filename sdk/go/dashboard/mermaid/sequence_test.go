// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSequenceEpicExampleAndObserveIDStability(t *testing.T) {
	source := `sequenceDiagram
    participant API as Checkout
    participant DB as Orders
    %% observe-id: lookup
    API->>DB: Fetch order
    DB-->>API: Result
`
	doc, err := Parse(source)
	require.NoError(t, err)
	require.NotNil(t, doc.Sequence)

	assert.Equal(t, SyntaxSequence, doc.Syntax)
	assert.Equal(t, "sequenceDiagram", doc.HeaderKeyword)
	require.Len(t, doc.Sequence.Participants, 2)
	require.Len(t, doc.Sequence.Statements, 2)
	assert.Equal(t, "lookup", doc.Sequence.Statements[0].Message.ObserveID)
	assert.Empty(t, doc.Sequence.Statements[1].Message.ObserveID)

	require.Len(t, doc.Targets.Bindable, 3)
	assert.Equal(t, "API", doc.Targets.Bindable[0].ID)
	assert.Equal(t, TargetSequenceParticipant, doc.Targets.Bindable[0].Kind)
	assert.Equal(t, "DB", doc.Targets.Bindable[1].ID)
	assert.Equal(t, TargetSequenceParticipant, doc.Targets.Bindable[1].Kind)
	assert.Equal(t, "lookup", doc.Targets.Bindable[2].ID)
	assert.Equal(t, TargetSequenceMessage, doc.Targets.Bindable[2].Kind)

	// Inserting an identical unannotated call before the annotated call keeps lookup bound only to the annotated call.
	withDuplicateCall := `sequenceDiagram
    participant API as Checkout
    participant DB as Orders
    API->>DB: Fetch order
    %% observe-id: lookup
    API->>DB: Fetch order
    DB-->>API: Result
`
	doc2, err := Parse(withDuplicateCall)
	require.NoError(t, err)
	require.Len(t, doc2.Sequence.Statements, 3)
	assert.Empty(t, doc2.Sequence.Statements[0].Message.ObserveID)
	assert.Equal(t, "lookup", doc2.Sequence.Statements[1].Message.ObserveID)
	assert.Empty(t, doc2.Sequence.Statements[2].Message.ObserveID)
}

func TestSequenceAllParticipantKinds26ArrowsAndFragments(t *testing.T) {
	source := `sequenceDiagram
    title Checkout Sequence
    accTitle: Checkout Sequence
    accDescr: Order fetch flow
    autonumber 10 5
    box rgba(200,220,255,0.2) Edge
      actor U as User
      participant API as Gateway
    end
    boundary B
    control C
    entity E
    database DB
    collections COL
    queue Q
    create participant W as Worker
    U->>+API: Start
    alt cache hit
      API-->>-U: Cached
    else cache miss
      par fanout
        API()->>()DB: Query
      and notify
        API->>Q: Enqueue
      end
    end
    critical payment
      API->>W: Charge
    option timeout
      W--xAPI: Failed
    end
    opt audit
      loop retry
        break fatal
          rect rgb(240,240,240)
            Note over API,DB: Retry<br/>budget
            activate W
            deactivate W
          end
        end
      end
    end
    destroy W
    autonumber off
`
	doc, err := Parse(source)
	require.NoError(t, err)
	seq := doc.Sequence
	assert.Equal(t, "Checkout Sequence", seq.Title)
	assert.Equal(t, "Checkout Sequence", seq.AccTitle)
	assert.Equal(t, "Order fetch flow", seq.AccDescr)
	require.Len(t, seq.Boxes, 1)
	assert.Equal(t, "Edge", seq.Boxes[0].Label)
	assert.Equal(t, "rgba(200,220,255,0.2)", seq.Boxes[0].Color)
	assert.Equal(t, []string{"U", "API"}, seq.Boxes[0].ParticipantIDs)
	require.Len(t, seq.Participants, 9)
	assert.Equal(t, SequenceParticipantActor, seq.Participants[0].Kind)
	assert.Equal(t, SequenceParticipantBoundary, seq.Participants[2].Kind)
	assert.Equal(t, SequenceParticipantControl, seq.Participants[3].Kind)
	assert.Equal(t, SequenceParticipantEntity, seq.Participants[4].Kind)
	assert.Equal(t, SequenceParticipantDatabase, seq.Participants[5].Kind)
	assert.Equal(t, SequenceParticipantCollections, seq.Participants[6].Kind)
	assert.Equal(t, SequenceParticipantQueue, seq.Participants[7].Kind)
	assert.True(t, seq.Participants[8].Created)
	assert.True(t, seq.Participants[8].Destroyed)

	// Verify all 26 official arrow operators.
	for _, spec := range sequenceArrowSpecs {
		arrowSrc := "sequenceDiagram\n  A" + spec.literal + "B: test\n"
		arrowDoc, arrowErr := Parse(arrowSrc)
		require.NoError(t, arrowErr, "arrow literal %s", spec.literal)
		require.Len(t, arrowDoc.Sequence.Statements, 1)
		require.NotNil(t, arrowDoc.Sequence.Statements[0].Message)
		assert.Equal(t, spec.kind, arrowDoc.Sequence.Statements[0].Message.Arrow, "arrow literal %s", spec.literal)
	}
}

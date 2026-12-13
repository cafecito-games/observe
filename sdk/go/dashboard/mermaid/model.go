// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

// Syntax identifies one of the four supported Mermaid diagram families.
type Syntax string

// Supported Mermaid diagram syntax families.
const (
	SyntaxFlowchart    Syntax = "flowchart"
	SyntaxArchitecture Syntax = "architecture"
	SyntaxSequence     Syntax = "sequence"
	SyntaxState        Syntax = "state"
)

// LabelKind classifies how a diagram label was authored.
type LabelKind string

// Supported label syntactic kinds.
const (
	LabelKindText     LabelKind = "text"
	LabelKindString   LabelKind = "string"
	LabelKindMarkdown LabelKind = "markdown"
)

// Label holds normalized label text and its syntactic origin.
type Label struct {
	Text string    `json:"text"`
	Kind LabelKind `json:"kind"`
}

// Document is the typed AST and bindable target inventory produced by Parse.
type Document struct {
	Syntax        Syntax
	HeaderKeyword string
	Flowchart     *FlowchartModel
	Architecture  *ArchitectureModel
	Sequence      *SequenceModel
	State         *StateModel
	Targets       TargetInventory
}

// FlowchartModel represents a parsed flowchart or graph diagram.
type FlowchartModel struct {
	Direction string
	Nodes     []FlowchartNode
	Edges     []FlowchartEdge
	Subgraphs []FlowchartSubgraph
	Classes   []FlowchartClassDef
	AccTitle  string
	AccDescr  string
}

// FlowchartNode represents a vertex in a flowchart.
type FlowchartNode struct {
	ID         string
	Label      Label
	Shape      string
	Classes    []string
	Styles     []string
	SubgraphID string
	Span       Span
}

// FlowchartEdge represents a directed or undirected edge in a flowchart.
type FlowchartEdge struct {
	ID            string
	UserDefinedID bool
	From          string
	To            string
	Stroke        string
	ArrowType     string
	Length        int
	Label         *Label
	Styles        []string
	Span          Span
}

// FlowchartSubgraph represents a subgraph container in a flowchart.
type FlowchartSubgraph struct {
	ID        string
	Title     Label
	Direction string
	ParentID  string
	NodeIDs   []string
	Classes   []string
	Span      Span
}

// FlowchartClassDef represents a classDef style declaration in a flowchart.
type FlowchartClassDef struct {
	ID     string
	Styles []string
	Span   Span
}

// ArchitectureSide represents a cardinal connection port on an architecture element.
type ArchitectureSide string

// Cardinal architecture connection ports.
const (
	ArchitectureSideLeft   ArchitectureSide = "L"
	ArchitectureSideRight  ArchitectureSide = "R"
	ArchitectureSideTop    ArchitectureSide = "T"
	ArchitectureSideBottom ArchitectureSide = "B"
)

// ArchitectureModel represents a parsed architecture or architecture-beta diagram.
type ArchitectureModel struct {
	Groups     []ArchitectureGroup
	Services   []ArchitectureService
	Junctions  []ArchitectureJunction
	Edges      []ArchitectureEdge
	Alignments []ArchitectureAlignment
	Title      string
	AccTitle   string
	AccDescr   string
}

// ArchitectureGroup represents a group container in an architecture diagram.
type ArchitectureGroup struct {
	ID            string
	Icon          string
	Label         string
	LabelMarkdown bool
	ParentID      string
	Span          Span
}

// ArchitectureService represents a service node in an architecture diagram.
type ArchitectureService struct {
	ID            string
	Icon          string
	IconText      string
	Label         string
	LabelMarkdown bool
	ParentID      string
	Span          Span
}

// ArchitectureJunction represents a layout junction in an architecture diagram.
type ArchitectureJunction struct {
	ID       string
	ParentID string
	Span     Span
}

// ArchitectureEdge represents a connection between two architecture elements.
type ArchitectureEdge struct {
	Selector      string
	LeftID        string
	LeftSide      ArchitectureSide
	LeftArrow     bool
	LeftGroup     bool
	RightID       string
	RightSide     ArchitectureSide
	RightArrow    bool
	RightGroup    bool
	Label         string
	LabelMarkdown bool
	Span          Span
}

// ArchitectureAlignment represents an align row/column directive in an architecture diagram.
type ArchitectureAlignment struct {
	Direction string
	Members   []string
	Span      Span
}

// SequenceParticipantKind classifies the eight official Mermaid sequence participant kinds.
type SequenceParticipantKind string

// Official Mermaid sequence participant kinds.
const (
	SequenceParticipantDefault     SequenceParticipantKind = "participant"
	SequenceParticipantActor       SequenceParticipantKind = "actor"
	SequenceParticipantBoundary    SequenceParticipantKind = "boundary"
	SequenceParticipantControl     SequenceParticipantKind = "control"
	SequenceParticipantEntity      SequenceParticipantKind = "entity"
	SequenceParticipantDatabase    SequenceParticipantKind = "database"
	SequenceParticipantCollections SequenceParticipantKind = "collections"
	SequenceParticipantQueue       SequenceParticipantKind = "queue"
)

// SequenceArrowKind classifies all 26 official Mermaid sequence arrow operators.
type SequenceArrowKind string

// Official Mermaid sequence arrow kinds.
const (
	SequenceArrowSolidOpen                SequenceArrowKind = "solid_open"
	SequenceArrowDottedOpen               SequenceArrowKind = "dotted_open"
	SequenceArrowSolid                    SequenceArrowKind = "solid"
	SequenceArrowSolidTop                 SequenceArrowKind = "solid_top"
	SequenceArrowSolidBottom              SequenceArrowKind = "solid_bottom"
	SequenceArrowStickTop                 SequenceArrowKind = "stick_top"
	SequenceArrowStickBottom              SequenceArrowKind = "stick_bottom"
	SequenceArrowSolidTopDotted           SequenceArrowKind = "solid_top_dotted"
	SequenceArrowSolidBottomDotted        SequenceArrowKind = "solid_bottom_dotted"
	SequenceArrowStickTopDotted           SequenceArrowKind = "stick_top_dotted"
	SequenceArrowStickBottomDotted        SequenceArrowKind = "stick_bottom_dotted"
	SequenceArrowSolidTopReverse          SequenceArrowKind = "solid_arrow_top_reverse"
	SequenceArrowSolidBottomReverse       SequenceArrowKind = "solid_arrow_bottom_reverse"
	SequenceArrowStickTopReverse          SequenceArrowKind = "stick_arrow_top_reverse"
	SequenceArrowStickBottomReverse       SequenceArrowKind = "stick_arrow_bottom_reverse"
	SequenceArrowSolidTopReverseDotted    SequenceArrowKind = "solid_arrow_top_reverse_dotted"
	SequenceArrowSolidBottomReverseDotted SequenceArrowKind = "solid_arrow_bottom_reverse_dotted"
	SequenceArrowStickTopReverseDotted    SequenceArrowKind = "stick_arrow_top_reverse_dotted"
	SequenceArrowStickBottomReverseDotted SequenceArrowKind = "stick_arrow_bottom_reverse_dotted"
	SequenceArrowBidirectionalSolid       SequenceArrowKind = "bidirectional_solid"
	SequenceArrowDotted                   SequenceArrowKind = "dotted"
	SequenceArrowBidirectionalDotted      SequenceArrowKind = "bidirectional_dotted"
	SequenceArrowSolidCross               SequenceArrowKind = "solid_cross"
	SequenceArrowDottedCross              SequenceArrowKind = "dotted_cross"
	SequenceArrowSolidPoint               SequenceArrowKind = "solid_point"
	SequenceArrowDottedPoint              SequenceArrowKind = "dotted_point"
)

// SequenceModel represents a parsed sequenceDiagram.
type SequenceModel struct {
	Participants []SequenceParticipant
	Boxes        []SequenceBox
	Statements   []SequenceStatement
	Title        string
	AccTitle     string
	AccDescr     string
}

// SequenceParticipant represents a declared or implicitly referenced participant.
type SequenceParticipant struct {
	ID        string
	Label     string
	Kind      SequenceParticipantKind
	BoxIndex  *int
	Created   bool
	Destroyed bool
	Span      Span
}

// SequenceBox represents a box grouping participants in a sequence diagram.
type SequenceBox struct {
	Label          string
	Color          string
	ParticipantIDs []string
	Span           Span
}

// SequenceStatement is one ordered statement inside a sequence diagram body or block.
// Exactly one pointer field is non-nil.
type SequenceStatement struct {
	Message    *SequenceMessage
	Note       *SequenceNote
	Activation *SequenceActivation
	Fragment   *SequenceFragment
	Rect       *SequenceRect
	Autonumber *SequenceAutonumber
}

// SequenceMessage represents a message sent between two participants.
type SequenceMessage struct {
	ObserveID         string
	From              string
	To                string
	Arrow             SequenceArrowKind
	Text              string
	ActivateTarget    bool
	DeactivateSource  bool
	CentralConnection bool
	Span              Span
}

// SequenceNote represents a Note left of / right of / over participants.
type SequenceNote struct {
	Placement    string
	Participants []string
	Text         string
	Span         Span
}

// SequenceActivation represents an explicit activate or deactivate statement.
type SequenceActivation struct {
	Active      bool
	Participant string
	Span        Span
}

// SequenceFragment represents a loop/alt/opt/par/par_over/critical/break block.
type SequenceFragment struct {
	Kind     string
	Label    string
	Sections []SequenceFragmentSection
	Span     Span
}

// SequenceFragmentSection is one branch inside a SequenceFragment.
type SequenceFragmentSection struct {
	Label      string
	Statements []SequenceStatement
}

// SequenceRect represents a rect highlight block.
type SequenceRect struct {
	Color      string
	Statements []SequenceStatement
	Span       Span
}

// SequenceAutonumber represents an autonumber statement.
type SequenceAutonumber struct {
	Visible bool
	Start   *int
	Step    *int
	Span    Span
}

// StateKind classifies a state node in a stateDiagram.
type StateKind string

// Supported state node kinds.
const (
	StateKindPlain     StateKind = "plain"
	StateKindComposite StateKind = "composite"
	StateKindStart     StateKind = "start"
	StateKindEnd       StateKind = "end"
	StateKindFork      StateKind = "fork"
	StateKindJoin      StateKind = "join"
	StateKindChoice    StateKind = "choice"
)

// StateModel represents a parsed stateDiagram or stateDiagram-v2.
type StateModel struct {
	Direction            string
	States               []StateNode
	Regions              []StateRegion
	Transitions          []StateTransition
	Notes                []StateNote
	Classes              []StateClassDef
	HideEmptyDescription bool
	AccTitle             string
	AccDescr             string
}

// StateNode represents a state in a state diagram.
type StateNode struct {
	ID           string
	Kind         StateKind
	Descriptions []string
	ParentID     string
	Direction    string
	Classes      []string
	Styles       []string
	Span         Span
}

// StateRegion represents a concurrency region delimited by -- inside a composite state.
type StateRegion struct {
	ID        string
	ParentID  string
	Direction string
	Span      Span
}

// StateTransition represents a directed transition in a state diagram.
type StateTransition struct {
	Selector    string
	From        string
	To          string
	FromDisplay string
	ToDisplay   string
	Label       string
	Span        Span
}

// StateNote represents an attached or floating note in a state diagram.
type StateNote struct {
	Target   string
	Side     string
	Text     string
	Floating bool
	Span     Span
}

// StateClassDef represents a classDef declaration in a state diagram.
type StateClassDef struct {
	ID     string
	Styles []string
	Span   Span
}

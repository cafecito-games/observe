// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/cafecito-games/observe/sdk/go/client"
)

const (
	defaultWidth           = 120
	defaultHeight          = 36
	defaultRefreshInterval = 5 * time.Second
	maxTailBuffer          = 200
)

type tailController struct {
	mu         sync.Mutex
	generation uint64
	cancel     context.CancelFunc
}

func (tc *tailController) next() (context.Context, uint64) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if tc.cancel != nil {
		tc.cancel()
	}
	tc.generation++
	ctx, cancel := context.WithCancel(context.Background())
	tc.cancel = cancel
	return ctx, tc.generation
}

func (tc *tailController) stop() {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if tc.cancel != nil {
		tc.cancel()
		tc.cancel = nil
	}
	tc.generation++
}

func (tc *tailController) currentGeneration() uint64 {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.generation
}

// Model is the Bubble Tea state machine for the Observe interactive TUI.
type Model struct {
	source          DataSource
	opts            Options
	styles          theme
	now             func() time.Time
	width           int
	height          int
	activeTab       Tab
	timeRangeIdx    int
	live            bool
	offline         bool
	refreshInterval time.Duration

	project  string
	service  string
	serverID string
	projects []client.ProjectSummary

	loading      bool
	lastErr      string
	statusMsg    string
	showHelp     bool
	searchActive bool
	searchInput  string

	overview overviewState
	metrics  metricsState
	logs     logsState
	issues   issuesState
	traces   tracesState
	alerts   alertsState

	tail *tailController
}

// NewModel initializes a TUI Model suitable for interactive execution or headless testing.
func NewModel(source DataSource, opts Options) Model {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	refresh := opts.RefreshInterval
	if refresh <= 0 {
		refresh = defaultRefreshInterval
	}
	activeTab := opts.InitialTab
	if activeTab < TabOverview || activeTab > TabAlerts {
		activeTab = TabOverview
	}

	return Model{
		source:          source,
		opts:            opts,
		styles:          defaultTheme(),
		now:             nowFn,
		width:           defaultWidth,
		height:          defaultHeight,
		activeTab:       activeTab,
		timeRangeIdx:    resolveTimeRangeIndex(opts.TimeRange),
		live:            !opts.Offline,
		offline:         opts.Offline,
		refreshInterval: refresh,
		project:         opts.Project,
		service:         opts.Service,
		serverID:        opts.ServerID,
		metrics:         newMetricsState(),
		logs:            newLogsState(),
		issues:          newIssuesState(),
		tail:            &tailController{},
	}
}

// Close cancels any active background log tailing stream.
func (m Model) Close() {
	if m.tail != nil {
		m.tail.stop()
	}
}

// ActiveTab returns the currently selected tab.
func (m Model) ActiveTab() Tab {
	return m.activeTab
}

// TimeRangeLabel returns the active lookback range label (e.g. "1h").
func (m Model) TimeRangeLabel() string {
	return timeRanges[m.timeRangeIdx].Label
}

// IsLive reports whether live auto-refresh / tailing is currently enabled.
func (m Model) IsLive() bool {
	return m.live && !m.offline
}

// Init kicks off initial data fetching and the live refresh ticker.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.loadProjectsCmd(),
		m.loadActiveTabCmd(),
	}
	if m.IsLive() {
		cmds = append(cmds, m.scheduleRefreshCmd())
		if m.activeTab == TabLogs {
			cmds = append(cmds, m.startTailCmd())
		}
	}
	return tea.Batch(cmds...)
}

// Update handles Bubble Tea input events, window resizes, and async data responses.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case refreshTickMsg:
		if !m.IsLive() {
			return m, nil
		}
		return m, tea.Batch(m.loadActiveTabCmd(), m.scheduleRefreshCmd())

	case projectsLoadedMsg:
		if msg.err == nil {
			m.projects = msg.projects
		}
		return m, nil

	case overviewLoadedMsg:
		m.finishLoading(msg.err)
		m.overview.tickDuration = msg.tickDuration
		m.overview.systemMs = msg.systemMs
		m.overview.players = msg.players
		m.overview.ecsMemory = msg.ecsMemory
		m.overview.stats = msg.stats
		m.overview.alerts = msg.alerts
		m.overview.logs = msg.logs
		return m, nil

	case metricNamesLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.metrics.names = msg.names
		filtered := m.metrics.filteredNames()
		if len(filtered) == 0 {
			m.metrics.selected = 0
			m.metrics.detail = nil
			return m, nil
		}
		if m.metrics.selected >= len(filtered) {
			m.metrics.selected = len(filtered) - 1
		}
		return m, m.loadSelectedMetricCmd()

	case metricDetailLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.metrics.detail = msg.result
		return m, nil

	case logsLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		if msg.page != nil {
			m.logs.records = msg.page.Logs
			m.logs.hasMore = msg.page.HasMore
		} else {
			m.logs.records = nil
			m.logs.hasMore = false
		}
		m.clampLogsSelection()
		return m, nil

	case tailStartedMsg:
		if msg.generation != m.tail.currentGeneration() {
			return m, nil
		}
		if !msg.supported || msg.records == nil {
			m.logs.tailSupported = false
			m.logs.tailActive = false
			return m, nil
		}
		m.logs.tailSupported = true
		m.logs.tailActive = true
		return m, waitNextTailLogCmd(msg.generation, msg.records, msg.errs)

	case tailLogMsg:
		if msg.generation != m.tail.currentGeneration() {
			return m, nil
		}
		m.logs.records = append([]client.LogRecord{msg.record}, m.logs.records...)
		if len(m.logs.records) > maxTailBuffer {
			m.logs.records = m.logs.records[:maxTailBuffer]
		}
		m.clampLogsSelection()
		return m, waitNextTailLogCmd(msg.generation, msg.records, msg.errs)

	case tailEndedMsg:
		if msg.generation != m.tail.currentGeneration() {
			return m, nil
		}
		m.logs.tailActive = false
		if msg.err != nil {
			m.logs.tailSupported = false
			m.statusMsg = "Live tail unavailable: " + msg.err.Error()
		}
		return m, nil

	case issuesLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.issues.items = msg.issues
		m.clampIssuesSelection()
		return m, nil

	case issueDetailLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.issues.detail = msg.detail
		m.issues.drawerOpen = true
		m.issues.attachmentName = ""
		m.issues.attachmentJSON = ""
		if cmd := m.loadPreviewAttachmentCmd(); cmd != nil {
			return m, cmd
		}
		return m, nil

	case attachmentLoadedMsg:
		if msg.err != nil {
			m.issues.attachmentName = msg.filename
			m.issues.attachmentJSON = "failed to load attachment: " + msg.err.Error()
			return m, nil
		}
		m.issues.attachmentName = msg.filename
		m.issues.attachmentJSON = prettyJSONOrRaw(msg.data)
		return m, nil

	case issueUpdatedMsg:
		if msg.err != nil {
			m.lastErr = msg.err.Error()
			return m, nil
		}
		m.lastErr = ""
		if msg.issue != nil {
			m.statusMsg = fmt.Sprintf("Issue %s marked %s", msg.issue.GroupID, msg.issue.Status)
			for i := range m.issues.items {
				if m.issues.items[i].GroupID == msg.issue.GroupID {
					m.issues.items[i].Status = msg.issue.Status
				}
			}
			if m.issues.detail != nil && m.issues.detail.Issue.GroupID == msg.issue.GroupID {
				m.issues.detail.Issue.Status = msg.issue.Status
			}
		}
		return m, nil

	case issueGitHubFiledMsg:
		m.issues.filingInFlight = false
		if msg.err != nil {
			if m.statusMsg == "Filing GitHub issue..." {
				m.statusMsg = ""
			}
			m.lastErr = formatTUIGitHubFilingError(msg.err)
			return m, nil
		}
		m.lastErr = ""
		if msg.response != nil {
			link := msg.response.IssueGitHubLink
			m.statusMsg = fmt.Sprintf("Filed GitHub issue %s", formatTUIGitHubLink(link))
			for i := range m.issues.items {
				if m.issues.items[i].GroupID == msg.groupID {
					m.issues.items[i].GitHubIssues = appendUniqueGitHubLink(m.issues.items[i].GitHubIssues, link)
				}
			}
			if m.issues.detail != nil && m.issues.detail.Issue.GroupID == msg.groupID {
				m.issues.detail.Issue.GitHubIssues = appendUniqueGitHubLink(m.issues.detail.Issue.GitHubIssues, link)
			}
		}
		return m, nil

	case feedbackLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.issues.feedback = msg.items
		m.clampIssuesSelection()
		return m, nil

	case tracesLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.traces.transactions = msg.transactions
		m.traces.sessions = msg.sessions
		m.clampTracesSelection()
		return m, nil

	case traceDetailLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.traces.detail = msg.bundle
		m.traces.drawerOpen = true
		return m, nil

	case alertsLoadedMsg:
		if !m.finishLoading(msg.err) {
			return m, nil
		}
		m.alerts.snapshot = msg.alerts
		m.alerts.stats = msg.stats
		m.clampAlertsSelection()
		return m, nil
	}

	return m, nil
}

func (m *Model) finishLoading(err error) bool {
	m.loading = false
	if m.statusMsg == "Refreshing..." {
		m.statusMsg = ""
	}
	if err != nil {
		m.lastErr = err.Error()
		return false
	}
	m.lastErr = ""
	return true
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if key == "ctrl+c" {
		m.Close()
		return m, tea.Quit
	}

	if m.searchActive {
		return m.handleSearchKey(msg)
	}

	if m.issues.filingPromptActive {
		return m.handleGitHubFilingKey(msg)
	}

	if m.showHelp {
		switch key {
		case "esc", "?", "q":
			m.showHelp = false
		}
		return m, nil
	}

	switch key {
	case "q":
		m.Close()
		return m, tea.Quit
	case "?":
		m.showHelp = true
		return m, nil
	case "1":
		return m.switchTab(TabOverview)
	case "2":
		return m.switchTab(TabMetrics)
	case "3":
		return m.switchTab(TabLogs)
	case "4":
		return m.switchTab(TabIssues)
	case "5":
		return m.switchTab(TabTraces)
	case "6":
		return m.switchTab(TabAlerts)
	case "t":
		m.timeRangeIdx = (m.timeRangeIdx + 1) % len(timeRanges)
		m.statusMsg = "Range: " + m.TimeRangeLabel()
		m.loading = true
		return m, m.loadActiveTabCmd()
	case "r":
		m.loading = true
		m.statusMsg = "Refreshing..."
		return m, m.loadActiveTabCmd()
	case " ":
		if m.offline {
			m.statusMsg = "Offline archive mode (live updates disabled)"
			return m, nil
		}
		m.live = !m.live
		if m.live {
			m.statusMsg = "Live updates resumed"
			cmds := []tea.Cmd{m.scheduleRefreshCmd()}
			if m.activeTab == TabLogs {
				cmds = append(cmds, m.startTailCmd())
			}
			return m, tea.Batch(cmds...)
		}
		m.statusMsg = "Live updates paused"
		m.tail.stop()
		m.logs.tailActive = false
		return m, nil
	case "p":
		if len(m.projects) > 0 {
			m.cycleProject()
			m.loading = true
			return m, m.loadActiveTabCmd()
		}
		return m, nil
	case "/":
		m.searchActive = true
		m.searchInput = m.currentSearchText()
		return m, nil
	case "esc":
		return m.handleEscape()
	case "j", "down":
		return m.moveSelection(1)
	case "k", "up":
		return m.moveSelection(-1)
	case "enter":
		return m.handleEnter()
	case "a":
		if m.activeTab == TabMetrics {
			m.metrics.cycleAggregation()
			m.loading = true
			return m, m.loadSelectedMetricCmd()
		}
	case "l":
		if m.activeTab == TabLogs {
			m.logs.cycleLevelFilter()
			m.loading = true
			cmds := []tea.Cmd{m.loadLogsCmd()}
			if m.IsLive() {
				cmds = append(cmds, m.startTailCmd())
			}
			return m, tea.Batch(cmds...)
		}
	case "T":
		if m.activeTab == TabLogs {
			return m.jumpToSelectedLogTrace()
		}
	case "x":
		if m.activeTab == TabIssues && !m.issues.showFeedback {
			return m.updateSelectedIssueStatus(client.IssueStatusResolved)
		}
	case "i":
		if m.activeTab == TabIssues && !m.issues.showFeedback {
			return m.updateSelectedIssueStatus(client.IssueStatusIgnored)
		}
	case "g":
		if m.activeTab == TabIssues && !m.issues.showFeedback {
			return m.openGitHubFilingPrompt()
		}
	case "f", "tab":
		if m.activeTab == TabIssues {
			m.issues.showFeedback = !m.issues.showFeedback
			m.issues.drawerOpen = false
			m.issues.filingPromptActive = false
			m.loading = true
			return m, m.loadIssuesTabCmd()
		}
	}

	return m, nil
}

func (m Model) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.searchActive = false
		return m, nil
	case tea.KeyEnter:
		m.searchActive = false
		return m.applySearch(strings.TrimSpace(m.searchInput))
	case tea.KeyBackspace:
		runes := []rune(m.searchInput)
		if len(runes) > 0 {
			m.searchInput = string(runes[:len(runes)-1])
		}
		return m, nil
	case tea.KeySpace:
		m.searchInput += " "
		return m, nil
	case tea.KeyRunes:
		m.searchInput += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m Model) currentSearchText() string {
	switch m.activeTab {
	case TabMetrics:
		return m.metrics.filter
	case TabLogs:
		return m.logs.search
	case TabIssues:
		return m.issues.search
	case TabTraces:
		return m.traces.search
	default:
		return ""
	}
}

func (m Model) applySearch(query string) (tea.Model, tea.Cmd) {
	switch m.activeTab {
	case TabMetrics:
		m.metrics.filter = query
		m.metrics.selected = 0
		m.loading = true
		return m, m.loadSelectedMetricCmd()
	case TabLogs:
		m.logs.search = query
		m.logs.selected = 0
		m.loading = true
		cmds := []tea.Cmd{m.loadLogsCmd()}
		if m.IsLive() {
			cmds = append(cmds, m.startTailCmd())
		}
		return m, tea.Batch(cmds...)
	case TabIssues:
		m.issues.search = query
		m.issues.selected = 0
		m.loading = true
		return m, m.loadIssuesTabCmd()
	case TabTraces:
		m.traces.search = query
		m.traces.selected = 0
		m.loading = true
		return m, m.loadTracesCmd()
	default:
		m.statusMsg = "Search applies to Metrics, Logs, Issues, and Traces tabs"
		return m, nil
	}
}

func (m Model) handleEscape() (tea.Model, tea.Cmd) {
	switch m.activeTab {
	case TabLogs:
		if m.logs.drawerOpen {
			m.logs.drawerOpen = false
			return m, nil
		}
		if m.logs.search != "" {
			m.logs.search = ""
			m.loading = true
			return m, m.loadLogsCmd()
		}
	case TabIssues:
		if m.issues.drawerOpen {
			m.issues.drawerOpen = false
			return m, nil
		}
		if m.issues.search != "" {
			m.issues.search = ""
			m.loading = true
			return m, m.loadIssuesTabCmd()
		}
	case TabTraces:
		if m.traces.drawerOpen {
			m.traces.drawerOpen = false
			return m, nil
		}
		if m.traces.search != "" {
			m.traces.search = ""
			m.loading = true
			return m, m.loadTracesCmd()
		}
	case TabMetrics:
		if m.metrics.filter != "" {
			m.metrics.filter = ""
			m.metrics.selected = 0
			return m, m.loadSelectedMetricCmd()
		}
	}
	return m, nil
}

func (m Model) switchTab(next Tab) (tea.Model, tea.Cmd) {
	if m.activeTab == next {
		return m, nil
	}
	if m.activeTab == TabLogs {
		m.tail.stop()
		m.logs.tailActive = false
	}
	m.activeTab = next
	m.loading = true
	m.statusMsg = ""
	cmds := []tea.Cmd{m.loadActiveTabCmd()}
	if next == TabLogs && m.IsLive() {
		cmds = append(cmds, m.startTailCmd())
	}
	return m, tea.Batch(cmds...)
}

func (m Model) moveSelection(delta int) (tea.Model, tea.Cmd) {
	switch m.activeTab {
	case TabMetrics:
		filtered := m.metrics.filteredNames()
		if len(filtered) == 0 {
			return m, nil
		}
		m.metrics.selected = clampSelection(m.metrics.selected+delta, len(filtered))
		m.loading = true
		return m, m.loadSelectedMetricCmd()
	case TabLogs:
		m.logs.selected = clampSelection(m.logs.selected+delta, len(m.logs.records))
	case TabIssues:
		if m.issues.showFeedback {
			m.issues.selected = clampSelection(m.issues.selected+delta, len(m.issues.feedback))
		} else {
			m.issues.selected = clampSelection(m.issues.selected+delta, len(m.issues.items))
		}
	case TabTraces:
		m.traces.selected = clampSelection(m.traces.selected+delta, len(m.traces.transactions))
	case TabAlerts:
		if m.alerts.snapshot != nil {
			m.alerts.selected = clampSelection(m.alerts.selected+delta, len(m.alerts.snapshot.States))
		}
	}
	return m, nil
}

func (m Model) handleEnter() (tea.Model, tea.Cmd) {
	switch m.activeTab {
	case TabLogs:
		if len(m.logs.records) > 0 {
			m.logs.drawerOpen = !m.logs.drawerOpen
		}
	case TabIssues:
		if m.issues.showFeedback {
			if len(m.issues.feedback) > 0 {
				m.issues.drawerOpen = !m.issues.drawerOpen
			}
			return m, nil
		}
		if len(m.issues.items) > 0 && m.issues.selected < len(m.issues.items) {
			m.loading = true
			return m, m.loadIssueDetailCmd(m.issues.items[m.issues.selected].GroupID)
		}
	case TabTraces:
		if len(m.traces.transactions) > 0 && m.traces.selected < len(m.traces.transactions) {
			traceID := m.traces.transactions[m.traces.selected].TraceID
			if traceID != "" {
				m.loading = true
				return m, m.loadTraceDetailCmd(traceID)
			}
		}
	}
	return m, nil
}

func (m *Model) cycleProject() {
	if len(m.projects) == 0 {
		return
	}
	if m.project == "" {
		m.project = m.projects[0].Slug
		m.statusMsg = "Project: " + m.project
		return
	}
	for i, p := range m.projects {
		if p.Slug == m.project || p.ID == m.project {
			if i+1 < len(m.projects) {
				m.project = m.projects[i+1].Slug
				m.statusMsg = "Project: " + m.project
			} else {
				m.project = ""
				m.statusMsg = "Project: all"
			}
			return
		}
	}
	m.project = ""
	m.statusMsg = "Project: all"
}

func (m Model) timeWindow() (time.Time, time.Time, time.Duration) {
	tr := timeRanges[m.timeRangeIdx]
	to := m.now().UTC()
	from := to.Add(-tr.Duration)
	return from, to, tr.Step
}

func (m Model) loadProjectsCmd() tea.Cmd {
	source := m.source
	return func() tea.Msg {
		if source == nil {
			return projectsLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		projects, err := source.ListProjects(ctx)
		return projectsLoadedMsg{projects: projects, err: err}
	}
}

func (m Model) loadActiveTabCmd() tea.Cmd {
	switch m.activeTab {
	case TabOverview:
		return m.loadOverviewCmd()
	case TabMetrics:
		return m.loadMetricNamesCmd()
	case TabLogs:
		return m.loadLogsCmd()
	case TabIssues:
		return m.loadIssuesTabCmd()
	case TabTraces:
		return m.loadTracesCmd()
	case TabAlerts:
		return m.loadAlertsCmd()
	default:
		return nil
	}
}

func (m Model) scheduleRefreshCmd() tea.Cmd {
	interval := m.refreshInterval
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return refreshTickMsg(t)
	})
}

// View renders the full terminal UI for the active tab.
func (m Model) View() string {
	width := max(m.width, 40)

	sections := []string{
		m.renderHeader(width),
		m.renderTabBar(width),
	}

	if m.searchActive {
		sections = append(sections, m.styles.searchBar.Width(max(width-2, 20)).Render("/ "+m.searchInput+"▌"))
	}

	if m.lastErr != "" {
		sections = append(sections, m.styles.errBadge.Render("Error: "+m.lastErr))
	}

	if m.showHelp {
		sections = append(sections, m.renderHelpOverlay(width))
	} else {
		bodyWidth := max(width-2, 36)
		bodyHeight := max(m.height-8, 12)
		switch m.activeTab {
		case TabOverview:
			sections = append(sections, m.renderOverview(bodyWidth, bodyHeight))
		case TabMetrics:
			sections = append(sections, m.renderMetrics(bodyWidth, bodyHeight))
		case TabLogs:
			sections = append(sections, m.renderLogs(bodyWidth, bodyHeight))
		case TabIssues:
			sections = append(sections, m.renderIssues(bodyWidth, bodyHeight))
		case TabTraces:
			sections = append(sections, m.renderTraces(bodyWidth, bodyHeight))
		case TabAlerts:
			sections = append(sections, m.renderAlerts(bodyWidth, bodyHeight))
		}
	}

	sections = append(sections, m.renderFooter(width))
	return strings.Join(sections, "\n")
}

func (m Model) renderHeader(width int) string {
	brand := m.styles.brand.Render("OBSERVE")

	projectLabel := m.project
	if projectLabel == "" {
		projectLabel = "all"
	}
	filterParts := []string{"project:" + projectLabel}
	if m.service != "" {
		filterParts = append(filterParts, "svc:"+m.service)
	}
	if m.serverID != "" {
		filterParts = append(filterParts, "server:"+m.serverID)
	}
	filterPill := m.styles.filterPill.Render(strings.Join(filterParts, "  "))

	rangeLabels := make([]string, len(timeRanges))
	for i, tr := range timeRanges {
		if i == m.timeRangeIdx {
			rangeLabels[i] = "[" + tr.Label + "]"
		} else {
			rangeLabels[i] = tr.Label
		}
	}
	rangePill := m.styles.rangePill.Render(strings.Join(rangeLabels, "|"))

	var statusBadge string
	switch {
	case m.offline:
		statusBadge = m.styles.offlineBadge.Render("OFFLINE")
	case m.live:
		statusBadge = m.styles.liveBadge.Render("LIVE")
	default:
		statusBadge = m.styles.pausedBadge.Render("PAUSED")
	}

	left := brand + "  " + filterPill
	right := rangePill + " " + statusBadge
	gap := max(width-lipgloss.Width(left)-lipgloss.Width(right)-2, 1)
	return m.styles.headerBar.Width(width).Render(left + strings.Repeat(" ", gap) + right)
}

func (m Model) renderTabBar(width int) string {
	parts := make([]string, len(tabLabels))
	for i, label := range tabLabels {
		if Tab(i) == m.activeTab {
			parts[i] = m.styles.tabActive.Render(label)
		} else {
			parts[i] = m.styles.tabInactive.Render(label)
		}
	}
	bar := strings.Join(parts, " ")
	if m.loading {
		bar += "  " + m.styles.accent.Render("loading...")
	} else if m.statusMsg != "" {
		bar += "  " + m.styles.muted.Render(truncateText(m.statusMsg, max(width-lipgloss.Width(bar)-4, 12)))
	}
	return bar
}

func (m Model) renderFooter(width int) string {
	common := "1-6 tabs  j/k nav  / search  t range  r refresh  space live/pause  enter detail  esc close  ? help  q quit"
	extra := ""
	switch m.activeTab {
	case TabMetrics:
		extra = "a agg  "
	case TabLogs:
		extra = "l level  T trace  "
	case TabIssues:
		extra = "x resolve  i ignore  g github  f issues/feedback  "
	}
	if len(m.projects) > 0 {
		extra += "p project  "
	}
	return m.styles.footer.Render(truncateText(extra+common, max(width-2, 20)))
}

func (m Model) renderHelpOverlay(width int) string {
	lines := []string{
		m.styles.panelTitle.Render("Observe TUI Keybindings"),
		"",
		"  1 - 6        Switch views (Overview, Metrics, Logs, Issues, Traces, Alerts)",
		"  j / k / ↑↓   Move selection",
		"  enter        Open/toggle detail drawer",
		"  esc          Close drawer, help, or clear search",
		"  /            Search / filter current view",
		"  t            Cycle time range (15m | 1h | 6h | 24h | 7d)",
		"  r            Refresh current view",
		"  space        Pause / resume live auto-refresh and log tailing",
		"  p            Cycle active project filter",
		"  a            (Metrics) Cycle aggregation (p50/p95/p99/avg/max/rate)",
		"  l            (Logs) Cycle log level filter",
		"  T            (Logs) Jump to correlated trace in Traces view",
		"  x / i        (Issues) Resolve or ignore selected issue",
		"  g            (Issues) File a GitHub issue with optional triage note",
		"  f / tab      (Issues) Toggle Issues vs /bug Player Feedback sub-tab",
		"  ?            Toggle this help overlay",
		"  q / ctrl+c   Quit",
	}
	return m.styles.helpModal.Width(min(max(width-4, 40), 84)).Render(strings.Join(lines, "\n"))
}

func clampSelection(idx, length int) int {
	if length <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= length {
		return length - 1
	}
	return idx
}

func truncateText(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen == 1 {
		return "…"
	}
	return string(runes[:maxLen-1]) + "…"
}

func formatLevelBadge(styles theme, level string) string {
	upper := strings.ToUpper(strings.TrimSpace(level))
	if upper == "" {
		upper = "INFO"
	}
	padded := fmt.Sprintf("%-5s", truncateText(upper, 5))
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "error", "fatal", "critical":
		return styles.errBadge.Render(padded)
	case "warn", "warning":
		return styles.warnBadge.Render(padded)
	case "debug", "trace":
		return styles.muted.Render(padded)
	default:
		return styles.infoBadge.Render(padded)
	}
}

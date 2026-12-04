package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/doctor"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/money"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/usage"
)

type screen int

const (
	screenDash screen = iota
	screenCreate
	screenSession
	screenCosts
	screenSetup
	screenSettings
)

type dialog struct {
	prompt  string
	yesText string
	noText  string
	yes     func() tea.Cmd
}

type hit struct {
	x, y, w int
	action  string
	index   int
}

type canvas struct {
	b    strings.Builder
	y    int
	hits *[]hit
}

func (c *canvas) writeln(s string) {
	c.b.WriteString(s)
	c.b.WriteByte('\n')
	c.y++
}

func (c *canvas) hit(action string, index int) {
	if c.hits == nil {
		return
	}
	*c.hits = append(*c.hits, hit{y: c.y, action: action, index: index})
}

func (c *canvas) hitSpan(x, w int, action string, index int) {
	if c.hits == nil {
		return
	}
	*c.hits = append(*c.hits, hit{x: x, y: c.y, w: w, action: action, index: index})
}

type Model struct {
	svc      *session.Service
	paths    config.Paths
	settings config.Settings
	keys     KeyMap
	help     help.Model
	screen   screen
	stack    []screen
	helpOpen bool
	hits     *[]hit

	views         []session.View
	cursor        int
	month         usage.Summary
	width, height int
	err           string
	notice        string
	lastErr       string
	confirm       *dialog
	showArchived  bool

	step           int
	repo           textinput.Model
	repos          []gitx.Repository
	repoFilter     string
	repoCursor     int
	otherPath      bool
	branches       []gitx.Branch
	branchCursor   int
	branchName     string
	choiceCursor   int
	useExisting    bool
	providerCursor int
	models         []string
	modelCursor    int
	manualModel    bool
	modelNote      string
	model          textinput.Model
	name           textinput.Model

	current   session.View
	gitStatus string
	input     textinput.Model
	vp        viewport.Model
	prMode    string
	prTitle   string

	setupStep    int
	setupSub     int
	repoSeq      int
	repoHint     string
	repoOK       bool
	advanceRepo  bool
	reposAbs     string
	checks       []doctor.Check
	checkCursor  int
	logins       []doctor.Login
	loginCursor  int
	presetCursor int

	settingsCursor int
	settingsMode   string
	keyCursor      int
	recording      bool
	settingsInput  textinput.Model
}

type listedMsg struct {
	views []session.View
	month usage.Summary
	err   error
}
type openedMsg struct {
	view      session.View
	gitStatus string
	err       error
}
type branchesMsg struct {
	branches []gitx.Branch
	err      error
}
type modelsMsg struct {
	models []string
	manual bool
	note   string
	err    error
}
type createdMsg struct {
	view session.View
	err  error
}
type actionMsg struct{ err error }
type toolMsg struct{ err error }
type tickMsg struct{}
type reposMsg struct {
	repos []gitx.Repository
	err   error
}
type repoCheckMsg struct {
	seq   int
	path  string
	count int
	err   error
}

func New(svc *session.Service, paths config.Paths, settings config.Settings, forceSetup bool) Model {
	repo := textinput.New()
	repo.Prompt = "Repository path: "
	repo.CharLimit = 500
	model := textinput.New()
	model.Prompt = "Model: "
	model.CharLimit = 200
	name := textinput.New()
	name.Prompt = "Session name: "
	name.CharLimit = 80
	input := textinput.New()
	input.Prompt = "> "
	input.CharLimit = 4000
	settingsInput := textinput.New()
	settingsInput.CharLimit = 500
	if settings.ReposDir != "" {
		repo.SetValue(settings.ReposDir)
		settingsInput.SetValue(settings.ReposDir)
	} else if guess := config.GuessReposDir(); guess != "" {
		repo.SetValue(guess)
		settingsInput.SetValue(guess)
	}
	keys := NewKeyMap(settings.Preset)
	keys.ApplyOverrides(settings.Keys)
	scr := screenDash
	if forceSetup || !settings.SetupComplete {
		scr = screenSetup
	}
	m := Model{
		svc: svc, paths: paths, settings: settings, keys: keys, help: help.New(),
		screen: scr, hits: &[]hit{},
		repo: repo, model: model, name: name, input: input, settingsInput: settingsInput,
		vp: viewport.New(80, 20),
	}
	if settings.Preset == "simple" {
		m.presetCursor = 1
	}
	return m
}

func (m Model) Init() tea.Cmd {
	if m.screen == screenSetup {
		return nil
	}
	return tea.Batch(m.loadDash(), tick())
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) loadDash() tea.Cmd {
	if m.svc == nil {
		return nil
	}
	include := m.showArchived
	return func() tea.Msg {
		views, err := m.svc.List(include)
		if err != nil {
			return listedMsg{err: err}
		}
		month, err := m.svc.Month(context.Background(), time.Now())
		return listedMsg{views: views, month: month, err: err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.Width = msg.Width
		m.vp.Width = msg.Width
		m.vp.Height = max(1, msg.Height-12)
		return m, nil
	case tea.MouseMsg:
		return m.updateMouse(msg)
	case tickMsg:
		if m.screen == screenSession && m.current.Session.ID != "" && m.prMode == "" && m.confirm == nil && !m.helpOpen {
			return m, tea.Batch(m.openCmd(m.current.Session.ID), tick())
		}
		if m.screen == screenDash && !m.helpOpen && m.confirm == nil {
			return m, tea.Batch(m.loadDash(), tick())
		}
		return m, tick()
	case listedMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.views = msg.views
		m.month = msg.month
		if m.cursor >= len(m.views) {
			m.cursor = max(0, len(m.views)-1)
		}
		return m, nil
	case openedMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.current = msg.view
		m.gitStatus = msg.gitStatus
		m.vp.SetContent(msg.view.Log)
		m.vp.GotoBottom()
		return m, nil
	case branchesMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.branches = msg.branches
		m.branchCursor = 0
		m.step = 1
		return m, nil
	case modelsMsg:
		return m.onModels(msg)
	case createdMsg:
		return m.onCreated(msg)
	case actionMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		m.confirm = nil
		return m, m.loadDash()
	case toolMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		if m.current.Session.ID != "" {
			return m, m.openCmd(m.current.Session.ID)
		}
		return m, nil
	case reposMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		m.repos = msg.repos
		m.repoCursor = 0
		return m, nil
	case repoCheckMsg:
		return m.onRepoCheck(msg)
	case checksMsg:
		m.checks = msg.checks
		if m.checkCursor >= m.toolCount() {
			m.checkCursor = 0
		}
		return m, nil
	case loginsMsg:
		m.logins = msg.logins
		if m.loginCursor >= m.loginCount() {
			m.loginCursor = 0
		}
		return m, nil
	case installedMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		if m.screen == screenSetup && m.setupStep == 2 {
			return m, m.inspectTools()
		}
		if m.screen == screenSetup && m.setupStep == 3 {
			return m, m.loadLogins()
		}
		if m.screen == screenSettings {
			return m, m.reloadSettings()
		}
		return m, nil
	case reloadedMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.settings = msg.settings
		m.keys = NewKeyMap(m.settings.Preset)
		m.keys.ApplyOverrides(m.settings.Keys)
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m.quit()
		}
		if m.recording {
			return m.recordKey(msg)
		}
		if m.helpOpen {
			if msg.String() == "esc" || msg.String() == "enter" || msg.String() == "?" || msg.String() == "f1" || m.keys.Match(msg, "back", "help", "open", "quit") != "" {
				m.helpOpen = false
			}
			return m, nil
		}
		if m.confirm != nil {
			return m.updateConfirm(msg)
		}
		m.lastErr = m.err
		m.err = ""
		if m.helpKey(msg) {
			m.helpOpen = true
			return m, nil
		}
		switch m.screen {
		case screenDash:
			return m.updateDash(msg)
		case screenCreate:
			return m.updateCreate(msg)
		case screenSession:
			return m.updateSession(msg)
		case screenCosts:
			if m.keys.Match(msg, "back") == "back" {
				m.pop()
				return m, m.loadDash()
			}
		case screenSetup:
			return m.updateSetup(msg)
		case screenSettings:
			return m.updateSettings(msg)
		}
	}
	return m, nil
}

func (m Model) helpKey(msg tea.KeyMsg) bool {
	if msg.String() == "f1" {
		return true
	}
	if m.textFocused() {
		return false
	}
	return m.keys.Match(msg, "help") == "help"
}

func (m Model) textFocused() bool {
	switch m.screen {
	case screenCreate:
		return (m.step == 0 && m.otherPath) || (m.step == 4 && m.manualModel) || m.step == 5
	case screenSession:
		return true
	case screenSetup:
		return m.setupStep == 1
	case screenSettings:
		return m.settingsMode == "repos" || (m.settingsMode == "model" && m.manualModel)
	default:
		return false
	}
}

func (m Model) quit() (tea.Model, tea.Cmd) {
	if m.screen == screenSetup {
		m.captureSetup()
		m.save()
	}
	return m, tea.Quit
}

func (m *Model) save() {
	if m.paths.Root == "" && m.paths.Settings == "" {
		return
	}
	if err := config.SaveSettings(m.paths, m.snapshot()); err != nil {
		m.err = err.Error()
	}
}

func (m *Model) snapshot() config.Settings {
	s := m.settings
	s.Version = config.SettingsVersion
	if m.keys.Preset != "" {
		s.Preset = m.keys.Preset
	}
	s.Keys = m.keys.Overrides()
	return s
}

func (m *Model) push(s screen) {
	m.stack = append(m.stack, m.screen)
	m.screen = s
	m.helpOpen = false
	m.confirm = nil
}

func (m *Model) pop() {
	m.helpOpen = false
	m.confirm = nil
	if len(m.stack) == 0 {
		m.screen = screenDash
		return
	}
	m.screen = m.stack[len(m.stack)-1]
	m.stack = m.stack[:len(m.stack)-1]
}

func (m Model) View() string {
	if m.hits != nil {
		*m.hits = (*m.hits)[:0]
	}
	if m.width == 0 {
		return "agentctl"
	}
	c := &canvas{hits: m.hits}
	if m.helpOpen {
		m.writeHelp(c)
		return c.b.String()
	}
	c.writeln(m.breadcrumb())
	switch m.screen {
	case screenCreate:
		m.writeCreate(c)
	case screenSession:
		m.writeSession(c)
	case screenCosts:
		m.writeCosts(c)
	case screenSetup:
		m.writeSetup(c)
	case screenSettings:
		m.writeSettings(c)
	default:
		m.writeDash(c)
	}
	switch {
	case m.confirm != nil:
		m.writeConfirm(c)
	case m.err != "":
		c.writeln(errStyle.Render(m.err))
	case m.notice != "":
		c.writeln(dimStyle.Render(m.notice))
	default:
		c.writeln("")
	}
	c.writeln(m.footer())
	return c.b.String()
}

func (m Model) breadcrumb() string {
	parts := []string{"agentctl"}
	switch m.screen {
	case screenDash:
		parts = append(parts, "Dashboard")
	case screenCreate:
		parts = append(parts, "New session", fmt.Sprintf("Step %d of 6: %s", m.step+1, createStepTitle(m.step)))
	case screenSession:
		name := m.current.Session.Name
		if name == "" {
			name = "Session"
		}
		parts = append(parts, name)
	case screenCosts:
		parts = append(parts, "Costs")
	case screenSetup:
		title := "Setup"
		if m.setupStep >= 0 && m.setupStep < len(setupTitles) {
			title = fmt.Sprintf("Step %d of %d: %s", m.setupStep+1, len(setupTitles), setupTitles[m.setupStep])
		}
		parts = append(parts, "Setup", title)
	case screenSettings:
		parts = append(parts, "Settings")
		if label := settingsModeLabel(m.settingsMode); label != "" {
			parts = append(parts, label)
		}
	}
	return titleStyle.Render(strings.Join(parts, "  >  "))
}

func (m Model) footer() string {
	ids := m.footerIDs()
	var rest []string
	for _, id := range ids {
		if id != "help" {
			rest = append(rest, id)
		}
	}
	width := m.width
	helpText := ""
	if bind := m.keys.Bindings("help"); len(bind) > 0 {
		helpText = "  " + bind[0].Help().Key + " " + bind[0].Help().Desc
		width -= lipgloss.Width(helpText)
	}
	if width < 10 {
		width = 10
	}
	m.help.Width = width
	return m.help.ShortHelpView(m.keys.Bindings(rest...)) + helpText
}

func (m Model) footerIDs() []string {
	if m.confirm != nil {
		return []string{"yes", "no"}
	}
	switch m.screen {
	case screenDash:
		return []string{"new", "open", "stop", "archive", "delete", "costs", "archived", "refresh", "settings", "help", "quit"}
	case screenCreate:
		return []string{"open", "back", "help"}
	case screenSession:
		if m.prMode == "push" {
			return []string{"yes", "no", "back"}
		}
		return []string{"send", "lazygit", "editor", "pull_request", "refresh_pr", "back", "help"}
	case screenCosts:
		return []string{"back", "help"}
	case screenSetup:
		switch m.setupStep {
		case 2:
			return []string{"open", "install", "install_all", "skip", "back", "help"}
		case 3:
			return []string{"open", "back", "help"}
		default:
			return []string{"open", "back", "help"}
		}
	case screenSettings:
		if m.settingsMode == "keys" {
			return []string{"open", "refresh", "back", "help"}
		}
		return []string{"open", "back", "help"}
	default:
		return []string{"help", "quit"}
	}
}

func (m Model) scopeName() string {
	switch m.screen {
	case screenDash:
		return "Dashboard"
	case screenCreate:
		return "New session"
	case screenSession:
		return "Session"
	case screenCosts:
		return "Costs"
	case screenSetup:
		return "Setup"
	case screenSettings:
		return "Settings"
	default:
		return "Dashboard"
	}
}

func (m Model) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.keys.Match(msg, "yes", "no") {
	case "yes":
		fn := m.confirm.yes
		m.confirm = nil
		m.notice = ""
		if fn != nil {
			return m, fn()
		}
	case "no":
		m.confirm = nil
		m.notice = ""
	}
	return m, nil
}

func (m Model) writeConfirm(c *canvas) {
	yes := "[y] " + m.confirm.yesText
	no := "[n] " + m.confirm.noText
	if m.confirm.yesText == "" {
		yes = "[y] Yes"
	}
	if m.confirm.noText == "" {
		no = "[n] No"
	}
	prompt := m.confirm.prompt + "  "
	c.hitSpan(len(prompt), len(yes), "confirm-yes", 0)
	c.hitSpan(len(prompt)+len(yes)+2, len(no), "confirm-no", 0)
	c.writeln(warnStyle.Render(prompt + yes + "  " + no))
}

func (m Model) updateMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.moveCursor(-1)
		return m, nil
	case tea.MouseButtonWheelDown:
		m.moveCursor(1)
		return m, nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft || m.hits == nil {
		return m, nil
	}
	if m.helpOpen {
		m.helpOpen = false
		return m, nil
	}
	if m.recording {
		m.recording = false
		m.notice = "Canceled."
	}
	for _, item := range *m.hits {
		if item.y != msg.Y {
			continue
		}
		if item.w > 0 && (msg.X < item.x || msg.X >= item.x+item.w) {
			continue
		}
		if m.confirm != nil && item.action != "confirm-yes" && item.action != "confirm-no" {
			continue
		}
		return m.activate(item.action, item.index)
	}
	return m, nil
}

func (m Model) activate(action string, index int) (tea.Model, tea.Cmd) {
	switch action {
	case "confirm-yes":
		if m.confirm == nil {
			return m, nil
		}
		fn := m.confirm.yes
		m.confirm = nil
		if fn != nil {
			return m, fn()
		}
	case "confirm-no":
		m.confirm = nil
	case "dash":
		if index >= 0 && index < len(m.views) {
			m.cursor = index
			return m.openSelected()
		}
	case "repo":
		m.repoCursor = index
		return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case "branch", "choice", "provider", "model", "preset":
		switch action {
		case "branch":
			m.branchCursor = index
		case "choice":
			m.choiceCursor = index
		case "provider":
			m.providerCursor = index
		case "model":
			m.modelCursor = index
		case "preset":
			m.presetCursor = index
		}
		return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case "check":
		m.checkCursor = index
		if index >= len(m.checks) {
			return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		}
	case "login":
		m.loginCursor = index
		return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case "setting":
		m.settingsCursor = index
		return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case "key":
		m.keyCursor = index
	}
	return m, nil
}

func (m *Model) moveCursor(delta int) {
	switch m.screen {
	case screenDash:
		m.cursor = clamp(m.cursor+delta, 0, len(m.views)-1)
	case screenCreate:
		switch m.step {
		case 0:
			if !m.otherPath {
				m.repoCursor = clamp(m.repoCursor+delta, 0, len(m.filteredRepos()))
			}
		case 1:
			m.branchCursor = clamp(m.branchCursor+delta, 0, len(m.branches)-1)
		case 2:
			m.choiceCursor = clamp(m.choiceCursor+delta, 0, 1)
		case 3:
			if m.svc != nil {
				m.providerCursor = clamp(m.providerCursor+delta, 0, len(m.svc.Providers.All())-1)
			}
		case 4:
			if !m.manualModel {
				m.modelCursor = clamp(m.modelCursor+delta, 0, len(m.models)-1)
			}
		}
	case screenSetup:
		switch m.setupStep {
		case 2:
			m.checkCursor = clamp(m.checkCursor+delta, 0, m.toolCount()-1)
		case 3:
			m.loginCursor = clamp(m.loginCursor+delta, 0, m.loginCount()-1)
		case 4:
			if m.setupSub == 0 && m.svc != nil {
				m.providerCursor = clamp(m.providerCursor+delta, 0, len(m.svc.Providers.All())-1)
			} else if !m.manualModel {
				m.modelCursor = clamp(m.modelCursor+delta, 0, len(m.models)-1)
			}
		case 5:
			m.presetCursor = clamp(m.presetCursor+delta, 0, 1)
		}
	case screenSettings:
		if m.settingsMode == "keys" {
			m.keyCursor = clamp(m.keyCursor+delta, 0, len(m.keys.IDs())-1)
		} else if m.settingsMode == "provider" && m.svc != nil {
			m.providerCursor = clamp(m.providerCursor+delta, 0, len(m.svc.Providers.All())-1)
		} else if m.settingsMode == "model" && !m.manualModel {
			m.modelCursor = clamp(m.modelCursor+delta, 0, len(m.models)-1)
		} else if m.settingsMode == "" {
			m.settingsCursor = clamp(m.settingsCursor+delta, 0, len(settingItems)-1)
		}
	}
}

func (m Model) openSelected() (tea.Model, tea.Cmd) {
	sess, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.push(screenSession)
	m.prMode = ""
	m.input.Focus()
	m.current = sess
	return m, tea.Batch(textinput.Blink, m.openCmd(sess.Session.ID))
}

func (m Model) openCmd(id string) tea.Cmd {
	return func() tea.Msg {
		view, err := m.svc.Open(context.Background(), id)
		if err != nil {
			return openedMsg{err: err}
		}
		status, err := m.svc.GitStatus(context.Background(), id)
		return openedMsg{view: view, gitStatus: status, err: err}
	}
}

func (m Model) action(fn func(context.Context) error) tea.Cmd {
	return func() tea.Msg { return actionMsg{err: fn(context.Background())} }
}

func (m Model) selected() (session.View, bool) {
	if m.cursor < 0 || m.cursor >= len(m.views) {
		return session.View{}, false
	}
	return m.views[m.cursor], true
}

func (m *Model) selectDefaultProvider() {
	if m.svc == nil || m.settings.DefaultProvider == "" {
		return
	}
	for i, p := range m.svc.Providers.All() {
		if p.ID() == m.settings.DefaultProvider {
			m.providerCursor = i
			return
		}
	}
}

func (m Model) providerID() string {
	if m.svc == nil {
		return m.settings.DefaultProvider
	}
	all := m.svc.Providers.All()
	if m.providerCursor < 0 || m.providerCursor >= len(all) {
		return ""
	}
	return all[m.providerCursor].ID()
}

func spendLine(t usage.Totals) string {
	if t.Empty {
		return "spend unavailable"
	}
	text := t.Cost().String()
	if t.Input != nil || t.Output != nil {
		text += fmt.Sprintf("  in %s out %s", money.FormatTokens(t.Input), money.FormatTokens(t.Output))
	}
	return text
}

func trim(s string, n int) string {
	if n < 2 || len([]rune(s)) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n-1]) + "…"
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func window(n, cursor, height int) (start, end int) {
	if n <= 0 {
		return 0, 0
	}
	if height < 1 {
		height = 1
	}
	if height >= n {
		return 0, n
	}
	start = cursor - height/2
	if start < 0 {
		start = 0
	}
	end = start + height
	if end > n {
		end = n
		start = end - height
	}
	return start, end
}

func bodyHeight(height int) int {
	h := height - 10
	if h < 3 {
		return 3
	}
	return h
}

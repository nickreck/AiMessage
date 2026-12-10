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
	"github.com/charmbracelet/x/ansi"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/doctor"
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

// Rows above the body: header, rule, blank. Rows below: status, footer.
const (
	topRows    = 3
	bottomRows = 2
	indent     = 2
)

type dialog struct {
	prompt  string
	yesText string
	noText  string
	yes     func() tea.Cmd
	no      func() tea.Cmd
}

type hit struct {
	x, y, w int
	action  string
	index   int
}

// canvas collects body lines and records clickable rows in screen coordinates.
type canvas struct {
	lines []string
	hits  *[]hit
}

func (c *canvas) writeln(s string) {
	c.lines = append(c.lines, strings.Split(s, "\n")...)
}

func (c *canvas) row() int { return topRows + len(c.lines) }

func (c *canvas) hit(action string, index int) {
	if c.hits != nil {
		*c.hits = append(*c.hits, hit{y: c.row(), action: action, index: index})
	}
}

func (c *canvas) hitLines(action string, index, n int) {
	for i := 0; i < n; i++ {
		if c.hits != nil {
			*c.hits = append(*c.hits, hit{y: c.row() + i, action: action, index: index})
		}
	}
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

	form form

	repo  textinput.Model
	model textinput.Model
	name  textinput.Model

	current   session.View
	gitStatus string
	input     textinput.Model
	vp        viewport.Model
	prMode    string
	composing bool
	follow    bool
	leader    string

	setupStep    int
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
type createdMsg struct {
	view     session.View
	provider string
	model    string
	err      error
}
type actionMsg struct{ err error }
type toolMsg struct{ err error }
type tickMsg struct{}
type repoCheckMsg struct {
	seq   int
	path  string
	count int
	err   error
}

func newInput(prompt string, limit int) textinput.Model {
	in := textinput.New()
	in.Prompt = prompt
	in.CharLimit = limit
	in.PromptStyle = accentStyle
	in.PlaceholderStyle = faintStyle
	return in
}

func New(svc *session.Service, paths config.Paths, settings config.Settings, forceSetup bool) Model {
	repo := newInput("", 500)
	model := newInput("", 200)
	model.Placeholder = "model id"
	name := newInput("", 80)
	name.Placeholder = "e.g. fix login bug"
	input := newInput("› ", 4000)
	input.Placeholder = "Message the agent, then press Enter"
	settingsInput := newInput("", 500)
	if settings.ReposDir != "" {
		repo.SetValue(displayPath(settings.ReposDir))
		settingsInput.SetValue(displayPath(settings.ReposDir))
	} else if guess := config.GuessReposDir(); guess != "" {
		repo.SetValue(displayPath(guess))
		settingsInput.SetValue(displayPath(guess))
	}
	keys := NewKeyMap(settings.Preset)
	keys.ApplyOverrides(settings.Keys)
	scr := screenDash
	if forceSetup || !settings.SetupComplete {
		scr = screenSetup
	}
	m := Model{
		svc: svc, paths: paths, settings: settings, keys: keys, help: newHelp(),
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
		m.sizeViewport()
		return m, nil
	case tea.MouseMsg:
		return m.updateMouse(msg)
	case tickMsg:
		if m.screen == screenSession && m.current.Session.ID != "" && m.confirm == nil && !m.helpOpen {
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
		m.setScreenContent()
		return m, nil
	case reposMsg, branchesMsg, catalogMsg:
		return m.updateFormData(msg)
	case loginDoneMsg:
		return m.onLoginDone(msg)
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
		if m.screen == screenSession && m.current.Session.ID != "" {
			return m, m.openCmd(m.current.Session.ID)
		}
		return m, m.loadDash()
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
			if msg.String() == "esc" || msg.String() == "enter" || msg.String() == "left" || msg.String() == "?" || msg.String() == "f1" || m.keys.Match(msg, "back", "help", "open", "quit") != "" {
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
			m.leader = ""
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
			if m.keys.Match(msg, "back") == "back" || msg.String() == "left" {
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
		return m.form.typing()
	case screenSession:
		return m.composing
	case screenSetup:
		return m.setupStep == 1
	case screenSettings:
		return m.settingsMode == "repos"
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
	m.notice = ""
	m.leader = ""
}

func (m *Model) pop() {
	m.helpOpen = false
	m.confirm = nil
	m.notice = ""
	m.leader = ""
	if len(m.stack) == 0 {
		m.screen = screenDash
		return
	}
	m.screen = m.stack[len(m.stack)-1]
	m.stack = m.stack[:len(m.stack)-1]
}

func (m Model) bodyWidth() int {
	return max(20, m.width-indent*2)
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
	} else {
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
	}
	bodyH := bodyHeight(m.height)
	lines := make([]string, 0, m.height)
	lines = append(lines, m.header(), rule(m.width), "")
	inner := m.width - indent
	for i := 0; i < bodyH; i++ {
		line := ""
		if i < len(c.lines) {
			line = c.lines[i]
		}
		lines = append(lines, strings.Repeat(" ", indent)+fit(line, inner))
	}
	lines = append(lines, m.statusLine(), " "+fit(m.footer(), m.width-1))
	return strings.Join(lines, "\n")
}

func (m Model) header() string {
	left := " " + brandStyle.Render("agentctl")
	for _, crumb := range m.crumbs() {
		left += faintStyle.Render("  ›  ") + crumb
	}
	right := ""
	if m.screen == screenDash && !m.helpOpen {
		right = dimStyle.Render(time.Now().Format("January 2006")+"  ") + shortSpend(m.month.Totals) + " "
	}
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return fit(left, m.width)
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m Model) crumbs() []string {
	if m.helpOpen {
		return []string{titleStyle.Render("Help")}
	}
	switch m.screen {
	case screenDash:
		return []string{titleStyle.Render("Sessions")}
	case screenCreate:
		if m.form.step == stepDetails && m.form.repoName != "" {
			return []string{dimStyle.Render("New session"), titleStyle.Render(m.form.repoName)}
		}
		return []string{titleStyle.Render("New session")}
	case screenSession:
		name := m.current.Session.Name
		if name == "" {
			name = "Session"
		}
		return []string{dimStyle.Render("Sessions"), titleStyle.Render(name)}
	case screenCosts:
		return []string{titleStyle.Render("Costs")}
	case screenSetup:
		return []string{titleStyle.Render("Setup")}
	case screenSettings:
		out := []string{titleStyle.Render("Settings")}
		if label := settingsModeLabel(m.settingsMode); label != "" {
			out = []string{dimStyle.Render("Settings"), titleStyle.Render(label)}
		}
		return out
	}
	return nil
}

func (m Model) statusLine() string {
	y := topRows + bodyHeight(m.height)
	switch {
	case m.confirm != nil:
		yes := m.confirm.yesText
		if yes == "" {
			yes = "Yes"
		}
		no := m.confirm.noText
		if no == "" {
			no = "No"
		}
		prompt := " " + warnStyle.Render("●") + " " + m.confirm.prompt + "   "
		yesBtn := accentStyle.Bold(true).Render("y") + " " + yes
		noBtn := accentStyle.Bold(true).Render("n") + " " + no
		x := ansi.StringWidth(prompt)
		if m.hits != nil {
			*m.hits = append(*m.hits,
				hit{x: x, y: y, w: ansi.StringWidth(yesBtn), action: "confirm-yes"},
				hit{x: x + ansi.StringWidth(yesBtn) + 4, y: y, w: ansi.StringWidth(noBtn), action: "confirm-no"},
			)
		}
		return fit(prompt+yesBtn+"    "+noBtn, m.width)
	case m.err != "":
		return fit(" "+errStyle.Render("✕ "+m.err), m.width)
	case m.notice != "":
		return fit(" "+dimStyle.Render(m.notice), m.width)
	}
	return ""
}

func (m Model) footer() string {
	ids := m.footerIDs()
	var rest []string
	for _, id := range ids {
		if id != "help" {
			rest = append(rest, id)
		}
	}
	width := m.width - 1
	helpText := ""
	if bind := m.keys.Bindings("help"); len(bind) > 0 && m.confirm == nil {
		helpText = "   " + m.help.Styles.ShortKey.Render(bind[0].Help().Key) + " " + m.help.Styles.ShortDesc.Render(bind[0].Help().Desc)
		width -= ansi.StringWidth(helpText)
	}
	m.help.Width = max(10, width)
	return m.help.ShortHelpView(m.keys.Bindings(rest...)) + helpText
}

func (m Model) footerIDs() []string {
	if m.helpOpen {
		return []string{"back"}
	}
	if m.confirm != nil {
		return []string{"yes", "no"}
	}
	switch m.screen {
	case screenDash:
		if len(m.views) == 0 {
			return []string{"new", "settings", "help", "quit"}
		}
		return []string{"new", "open", "stop", "delete", "costs", "settings", "help", "quit"}
	case screenCreate:
		return []string{"open", "back", "help"}
	case screenSession:
		if m.modalSession() && !m.composing {
			return []string{"insert", "attach", "lazygit", "editor", "back", "help"}
		}
		return []string{"send", "attach", "lazygit", "editor", "pull_request", "back", "help"}
	case screenCosts:
		return []string{"back", "help"}
	case screenSetup:
		if m.setupStep == 2 {
			return []string{"open", "install", "install_all", "skip", "back", "help"}
		}
		return []string{"open", "back", "help"}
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
		fn := m.confirm.no
		m.confirm = nil
		m.notice = ""
		if fn != nil && msg.String() != "esc" {
			return m, fn()
		}
	}
	return m, nil
}

func (m Model) updateMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if m.screen == screenSession {
			m.vp.ScrollUp(3)
			m.follow = false
			return m, nil
		}
		m.moveCursor(-1)
		return m, nil
	case tea.MouseButtonWheelDown:
		if m.screen == screenSession {
			m.vp.ScrollDown(3)
			m.follow = m.vp.AtBottom()
			return m, nil
		}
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
	enter := tea.KeyMsg{Type: tea.KeyEnter}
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
		if m.confirm == nil {
			return m, nil
		}
		fn := m.confirm.no
		m.confirm = nil
		if fn != nil {
			return m, fn()
		}
	case "dash":
		if index >= 0 && index < len(m.views) {
			if m.cursor == index {
				return m.openSelected()
			}
			m.cursor = index
		}
	case "field":
		return m.clickField(index)
	case "option":
		return m.clickOption(index)
	case "check":
		m.checkCursor = index
		if index >= len(m.checks) {
			return m.Update(enter)
		}
	case "login":
		m.loginCursor = index
		return m.Update(enter)
	case "preset":
		m.presetCursor = index
	case "setting":
		m.settingsCursor = index
		return m.Update(enter)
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
		m.wheelCreate(delta)
	case screenSetup:
		switch m.setupStep {
		case 2:
			m.checkCursor = clamp(m.checkCursor+delta, 0, m.toolCount()-1)
		case 3:
			m.loginCursor = clamp(m.loginCursor+delta, 0, m.loginCount()-1)
		case 4:
			m.presetCursor = clamp(m.presetCursor+delta, 0, 1)
		}
	case screenSettings:
		if m.settingsMode == "keys" {
			m.keyCursor = clamp(m.keyCursor+delta, 0, len(m.keys.IDs())-1)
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
	if !session.Live(sess.Session.Status) {
		m.notice = sess.Session.Name + " is not running."
		return m, nil
	}
	m.current = sess
	m.follow = true
	m.prMode = ""
	m.input.SetValue("")
	m.push(screenSession)
	m.enterInsert()
	return m, tea.Batch(textinput.Blink, m.openCmd(sess.Session.ID))
}

func (m Model) openCmd(id string) tea.Cmd {
	w, h := m.vp.Width, m.vp.Height
	return func() tea.Msg {
		ctx := context.Background()
		view, err := m.svc.Open(ctx, id)
		if err != nil {
			return openedMsg{err: err}
		}
		if screen, err := m.svc.Screen(ctx, id, w, h); err == nil {
			view.Screen = screen
		}
		status, err := m.svc.GitStatus(ctx, id)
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

func (m Model) providerName(id string) string {
	if m.svc != nil {
		if p, ok := m.svc.Providers.Get(id); ok {
			return p.Name()
		}
	}
	return id
}

func spendLine(t usage.Totals) string {
	if t.Empty {
		return "spend unavailable"
	}
	text := t.Cost().String()
	if t.Input != nil || t.Output != nil {
		text += fmt.Sprintf("  ·  %s in  ·  %s out", money.FormatTokens(t.Input), money.FormatTokens(t.Output))
	}
	return text
}

// shortSpend is a compact cost for tables: "~" marks estimates and "+" marks
// a total that is missing some usage. Unknown spend is a dash, never $0.
func shortSpend(t usage.Totals) string {
	if t.Empty || (t.ActualMicros == nil && t.EstimatedMicros == nil) {
		return dimStyle.Render("—")
	}
	var micros int64
	estimated := false
	if t.ActualMicros != nil {
		micros += *t.ActualMicros
	}
	if t.EstimatedMicros != nil {
		micros += *t.EstimatedMicros
		estimated = true
	}
	text := fmt.Sprintf("$%.2f", float64(micros)/float64(money.MicrosPerDollar))
	if estimated {
		text = "~" + text
	}
	if t.CostIncomplete {
		text += "+"
	}
	return text
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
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
	return max(3, height-topRows-bottomRows)
}

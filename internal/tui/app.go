package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/money"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/tools"
	"github.com/nickreck/agentctl/internal/usage"
)

type Model struct {
	svc            *session.Service
	screen         string
	views          []session.View
	cursor         int
	month          usage.Summary
	width          int
	height         int
	err            string
	notice         string
	confirmDelete  bool
	showArchived   bool
	step           int
	repo           textinput.Model
	branches       []gitx.Branch
	branchCursor   int
	branchName     string
	useExisting    bool
	providerCursor int
	models         []string
	manualModel    bool
	modelNote      string
	model          textinput.Model
	name           textinput.Model
	current        session.View
	gitStatus      string
	input          textinput.Model
	vp             viewport.Model
	prMode         string
	prTitle        string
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

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	selStyle   = lipgloss.NewStyle().Reverse(true)
)

func New(svc *session.Service) Model {
	repo := textinput.New()
	repo.Prompt = "Repository path: "
	repo.SetValue(".")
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
	return Model{svc: svc, screen: "dash", repo: repo, model: model, name: name, input: input, vp: viewport.New(80, 20)}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.loadDash(), tick())
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) loadDash() tea.Cmd {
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
		m.vp.Width = msg.Width
		m.vp.Height = max(1, msg.Height-8)
		return m, nil
	case tickMsg:
		if m.screen == "session" && m.current.Session.ID != "" && m.prMode == "" {
			return m, tea.Batch(m.openCmd(m.current.Session.ID), tick())
		}
		if m.screen == "dash" {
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
		m.step = 1
		return m, nil
	case modelsMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.models = msg.models
		m.manualModel = msg.manual
		m.modelNote = msg.note
		m.step = 4
		if msg.manual {
			m.model.Focus()
			return m, textinput.Blink
		}
		return m, nil
	case createdMsg:
		if msg.err != nil {
			if conflict, ok := session.IsConflict(msg.err); ok {
				m.err = conflict.Error() + " Press f to create a new branch from it."
				return m, nil
			}
			m.err = msg.err.Error()
			if msg.view.Session.ID != "" {
				m.screen = "session"
				m.current = msg.view
				m.input.Focus()
				return m, textinput.Blink
			}
			return m, nil
		}
		m.screen = "session"
		m.current = msg.view
		m.err = ""
		m.input.Focus()
		return m, tea.Batch(textinput.Blink, m.openCmd(msg.view.Session.ID))
	case actionMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		m.confirmDelete = false
		return m, m.loadDash()
	case toolMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		if m.current.Session.ID != "" {
			return m, m.openCmd(m.current.Session.ID)
		}
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		switch m.screen {
		case "dash":
			return m.updateDash(msg)
		case "create":
			return m.updateCreate(msg)
		case "session":
			return m.updateSession(msg)
		case "costs":
			if msg.String() == "esc" || msg.String() == "q" {
				m.screen = "dash"
			}
		}
	}
	return m, nil
}

func (m Model) updateDash(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "j", "down":
		if m.cursor < len(m.views)-1 {
			m.cursor++
		}
		m.confirmDelete = false
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
		m.confirmDelete = false
	case "n":
		m.screen = "create"
		m.step = 0
		m.err = ""
		m.repo.Focus()
		return m, textinput.Blink
	case "c":
		m.screen = "costs"
	case "A":
		m.showArchived = !m.showArchived
		return m, m.loadDash()
	case "r":
		return m, m.loadDash()
	case "enter":
		if sess, ok := m.selected(); ok {
			m.screen = "session"
			m.prMode = ""
			m.input.Focus()
			m.current = sess
			return m, tea.Batch(textinput.Blink, m.openCmd(sess.Session.ID))
		}
	case "s":
		if sess, ok := m.selected(); ok {
			return m, m.action(func(ctx context.Context) error { return m.svc.Stop(ctx, sess.Session.ID) })
		}
	case "a":
		if sess, ok := m.selected(); ok {
			return m, m.action(func(ctx context.Context) error { return m.svc.Archive(ctx, sess.Session.ID) })
		}
	case "x":
		sess, ok := m.selected()
		if !ok {
			return m, nil
		}
		if !m.confirmDelete {
			m.confirmDelete = true
			m.notice = "Press x again to delete " + sess.Session.Name + ". Dirty worktrees are kept."
			return m, nil
		}
		m.confirmDelete = false
		return m, m.action(func(ctx context.Context) error { return m.svc.Delete(ctx, sess.Session.ID) })
	}
	return m, nil
}

func (m Model) updateCreate(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		m.screen = "dash"
		m.err = ""
		return m, m.loadDash()
	}
	if msg.String() == "f" && m.err != "" {
		m.useExisting = false
		m.err = ""
		return m, m.submit()
	}
	switch m.step {
	case 0:
		var cmd tea.Cmd
		m.repo, cmd = m.repo.Update(msg)
		if msg.String() == "enter" {
			path := m.repo.Value()
			return m, func() tea.Msg {
				repo, err := gitx.Discover(path)
				if err != nil {
					return branchesMsg{err: err}
				}
				branches, err := gitx.Branches(context.Background(), repo.Root)
				return branchesMsg{branches: branches, err: err}
			}
		}
		return m, cmd
	case 1:
		switch msg.String() {
		case "j", "down":
			if m.branchCursor < len(m.branches)-1 {
				m.branchCursor++
			}
		case "k", "up":
			if m.branchCursor > 0 {
				m.branchCursor--
			}
		case "enter":
			if len(m.branches) == 0 {
				return m, nil
			}
			chosen := m.branches[m.branchCursor]
			m.branchName = chosen.Name
			m.branchCursor = 0
			if chosen.IsDefault {
				m.useExisting = false
				m.step = 3
			} else {
				m.step = 2
			}
		}
	case 2:
		switch msg.String() {
		case "e":
			m.useExisting = true
			m.step = 3
		case "b":
			m.useExisting = false
			m.step = 3
		}
	case 3:
		providers := m.svc.Providers.All()
		switch msg.String() {
		case "j", "down":
			if m.providerCursor < len(providers)-1 {
				m.providerCursor++
			}
		case "k", "up":
			if m.providerCursor > 0 {
				m.providerCursor--
			}
		case "enter":
			if len(providers) == 0 {
				return m, nil
			}
			p := providers[m.providerCursor]
			return m, func() tea.Msg {
				found, err := p.Discover(context.Background())
				return modelsMsg{models: found.Models, manual: found.Manual, note: found.Note, err: err}
			}
		}
	case 4:
		if m.manualModel {
			var cmd tea.Cmd
			m.model, cmd = m.model.Update(msg)
			if msg.String() == "enter" && strings.TrimSpace(m.model.Value()) != "" {
				m.step = 5
				m.name.Focus()
				return m, textinput.Blink
			}
			return m, cmd
		}
		switch msg.String() {
		case "j", "down":
			if m.branchCursor < len(m.models)-1 {
				m.branchCursor++
			}
		case "k", "up":
			if m.branchCursor > 0 {
				m.branchCursor--
			}
		case "enter":
			if len(m.models) == 0 {
				return m, nil
			}
			m.model.SetValue(m.models[m.branchCursor])
			m.branchCursor = 0
			m.step = 5
			m.name.Focus()
			return m, textinput.Blink
		}
	case 5:
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(msg)
		if msg.String() == "enter" && strings.TrimSpace(m.name.Value()) != "" {
			return m, m.submit()
		}
		return m, cmd
	}
	return m, nil
}

func (m Model) submit() tea.Cmd {
	req := session.CreateRequest{
		RepoPath: m.repo.Value(), Provider: m.svc.Providers.All()[m.providerCursor].ID(),
		Model: strings.TrimSpace(m.model.Value()), Name: strings.TrimSpace(m.name.Value()),
		UseExisting: m.useExisting,
	}
	req.StartBranch = m.branchName
	return func() tea.Msg {
		sess, err := m.svc.Create(context.Background(), req)
		view := session.View{Session: sess}
		return createdMsg{view: view, err: err}
	}
}

func (m Model) selectedBranch() string { return m.branchName }

func (m Model) updateSession(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.prMode == "push" {
		switch msg.String() {
		case "y":
			m.prMode = ""
			return m, m.createPR(true)
		case "n":
			m.prMode = ""
			return m, m.createPR(false)
		case "esc":
			m.prMode = ""
		}
		return m, nil
	}
	if msg.String() == "esc" && m.prMode == "" && m.input.Value() == "" {
		m.screen = "dash"
		return m, m.loadDash()
	}
	switch msg.String() {
	case "ctrl+g":
		cmd, err := tools.Lazygit(m.current.Session.WorktreePath)
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err} })
	case "ctrl+n":
		cmd, err := tools.Neovim(m.current.Session.WorktreePath, "")
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err} })
	case "ctrl+p":
		m.prMode = "title"
		m.input.SetValue("")
		m.notice = "Pull request title. Enter sends it, then y pushes or n creates without pushing."
		return m, nil
	case "ctrl+r":
		id := m.current.Session.ID
		return m, func() tea.Msg {
			if err := m.svc.RefreshPR(context.Background(), id); err != nil {
				return openedMsg{err: err}
			}
			view, err := m.svc.Open(context.Background(), id)
			status, statusErr := m.svc.GitStatus(context.Background(), id)
			if err == nil {
				err = statusErr
			}
			return openedMsg{view: view, gitStatus: status, err: err}
		}
	case "enter":
		text := m.input.Value()
		if m.prMode == "title" {
			if strings.TrimSpace(text) == "" {
				return m, nil
			}
			m.prTitle = strings.TrimSpace(text)
			m.prMode = "push"
			m.input.SetValue("")
			m.notice = "Push branch before creating the pull request? y or n"
			return m, nil
		}
		id := m.current.Session.ID
		m.input.SetValue("")
		return m, func() tea.Msg {
			err := m.svc.Send(context.Background(), id, text)
			if err != nil {
				return openedMsg{err: err}
			}
			view, err := m.svc.Open(context.Background(), id)
			return openedMsg{view: view, err: err}
		}
	default:
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		if msg.Type == tea.KeyRunes || msg.String() == "backspace" {
			var inputCmd tea.Cmd
			m.input, inputCmd = m.input.Update(msg)
			return m, tea.Batch(cmd, inputCmd)
		}
		return m, cmd
	}
}

func (m Model) createPR(push bool) tea.Cmd {
	id := m.current.Session.ID
	title := m.prTitle
	return func() tea.Msg {
		_, err := m.svc.CreatePR(context.Background(), id, session.PRRequest{Title: title, Body: "", Push: push})
		if err != nil {
			return openedMsg{err: err}
		}
		view, err := m.svc.Open(context.Background(), id)
		return openedMsg{view: view, err: err}
	}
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

func (m Model) View() string {
	if m.width == 0 {
		return "agentctl"
	}
	var body string
	switch m.screen {
	case "create":
		body = m.viewCreate()
	case "session":
		body = m.viewSession()
	case "costs":
		body = m.viewCosts()
	default:
		body = m.viewDash()
	}
	if m.err != "" {
		body += "\n" + errStyle.Render(m.err)
	} else if m.notice != "" {
		body += "\n" + dimStyle.Render(m.notice)
	}
	return body
}

func (m Model) viewDash() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s\n", titleStyle.Render("agentctl"), time.Now().Format("January 2006"), spendLine(m.month.Totals))
	if len(m.views) == 0 {
		b.WriteString("\nNo sessions. Press n to create one.\n")
	}
	for i, view := range m.views {
		pr := "—"
		if view.PR != nil {
			pr = fmt.Sprintf("#%d %s", view.PR.Number, view.PR.State)
		}
		line := fmt.Sprintf("%-18s %-14s %-24s %-8s %-16s %-18s %s  %s",
			trim(view.Session.Name, 18), trim(view.Session.RepoName, 14), trim(view.Session.Branch, 24),
			trim(view.Session.Provider, 8), trim(view.Session.Model, 16), store.StatusLabel(view.Session.Status),
			trim(spendLine(view.Spend), 22), pr)
		if i == m.cursor {
			line = selStyle.Render(line)
		}
		b.WriteString(line + "\n")
		if view.Session.Activity != "" {
			b.WriteString(dimStyle.Render("  "+trim(view.Session.Activity, m.width-2)) + "\n")
		}
	}
	b.WriteString("\n" + dimStyle.Render("n new  enter open  s stop  a archive  x delete  c costs  A archived  r refresh  q quit"))
	return b.String()
}

func (m Model) viewCreate() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("New session") + "\n\n")
	switch m.step {
	case 0:
		b.WriteString(m.repo.View() + "\n")
	case 1:
		b.WriteString("Starting branch\n")
		for i, branch := range m.branches {
			line := branch.Name
			if branch.IsDefault {
				line += "  default"
			}
			if branch.CheckedOut != "" {
				line += "  checked out"
			}
			if i == m.branchCursor {
				line = selStyle.Render(line)
			}
			b.WriteString(line + "\n")
		}
	case 2:
		branch := m.selectedBranch()
		fmt.Fprintf(&b, "Use %s as the session branch, or create agent/<name> from it?\n\ne  use this branch\nb  create a new branch from it\n", branch)
	case 3:
		b.WriteString("Agent provider\n")
		for i, p := range m.svc.Providers.All() {
			line := p.Name()
			if i == m.providerCursor {
				line = selStyle.Render(line)
			}
			b.WriteString(line + "\n")
		}
	case 4:
		b.WriteString("Model\n")
		if m.modelNote != "" {
			b.WriteString(dimStyle.Render(m.modelNote) + "\n")
		}
		if m.manualModel {
			b.WriteString(m.model.View() + "\n")
		} else {
			for i, model := range m.models {
				line := model
				if i == m.branchCursor {
					line = selStyle.Render(line)
				}
				b.WriteString(line + "\n")
			}
		}
	case 5:
		b.WriteString(m.name.View() + "\n")
	}
	b.WriteString("\n" + dimStyle.Render("enter continue  esc dashboard"))
	return b.String()
}

func (m Model) viewSession() string {
	sess := m.current.Session
	pr := "no pull request"
	if m.current.PR != nil {
		pr = fmt.Sprintf("#%d %s %s", m.current.PR.Number, m.current.PR.State, m.current.PR.URL)
	}
	header := fmt.Sprintf("%s  %s  %s  %s  %s\n%s\n%s\n%s\n",
		titleStyle.Render(sess.Name), sess.Provider, sess.Model, sess.Branch, store.StatusLabel(sess.Status),
		spendLine(m.current.Spend), pr, m.gitStatus)
	footer := m.input.View() + "\n" + dimStyle.Render("enter send  ctrl+g lazygit  ctrl+n nvim  ctrl+p pull request  esc dashboard")
	if m.prMode == "push" {
		footer = "Push the branch before creating the pull request? y / n\n" + dimStyle.Render("esc cancel")
	}
	return header + m.vp.View() + "\n" + footer
}

func (m Model) viewCosts() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n%s\nInput %s   Output %s   Cached %s\n\n",
		titleStyle.Render("This month"), m.month.From.Format("January 2006"), spendLine(m.month.Totals),
		money.FormatTokens(m.month.Totals.Input), money.FormatTokens(m.month.Totals.Output), money.FormatTokens(m.month.Totals.Cached))
	b.WriteString("By provider\n")
	for _, row := range m.month.ByProvider {
		fmt.Fprintf(&b, "  %-16s %s\n", row.Key, spendLine(row.Totals))
	}
	b.WriteString("\nBy model\n")
	for _, row := range m.month.ByModel {
		fmt.Fprintf(&b, "  %-32s %s\n", trim(row.Key, 32), spendLine(row.Totals))
	}
	b.WriteString("\nBy day\n")
	for _, row := range m.month.Daily {
		fmt.Fprintf(&b, "  %-12s %s\n", row.Key, spendLine(row.Totals))
	}
	b.WriteString("\n" + dimStyle.Render("esc dashboard"))
	return b.String()
}

func (m Model) selected() (session.View, bool) {
	if m.cursor < 0 || m.cursor >= len(m.views) {
		return session.View{}, false
	}
	return m.views[m.cursor], true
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
	if n < 2 || len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

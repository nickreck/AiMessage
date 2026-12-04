package tui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/doctor"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/provider"
)

var setupTitles = []string{
	"Welcome",
	"Repositories",
	"Tools",
	"Sign in",
	"Controls",
	"Review",
}

const (
	stepWelcome = iota
	stepRepos
	stepTools
	stepLogins
	stepControls
	stepReview
)

type checksMsg struct{ checks []doctor.Check }
type loginsMsg struct{ logins []doctor.Login }
type installedMsg struct{ err error }

func (m Model) toolCount() int {
	if len(m.checks) == 0 {
		return 0
	}
	return len(m.checks) + 2
}

func (m Model) loginCount() int { return len(m.logins) + 1 }

func (m Model) updateSetup(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.keys.Match(msg, "back") == "back" || (m.setupStep == stepRepos && msg.String() == "esc") {
		if m.setupStep == stepWelcome {
			if len(m.stack) > 0 {
				m.pop()
				return m, m.loadDash()
			}
			m.notice = "Press ctrl+c to quit. Your progress is saved and setup picks up here next time."
			return m, nil
		}
		m.setupStep--
		m.notice = ""
		m.repo.Blur()
		if m.setupStep == stepRepos {
			m.repo.Focus()
			return m, textinput.Blink
		}
		return m, nil
	}
	switch m.setupStep {
	case stepWelcome:
		if m.keys.Match(msg, "open") == "open" {
			m.setupStep = stepRepos
			m.repo.Prompt = ""
			m.repo.Focus()
			m.repo.CursorEnd()
			m.repoSeq++
			return m, tea.Batch(textinput.Blink, m.checkRepos())
		}
	case stepRepos:
		return m.updateSetupRepos(msg)
	case stepTools:
		return m.updateSetupTools(msg)
	case stepLogins:
		return m.updateSetupLogins(msg)
	case stepControls:
		switch m.keys.Match(msg, "down", "up", "open") {
		case "down":
			m.presetCursor = clamp(m.presetCursor+1, 0, 1)
		case "up":
			m.presetCursor = clamp(m.presetCursor-1, 0, 1)
		case "open":
			m.setupStep = stepReview
		}
	case stepReview:
		if m.keys.Match(msg, "open") == "open" {
			return m.finishSetup()
		}
	}
	return m, nil
}

func (m Model) updateSetupRepos(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "tab" {
		if next, ok := completePath(m.repo.Value()); ok {
			m.repo.SetValue(next)
			m.repo.CursorEnd()
		}
		m.repoSeq++
		m.advanceRepo = false
		return m, m.checkRepos()
	}
	if m.keys.Match(msg, "open") == "open" {
		m.advanceRepo = true
		m.repoSeq++
		return m, m.checkRepos()
	}
	var cmd tea.Cmd
	m.repo, cmd = m.repo.Update(msg)
	m.advanceRepo = false
	m.repoSeq++
	return m, tea.Batch(cmd, m.checkRepos())
}

func (m Model) checkRepos() tea.Cmd {
	seq := m.repoSeq
	raw := m.repo.Value()
	return func() tea.Msg {
		path, err := config.ExpandPath(raw)
		if err != nil {
			return repoCheckMsg{seq: seq, err: err}
		}
		repos, err := gitx.FindRepos(path, 2)
		if err != nil {
			return repoCheckMsg{seq: seq, path: path, err: fmt.Errorf("%s doesn't exist or isn't a folder", displayPath(path))}
		}
		return repoCheckMsg{seq: seq, path: path, count: len(repos)}
	}
}

func (m Model) onRepoCheck(msg repoCheckMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.repoSeq {
		return m, nil
	}
	if msg.err != nil {
		m.repoOK = false
		m.repoHint = msg.err.Error()
		m.reposAbs = ""
		if m.advanceRepo {
			m.advanceRepo = false
			m.err = "Choose a folder that exists. " + m.repoHint
		}
		return m, nil
	}
	m.repoOK = true
	m.reposAbs = msg.path
	switch msg.count {
	case 0:
		m.repoHint = "No git repositories found here yet. You can still use it."
	case 1:
		m.repoHint = "Found 1 git repository"
	default:
		m.repoHint = fmt.Sprintf("Found %d git repositories", msg.count)
	}
	if !m.advanceRepo {
		return m, nil
	}
	m.advanceRepo = false
	m.settings.ReposDir = msg.path
	if m.screen == screenSetup {
		m.setupStep = stepTools
		m.checkCursor = 0
		m.repo.Blur()
		return m, m.inspectTools()
	}
	if m.screen == screenSettings && m.settingsMode == "repos" {
		m.settingsMode = ""
		m.settingsInput.Blur()
		m.save()
		m.notice = "Saved. New sessions list repositories from " + displayPath(msg.path) + "."
	}
	return m, nil
}

func (m Model) inspectTools() tea.Cmd {
	return func() tea.Msg {
		return checksMsg{checks: doctor.Inspect(context.Background())}
	}
}

func (m Model) loadLogins() tea.Cmd {
	return func() tea.Msg {
		return loginsMsg{logins: doctor.Logins(context.Background())}
	}
}

func (m Model) updateSetupTools(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := m.toolCount()
	if n == 0 {
		return m, m.inspectTools()
	}
	switch m.keys.Match(msg, "down", "up", "open", "install", "install_all", "skip") {
	case "down":
		m.checkCursor = clamp(m.checkCursor+1, 0, n-1)
	case "up":
		m.checkCursor = clamp(m.checkCursor-1, 0, n-1)
	case "install":
		return m.installSelected()
	case "install_all":
		return m.installMissing()
	case "skip":
		return m.toLogins("You can install missing tools later with agentctl setup.")
	case "open":
		switch {
		case m.checkCursor == len(m.checks):
			ok, missing := doctor.Ready(m.checks)
			if !ok {
				m.err = "Still missing " + strings.Join(missing, ", ") + ". Install them, or choose Skip for now."
				return m, nil
			}
			return m.toLogins("")
		case m.checkCursor == len(m.checks)+1:
			return m.toLogins("You can install missing tools later with agentctl setup.")
		default:
			return m.installSelected()
		}
	}
	return m, nil
}

func (m Model) toLogins(notice string) (tea.Model, tea.Cmd) {
	m.setupStep = stepLogins
	m.loginCursor = 0
	m.notice = notice
	return m, m.loadLogins()
}

func (m Model) installSelected() (tea.Model, tea.Cmd) {
	if m.checkCursor < 0 || m.checkCursor >= len(m.checks) {
		return m, nil
	}
	check := m.checks[m.checkCursor]
	if check.OK {
		m.notice = check.Name + " is already installed."
		return m, nil
	}
	cmd, err := brewCommand(check.Install)
	if err != nil {
		m.err = err.Error()
		return m, nil
	}
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return installedMsg{err: err} })
}

func (m Model) installMissing() (tea.Model, tea.Cmd) {
	script, err := doctor.InstallScript(m.checks)
	if err != nil {
		m.err = err.Error()
		return m, nil
	}
	cmd := exec.Command("bash", "-lc", script)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return installedMsg{err: err} })
}

func brewCommand(argv []string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("nothing to install")
	}
	if argv[0] == "brew" && !doctor.HasBrew() {
		return nil, fmt.Errorf("Homebrew is not installed. Install it from https://brew.sh, then run: %s", strings.Join(argv, " "))
	}
	return exec.Command(argv[0], argv[1:]...), nil
}

func (m Model) updateSetupLogins(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := m.loginCount()
	switch m.keys.Match(msg, "down", "up", "open") {
	case "down":
		m.loginCursor = clamp(m.loginCursor+1, 0, n-1)
	case "up":
		m.loginCursor = clamp(m.loginCursor-1, 0, n-1)
	case "open":
		if m.loginCursor == len(m.logins) {
			m.setupStep = stepControls
			m.notice = ""
			return m, nil
		}
		if m.loginCursor < 0 || m.loginCursor >= len(m.logins) {
			return m, nil
		}
		login := m.logins[m.loginCursor]
		if len(login.Command) == 0 {
			m.notice = login.Name + " has no login command."
			return m, nil
		}
		cmd := exec.Command(login.Command[0], login.Command[1:]...)
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return installedMsg{err: err} })
	}
	return m, nil
}

func (m Model) finishSetup() (tea.Model, tea.Cmd) {
	preset := "standard"
	if m.presetCursor == 1 {
		preset = "simple"
	}
	if preset != m.keys.Preset {
		m.keys = NewKeyMap(preset)
	}
	m.settings.Preset = preset
	m.settings.SetupComplete = true
	if m.reposAbs != "" {
		m.settings.ReposDir = m.reposAbs
	}
	m.save()
	m.screen = screenDash
	m.stack = nil
	m.setupStep = stepWelcome
	m.notice = "You're set up. Press " + m.keys.HelpKey("new") + " to start your first session."
	return m, tea.Batch(m.loadDash(), tick())
}

func (m *Model) captureSetup() {
	if strings.TrimSpace(m.repo.Value()) == "" {
		return
	}
	if path, err := config.ExpandPath(m.repo.Value()); err == nil {
		m.settings.ReposDir = path
	}
}

func (m Model) writeSetup(c *canvas) {
	m.writeProgress(c)
	c.writeln("")
	switch m.setupStep {
	case stepWelcome:
		m.writeWelcome(c)
	case stepRepos:
		m.writeRepos(c)
	case stepTools:
		m.writeTools(c)
	case stepLogins:
		m.writeLogins(c)
	case stepControls:
		m.writePresets(c)
	case stepReview:
		m.writeSummary(c)
	}
}

func (m Model) writeProgress(c *canvas) {
	var parts []string
	for i, title := range setupTitles {
		switch {
		case i < m.setupStep:
			parts = append(parts, okStyle.Render("✓ "+title))
		case i == m.setupStep:
			parts = append(parts, accentStyle.Bold(true).Render("● "+title))
		default:
			parts = append(parts, faintStyle.Render("○ "+title))
		}
	}
	c.writeln(strings.Join(parts, faintStyle.Render("   ")))
}

func (m Model) writeWelcome(c *canvas) {
	lines := []string{
		titleStyle.Render("Welcome to agentctl"),
		"",
		"agentctl runs Claude Code and Grok in separate copies of your repositories.",
		"Agents keep working after you close this window, and you can come back",
		"to any of them from the dashboard.",
		"",
		"Setup takes about a minute. It asks where your repositories are, checks",
		"the tools agentctl needs, and signs you in to your agents.",
		"",
		dimStyle.Render("Arrow keys move, Enter continues, Esc goes back, and F1 opens help."),
	}
	c.writeln(panelStyle.Padding(1, 3).Render(strings.Join(lines, "\n")))
	c.writeln("")
	c.writeln("Press " + accentStyle.Bold(true).Render("Enter") + " to begin.")
}

func (m Model) writeRepos(c *canvas) {
	c.writeln(titleStyle.Render("Where are your git repositories?"))
	c.writeln(dimStyle.Render("Pick the folder that holds them, like ~/code. agentctl looks two levels down."))
	c.writeln("")
	m.repo.Width = min(70, m.bodyWidth()-6)
	c.writeln(focusPanel.Width(min(76, m.bodyWidth())).Render(m.repo.View()))
	if m.repoHint != "" {
		if m.repoOK {
			c.writeln("  " + okStyle.Render("✓ "+m.repoHint))
		} else {
			c.writeln("  " + errStyle.Render("✕ "+m.repoHint))
		}
	}
	c.writeln("")
	c.writeln(dimStyle.Render("Tab completes folder names. ~ means your home folder. Enter continues."))
}

func (m Model) writeTools(c *canvas) {
	c.writeln(titleStyle.Render("Check your tools"))
	c.writeln(dimStyle.Render("git, tmux, and at least one agent are required. The rest are optional."))
	if !doctor.HasBrew() {
		c.writeln(warnStyle.Render("Homebrew isn't installed, so agentctl can't install tools for you. Get it from https://brew.sh."))
	}
	c.writeln("")
	if len(m.checks) == 0 {
		c.writeln(dimStyle.Render("Checking what's installed…"))
		return
	}
	width := m.bodyWidth()
	for i := 0; i < m.toolCount(); i++ {
		if i == len(m.checks) {
			c.writeln("")
		}
		var text string
		switch {
		case i == len(m.checks):
			text = accentStyle.Render("Continue")
		case i == len(m.checks)+1:
			text = dimStyle.Render("Skip for now")
		default:
			check := m.checks[i]
			mark := okStyle.Render("✓")
			state := okStyle.Render("installed")
			if !check.OK {
				mark = errStyle.Render("✕")
				state = errStyle.Render("missing")
				if check.Name == "gh auth" {
					state = warnStyle.Render("not signed in")
				}
			}
			need := dimStyle.Render("optional")
			if check.Required {
				need = "required"
			} else if check.Group == "agent" {
				need = "agent"
			} else if check.Name == "gh auth" {
				need = dimStyle.Render("GitHub")
			}
			text = mark + "  " + pad(check.Name, 12) + pad(need, 12) + state
			if !check.OK && len(check.Install) > 0 && i == m.checkCursor {
				text += dimStyle.Render("   i installs: " + strings.Join(check.Install, " "))
			}
		}
		c.hit("check", i)
		c.writeln(row(text, i == m.checkCursor, width))
	}
}

func (m Model) writeLogins(c *canvas) {
	c.writeln(titleStyle.Render("Sign in"))
	c.writeln(dimStyle.Render("Choose a tool and press Enter to sign in. You can skip any of these."))
	c.writeln("")
	if len(m.logins) == 0 {
		c.writeln(dimStyle.Render("None of gh, Claude Code, or Grok are installed yet."))
	}
	width := m.bodyWidth()
	for i := 0; i < m.loginCount(); i++ {
		var text string
		if i == len(m.logins) {
			c.writeln("")
			text = accentStyle.Render("Continue")
		} else {
			login := m.logins[i]
			var state string
			switch login.Status {
			case provider.AuthLoggedIn:
				state = okStyle.Render("✓ signed in")
			case provider.AuthLoggedOut:
				state = warnStyle.Render("● not signed in")
			default:
				state = dimStyle.Render("? unknown")
			}
			text = pad(login.Name, 16) + state
		}
		c.hit("login", i)
		c.writeln(row(text, i == m.loginCursor, width))
	}
}

func (m Model) writePresets(c *canvas) {
	c.writeln(titleStyle.Render("Choose your controls"))
	c.writeln(dimStyle.Render("You can change any single key later in Settings."))
	c.writeln("")
	options := []struct{ name, preset, detail string }{
		{"Standard", "standard", "Arrow keys, plus single-letter shortcuts like n for new and q to quit."},
		{"Simple", "simple", "Arrow keys and Enter. Shortcuts use ctrl, so stray letters do nothing."},
	}
	width := m.bodyWidth()
	for i, option := range options {
		c.hit("preset", i)
		c.writeln(row(pad(option.name, 12)+dimStyle.Render(option.detail), i == m.presetCursor, width))
	}
	c.writeln("")
	preview := NewKeyMap(options[m.presetCursor].preset)
	var lines []string
	for _, id := range []string{"up", "down", "open", "back", "new", "delete", "settings", "help", "quit"} {
		lines = append(lines, m.help.Styles.FullKey.Render(pad(strings.Join(preview.Current(id), " "), 12))+" "+dimStyle.Render(preview.Desc(id)))
	}
	c.writeln(panelStyle.Width(min(50, width)).Render(titleStyle.Render("Preview") + "\n" + strings.Join(lines, "\n")))
}

func (m Model) writeSummary(c *canvas) {
	c.writeln(titleStyle.Render("Review"))
	c.writeln(dimStyle.Render("Press Enter to save and open the dashboard. Esc goes back."))
	c.writeln("")
	repos := m.reposAbs
	if repos == "" {
		repos = m.settings.ReposDir
	}
	tools := "not checked"
	if len(m.checks) > 0 {
		if ok, missing := doctor.Ready(m.checks); ok {
			tools = okStyle.Render("ready")
		} else {
			tools = warnStyle.Render("missing " + strings.Join(missing, ", "))
		}
	}
	preset := "Standard"
	if m.presetCursor == 1 {
		preset = "Simple"
	}
	label := func(s string) string { return dimStyle.Render(pad(s, 16)) }
	lines := []string{
		label("Repositories") + displayPath(repos),
		label("Tools") + tools,
		label("Controls") + preset,
	}
	c.writeln(panelStyle.Width(min(70, m.bodyWidth())).Render(strings.Join(lines, "\n")))
	c.writeln("")
	c.writeln(dimStyle.Render("You'll pick an agent and model each time you start a session."))
}

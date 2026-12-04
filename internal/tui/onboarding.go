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
	"Repos folder",
	"Tools",
	"Sign in",
	"Default agent",
	"Controls",
	"Summary",
}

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
	if m.keys.Match(msg, "back") == "back" {
		if m.setupStep == 4 && m.setupSub == 1 {
			m.setupSub = 0
			m.model.Blur()
			return m, nil
		}
		if m.setupStep == 0 {
			if len(m.stack) > 0 {
				m.pop()
				return m, m.loadDash()
			}
			m.notice = "Press ctrl+c to quit. Your progress is saved, and setup starts again next time."
			return m, nil
		}
		m.setupStep--
		m.notice = ""
		if m.setupStep == 1 {
			m.repo.Focus()
			return m, textinput.Blink
		}
		return m, nil
	}
	switch m.setupStep {
	case 0:
		if m.keys.Match(msg, "open") == "open" {
			m.setupStep = 1
			m.repo.Prompt = "Folder: "
			m.repo.Focus()
			m.repoSeq++
			return m, tea.Batch(textinput.Blink, m.checkRepos())
		}
	case 1:
		return m.updateSetupRepos(msg)
	case 2:
		return m.updateSetupTools(msg)
	case 3:
		return m.updateSetupLogins(msg)
	case 4:
		return m.updateSetupAgent(msg)
	case 5:
		switch m.keys.Match(msg, "down", "up", "open") {
		case "down":
			m.presetCursor = clamp(m.presetCursor+1, 0, 1)
		case "up":
			m.presetCursor = clamp(m.presetCursor-1, 0, 1)
		case "open":
			m.setupStep = 6
		}
	case 6:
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
		}
		m.repoSeq++
		m.advanceRepo = false
		return m, m.checkRepos()
	}
	var cmd tea.Cmd
	m.repo, cmd = m.repo.Update(msg)
	if m.keys.Match(msg, "open") == "open" {
		m.advanceRepo = true
		m.repoSeq++
		return m, m.checkRepos()
	}
	if msg.Type == tea.KeyRunes || msg.String() == "backspace" {
		m.advanceRepo = false
		m.repoSeq++
		return m, tea.Batch(cmd, m.checkRepos())
	}
	return m, cmd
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
			return repoCheckMsg{seq: seq, path: path, err: err}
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
			m.err = "That folder isn't ready yet. " + m.repoHint
		}
		return m, nil
	}
	m.repoOK = true
	m.reposAbs = msg.path
	noun := "repositories"
	if msg.count == 1 {
		noun = "repository"
	}
	m.repoHint = fmt.Sprintf("Found %d git %s", msg.count, noun)
	if m.advanceRepo && (m.screen == screenSetup || m.settingsMode == "repos") {
		m.advanceRepo = false
		m.settings.ReposDir = msg.path
		if m.screen == screenSetup {
			m.setupStep = 2
			m.checkCursor = 0
			return m, m.inspectTools()
		}
		m.settingsMode = ""
		m.save()
		m.notice = "Saved repositories folder."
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
		m.setupStep = 3
		m.loginCursor = 0
		m.notice = "You can install missing tools later from the setup screen."
		return m, m.loadLogins()
	case "open":
		switch {
		case m.checkCursor == len(m.checks):
			ok, missing := doctor.Ready(m.checks)
			if !ok {
				m.err = "Still missing " + strings.Join(missing, ", ") + ". Install them, or choose Skip missing tools."
				return m, nil
			}
			m.setupStep = 3
			m.loginCursor = 0
			return m, m.loadLogins()
		case m.checkCursor == len(m.checks)+1:
			m.setupStep = 3
			m.loginCursor = 0
			m.notice = "You can install missing tools later from the setup screen."
			return m, m.loadLogins()
		default:
			return m.installSelected()
		}
	}
	return m, nil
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
			m.setupStep = 4
			m.setupSub = 0
			m.selectDefaultProvider()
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

func (m Model) updateSetupAgent(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.setupSub == 0 {
		n := 0
		if m.svc != nil {
			n = len(m.svc.Providers.All())
		}
		switch m.keys.Match(msg, "down", "up", "open") {
		case "down":
			if m.providerCursor < n-1 {
				m.providerCursor++
			}
		case "up":
			if m.providerCursor > 0 {
				m.providerCursor--
			}
		case "open":
			m.settings.DefaultProvider = m.providerID()
			return m, m.discoverModel()
		}
		return m, nil
	}
	return m.updateModelStep(msg, func() (tea.Model, tea.Cmd) {
		m.settings.DefaultModel = strings.TrimSpace(m.model.Value())
		m.model.Blur()
		m.setupStep = 5
		m.setupSub = 0
		return m, nil
	})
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
	m.setupStep = 0
	m.notice = "Setup saved. Press " + m.keys.HelpKey("new") + " to start a session, or " + m.keys.HelpKey("help") + " for help."
	return m, m.loadDash()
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
	switch m.setupStep {
	case 0:
		c.writeln("agentctl runs Claude Code and Grok Build in their own git worktrees.")
		c.writeln("Sessions keep running after you leave this screen, and usage is recorded")
		c.writeln("without showing missing spend as zero.")
		c.writeln("")
		c.writeln("This setup asks where your repositories live, checks the tools those")
		c.writeln("sessions need, and signs in to the agents you want to use. You can change")
		c.writeln("any of it later from settings.")
		c.writeln("")
		c.writeln("Move with the arrow keys, press Enter to continue, and Esc to go back.")
		c.writeln("Press ? on a list, or F1 anywhere, to open help.")
		c.writeln("")
		c.writeln("Press Enter to start.")
	case 1:
		c.writeln("Where are your git repositories stored?")
		c.writeln("agentctl looks one and two folders down from here when you start a session.")
		c.writeln("")
		c.writeln(m.repo.View())
		c.writeln("")
		if m.repoHint != "" {
			style := errStyle
			if m.repoOK {
				style = okStyle
			}
			c.writeln(style.Render(m.repoHint))
		}
		c.writeln(dimStyle.Render("Tab completes the path. ~ is your home folder."))
	case 2:
		m.writeTools(c)
	case 3:
		m.writeLogins(c)
	case 4:
		m.writeSetupAgent(c)
	case 5:
		m.writePresets(c)
	case 6:
		m.writeSummary(c)
	}
}

func (m Model) writeTools(c *canvas) {
	c.writeln("These tools need to be on your PATH. Git, tmux, and at least one agent are required.")
	if !doctor.HasBrew() {
		c.writeln(warnStyle.Render("Homebrew is not installed. Install it from https://brew.sh, then come back and press i."))
	}
	c.writeln("")
	if len(m.checks) == 0 {
		c.writeln("Checking installed tools...")
		return
	}
	rows := m.toolCount()
	start, end := window(rows, m.checkCursor, bodyHeight(m.height))
	for i := start; i < end; i++ {
		var line string
		switch {
		case i == len(m.checks):
			line = "Continue"
		case i == len(m.checks)+1:
			line = "Skip missing tools"
		default:
			check := m.checks[i]
			state := okStyle.Render("ready")
			extra := ""
			if !check.OK {
				state = errStyle.Render("missing")
				if len(check.Install) > 0 {
					extra = "  " + strings.Join(check.Install, " ")
				}
			}
			label := check.Name
			if check.Required {
				label += "  required"
			} else if check.Group == "agent" {
				label += "  one agent required"
			} else if check.Name != "gh auth" {
				label += "  optional"
			}
			line = fmt.Sprintf("%-28s %s%s", label, state, dimStyle.Render(extra))
		}
		c.hit("check", i)
		if i == m.checkCursor {
			line = selStyle.Render(stripANSI(line))
		}
		c.writeln(line)
	}
}

func (m Model) writeLogins(c *canvas) {
	c.writeln("Sign in to the tools you have installed. You can skip any of these and do it later.")
	c.writeln("")
	if len(m.logins) == 0 {
		c.writeln("None of gh, Claude Code, or Grok Build are installed yet.")
	}
	rows := m.loginCount()
	start, end := window(rows, m.loginCursor, bodyHeight(m.height))
	for i := start; i < end; i++ {
		var line string
		if i == len(m.logins) {
			line = "Continue"
		} else {
			login := m.logins[i]
			state := dimStyle.Render(login.Status.String())
			switch login.Status {
			case provider.AuthLoggedIn:
				state = okStyle.Render(login.Status.String())
			case provider.AuthLoggedOut:
				state = warnStyle.Render(login.Status.String())
			}
			detail := ""
			if login.Detail != "" {
				detail = "  " + trim(login.Detail, 48)
			}
			line = fmt.Sprintf("%-16s %s%s", login.Name, state, dimStyle.Render(detail))
		}
		c.hit("login", i)
		if i == m.loginCursor {
			line = selStyle.Render(stripANSI(line))
		}
		c.writeln(line)
	}
	c.writeln("")
	c.writeln(dimStyle.Render("Enter on a tool runs its login. Enter on Continue moves on."))
}

func (m Model) writeSetupAgent(c *canvas) {
	if m.setupSub == 0 {
		c.writeln("Which agent should new sessions use by default?")
		c.writeln("")
		if m.svc == nil || len(m.svc.Providers.All()) == 0 {
			c.writeln("No agents are available.")
			return
		}
		for i, p := range m.svc.Providers.All() {
			line := p.Name()
			c.hit("provider", i)
			if i == m.providerCursor {
				line = selStyle.Render(line)
			}
			c.writeln(line)
		}
		return
	}
	c.writeln("Default model for " + m.providerID() + ".")
	if m.modelNote != "" {
		c.writeln(dimStyle.Render(m.modelNote))
	}
	c.writeln("")
	m.writeModelList(c)
}

func (m Model) writePresets(c *canvas) {
	c.writeln("How do you want to drive the app? You can change individual keys later with " + m.keys.HelpKey("settings") + ".")
	c.writeln("")
	options := []struct{ name, detail string }{
		{"Standard", "Arrow keys and vim keys. n new, s stop, x delete, q quit."},
		{"Simple", "Arrow keys and Enter. Actions use ctrl shortcuts instead of single letters."},
	}
	for i, option := range options {
		line := option.name + "  " + dimStyle.Render(option.detail)
		c.hit("preset", i)
		if i == m.presetCursor {
			line = selStyle.Render(option.name) + "  " + dimStyle.Render(option.detail)
		}
		c.writeln(line)
	}
	c.writeln("")
	preset := "standard"
	if m.presetCursor == 1 {
		preset = "simple"
	}
	preview := NewKeyMap(preset)
	c.writeln("Preview")
	c.writeln(dimStyle.Render(fmt.Sprintf("  up %s   down %s   new %s   quit %s   help %s",
		strings.Join(preview.Current("up"), ", "),
		strings.Join(preview.Current("down"), ", "),
		strings.Join(preview.Current("new"), ", "),
		strings.Join(preview.Current("quit"), ", "),
		strings.Join(preview.Current("help"), ", "))))
}

func (m Model) writeSummary(c *canvas) {
	c.writeln("Review your setup. Enter saves it and opens the dashboard.")
	c.writeln("")
	repos := m.reposAbs
	if repos == "" {
		repos = m.settings.ReposDir
	}
	c.writeln("Repositories   " + displayPath(repos))
	ready, missing := doctor.Ready(m.checks)
	if len(m.checks) == 0 {
		c.writeln("Tools          not checked")
	} else if ready {
		c.writeln("Tools          ready")
	} else {
		c.writeln("Tools          missing " + strings.Join(missing, ", "))
	}
	provider := m.settings.DefaultProvider
	if provider == "" {
		provider = "not set"
	}
	model := m.settings.DefaultModel
	if model == "" {
		model = "not set"
	}
	c.writeln("Default agent  " + provider + "  " + model)
	preset := "Standard"
	if m.presetCursor == 1 {
		preset = "Simple"
	}
	c.writeln("Controls       " + preset)
	c.writeln("")
	c.writeln(dimStyle.Render("Settings (" + m.keys.HelpKey("settings") + " on the dashboard) changes any of this later."))
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\x1b' {
			b.WriteByte(s[i])
			continue
		}
		for i < len(s) && s[i] != 'm' {
			i++
		}
	}
	return b.String()
}

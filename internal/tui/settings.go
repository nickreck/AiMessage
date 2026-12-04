package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/config"
)

var settingItems = []string{
	"Repositories folder",
	"Default provider",
	"Default model",
	"Keybindings",
	"Re-run setup",
	"Open settings file",
}

type reloadedMsg struct {
	settings config.Settings
	err      error
}

func settingsModeLabel(mode string) string {
	switch mode {
	case "repos":
		return "Repositories folder"
	case "provider":
		return "Default provider"
	case "model":
		return "Default model"
	case "keys":
		return "Keybindings"
	default:
		return ""
	}
}

func (m Model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.keys.Match(msg, "back") == "back" {
		if m.settingsMode != "" {
			m.settingsMode = ""
			m.settingsInput.Blur()
			m.model.Blur()
			m.recording = false
			return m, nil
		}
		m.pop()
		return m, m.loadDash()
	}
	switch m.settingsMode {
	case "repos":
		return m.updateSettingsRepos(msg)
	case "provider":
		return m.updateSettingsProvider(msg)
	case "model":
		return m.updateModelStep(msg, func() (tea.Model, tea.Cmd) {
			m.settings.DefaultModel = strings.TrimSpace(m.model.Value())
			m.settings.DefaultProvider = m.providerID()
			m.model.Blur()
			m.settingsMode = ""
			m.save()
			m.notice = "Saved default model."
			return m, nil
		})
	case "keys":
		return m.updateKeybindings(msg)
	default:
		return m.updateSettingsMenu(msg)
	}
}

func (m Model) updateSettingsMenu(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.keys.Match(msg, "down", "up", "open") {
	case "down":
		m.settingsCursor = clamp(m.settingsCursor+1, 0, len(settingItems)-1)
	case "up":
		m.settingsCursor = clamp(m.settingsCursor-1, 0, len(settingItems)-1)
	case "open":
		switch m.settingsCursor {
		case 0:
			m.settingsMode = "repos"
			m.settingsInput.Prompt = "Folder: "
			m.settingsInput.SetValue(m.settings.ReposDir)
			m.settingsInput.Focus()
			return m, textinput.Blink
		case 1:
			m.settingsMode = "provider"
			m.selectDefaultProvider()
		case 2:
			m.selectDefaultProvider()
			m.settingsMode = "model"
			return m, m.discoverModel()
		case 3:
			m.settingsMode = "keys"
			m.keyCursor = 0
		case 4:
			m.setupStep = 0
			m.setupSub = 0
			if m.settings.Preset == "simple" {
				m.presetCursor = 1
			} else {
				m.presetCursor = 0
			}
			if m.settings.ReposDir != "" {
				m.repo.SetValue(m.settings.ReposDir)
			}
			m.push(screenSetup)
		case 5:
			return m, m.openSettingsEditor()
		}
	}
	return m, nil
}

func (m Model) updateSettingsRepos(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "tab" {
		if next, ok := completePath(m.settingsInput.Value()); ok {
			m.settingsInput.SetValue(next)
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.settingsInput, cmd = m.settingsInput.Update(msg)
	if m.keys.Match(msg, "open") == "open" {
		m.repo.SetValue(m.settingsInput.Value())
		m.advanceRepo = true
		m.repoSeq++
		return m, m.checkRepos()
	}
	return m, cmd
}

func (m Model) updateSettingsProvider(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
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
		next := m.providerID()
		if next != "" && next != m.settings.DefaultProvider {
			m.settings.DefaultModel = ""
		}
		m.settings.DefaultProvider = next
		m.settingsMode = ""
		m.save()
		m.notice = "Saved default provider. Set a default model if you want one."
	}
	return m, nil
}

func (m Model) updateKeybindings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	ids := m.keys.IDs()
	switch m.keys.Match(msg, "down", "up", "open", "refresh") {
	case "down":
		m.keyCursor = clamp(m.keyCursor+1, 0, len(ids)-1)
	case "up":
		m.keyCursor = clamp(m.keyCursor-1, 0, len(ids)-1)
	case "open":
		if len(ids) == 0 {
			return m, nil
		}
		m.recording = true
		m.notice = "Press the new key for " + m.keys.Desc(ids[m.keyCursor]) + ". Esc cancels."
	case "refresh":
		if m.keyCursor >= 0 && m.keyCursor < len(ids) {
			m.keys.Reset(ids[m.keyCursor])
			m.save()
			m.notice = "Reset " + m.keys.Desc(ids[m.keyCursor]) + " to the " + m.keys.Preset + " preset."
		}
	default:
		if msg.String() == "backspace" || msg.String() == "delete" {
			if m.keyCursor < 0 || m.keyCursor >= len(ids) {
				return m, nil
			}
			if err := m.keys.Set(ids[m.keyCursor], nil); err != nil {
				m.err = err.Error()
				return m, nil
			}
			m.save()
			m.notice = "Unbound " + m.keys.Desc(ids[m.keyCursor]) + "."
		}
	}
	return m, nil
}

func (m Model) recordKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		m.recording = false
		m.notice = "Canceled."
		return m, nil
	}
	ids := m.keys.IDs()
	if m.keyCursor < 0 || m.keyCursor >= len(ids) {
		m.recording = false
		return m, nil
	}
	keyName := msg.String()
	if keyName == "" {
		m.err = "That key can't be used."
		m.recording = false
		return m, nil
	}
	if err := m.keys.Set(ids[m.keyCursor], []string{keyName}); err != nil {
		m.err = err.Error()
		m.recording = false
		return m, nil
	}
	m.recording = false
	m.save()
	m.notice = m.keys.Desc(ids[m.keyCursor]) + " is now " + keyName + "."
	return m, nil
}

func (m Model) openSettingsEditor() tea.Cmd {
	path := m.paths.SettingsPath()
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	cmd := exec.Command(editor, path)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil {
			return reloadedMsg{err: err}
		}
		settings, loadErr := config.LoadSettings(m.paths)
		return reloadedMsg{settings: settings, err: loadErr}
	})
}

func (m Model) reloadSettings() tea.Cmd {
	paths := m.paths
	return func() tea.Msg {
		settings, err := config.LoadSettings(paths)
		return reloadedMsg{settings: settings, err: err}
	}
}

func (m Model) writeSettings(c *canvas) {
	switch m.settingsMode {
	case "repos":
		c.writeln("Folder that contains your git repositories. Tab completes, Enter saves.")
		c.writeln("")
		c.writeln(m.settingsInput.View())
		if m.repoHint != "" {
			style := errStyle
			if m.repoOK {
				style = okStyle
			}
			c.writeln(style.Render(m.repoHint))
		}
	case "provider":
		c.writeln("Default agent for new sessions.")
		c.writeln("")
		if m.svc == nil {
			c.writeln("No agents are configured.")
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
	case "model":
		c.writeln("Default model.")
		if m.modelNote != "" {
			c.writeln(dimStyle.Render(m.modelNote))
		}
		c.writeln("")
		m.writeModelList(c)
	case "keys":
		m.writeKeys(c)
	default:
		c.writeln("Changes save immediately.")
		c.writeln("")
		values := []string{
			displayPath(m.settings.ReposDir),
			m.providerLabel(),
			emptyDash(m.settings.DefaultModel),
			m.keys.Preset,
			"",
			displayPath(m.paths.SettingsPath()),
		}
		for i, item := range settingItems {
			line := item
			if values[i] != "" {
				line = fmt.Sprintf("%-24s %s", item, dimStyle.Render(values[i]))
			}
			c.hit("setting", i)
			if i == m.settingsCursor {
				line = selStyle.Render(item)
				if values[i] != "" {
					line += "  " + dimStyle.Render(values[i])
				}
			}
			c.writeln(line)
		}
	}
}

func (m Model) writeKeys(c *canvas) {
	c.writeln("Enter records a new key. Backspace unbinds it. " + m.keys.HelpKey("refresh") + " resets it to the " + m.keys.Preset + " preset.")
	c.writeln("Help and Quit have to keep a key. ctrl+c always quits.")
	c.writeln("")
	ids := m.keys.IDs()
	start, end := window(len(ids), m.keyCursor, bodyHeight(m.height))
	for i := start; i < end; i++ {
		keys := "unbound"
		if current := m.keys.Current(ids[i]); len(current) > 0 {
			keys = strings.Join(current, ", ")
		}
		line := fmt.Sprintf("%-24s %s", m.keys.Desc(ids[i]), keys)
		c.hit("key", i)
		if i == m.keyCursor {
			line = selStyle.Render(line)
		}
		c.writeln(line)
	}
	if conflicts := m.keys.Conflicts(); len(conflicts) > 0 {
		c.writeln("")
		c.writeln(warnStyle.Render("Some keys do more than one thing:"))
		for _, conflict := range conflicts {
			c.writeln(warnStyle.Render("  " + conflict.String()))
		}
	}
}

func (m Model) providerLabel() string {
	if m.svc == nil || m.settings.DefaultProvider == "" {
		return emptyDash(m.settings.DefaultProvider)
	}
	for _, p := range m.svc.Providers.All() {
		if p.ID() == m.settings.DefaultProvider {
			return p.Name()
		}
	}
	return m.settings.DefaultProvider
}

func emptyDash(s string) string {
	if s == "" {
		return "not set"
	}
	return s
}

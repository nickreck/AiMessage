package tui

import (
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/config"
)

var settingItems = []string{
	"Repositories folder",
	"Keybindings",
	"Run setup again",
	"Edit settings file",
}

type reloadedMsg struct {
	settings config.Settings
	err      error
}

func settingsModeLabel(mode string) string {
	switch mode {
	case "repos":
		return "Repositories folder"
	case "keys":
		return "Keybindings"
	default:
		return ""
	}
}

func (m Model) updateSettings(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.keys.Match(msg, "back") == "back" || (m.settingsMode == "repos" && msg.String() == "esc") {
		if m.settingsMode != "" {
			m.settingsMode = ""
			m.settingsInput.Blur()
			m.recording = false
			m.notice = ""
			return m, nil
		}
		m.pop()
		return m, m.loadDash()
	}
	switch m.settingsMode {
	case "repos":
		return m.updateSettingsRepos(msg)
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
			m.repoHint = ""
			m.settingsInput.SetValue(displayPath(m.settings.ReposDir))
			m.settingsInput.CursorEnd()
			m.settingsInput.Focus()
			return m, textinput.Blink
		case 1:
			m.settingsMode = "keys"
			m.keyCursor = 0
		case 2:
			m.setupStep = stepWelcome
			if m.settings.Preset == "simple" {
				m.presetCursor = 1
			} else {
				m.presetCursor = 0
			}
			if m.settings.ReposDir != "" {
				m.repo.SetValue(displayPath(m.settings.ReposDir))
			}
			m.push(screenSetup)
		case 3:
			return m, m.openSettingsEditor()
		}
	}
	return m, nil
}

func (m Model) updateSettingsRepos(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "tab" {
		if next, ok := completePath(m.settingsInput.Value()); ok {
			m.settingsInput.SetValue(next)
			m.settingsInput.CursorEnd()
		}
		return m, nil
	}
	if m.keys.Match(msg, "open") == "open" {
		m.repo.SetValue(m.settingsInput.Value())
		m.advanceRepo = true
		m.repoSeq++
		return m, m.checkRepos()
	}
	var cmd tea.Cmd
	m.settingsInput, cmd = m.settingsInput.Update(msg)
	return m, cmd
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
		m.notice = "Press the new key for “" + m.keys.Desc(ids[m.keyCursor]) + "”. Esc cancels."
	case "refresh":
		if m.keyCursor >= 0 && m.keyCursor < len(ids) {
			m.keys.Reset(ids[m.keyCursor])
			m.save()
			m.notice = "Reset “" + m.keys.Desc(ids[m.keyCursor]) + "” to the " + m.keys.Preset + " preset."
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
			m.notice = "Removed the key for “" + m.keys.Desc(ids[m.keyCursor]) + "”."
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
	if keyName == "" || keyName == "ctrl+c" {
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
	m.notice = "“" + m.keys.Desc(ids[m.keyCursor]) + "” is now " + keyName + "."
	return m, nil
}

func (m Model) openSettingsEditor() tea.Cmd {
	path := m.paths.SettingsPath()
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	paths := m.paths
	return tea.ExecProcess(exec.Command(editor, path), func(err error) tea.Msg {
		if err != nil {
			return reloadedMsg{err: err}
		}
		settings, loadErr := config.LoadSettings(paths)
		return reloadedMsg{settings: settings, err: loadErr}
	})
}

func (m Model) writeSettings(c *canvas) {
	width := m.bodyWidth()
	switch m.settingsMode {
	case "repos":
		c.writeln(titleStyle.Render("Repositories folder"))
		c.writeln(dimStyle.Render("New sessions list the git repositories in this folder."))
		c.writeln("")
		m.settingsInput.Width = min(70, width-6)
		c.writeln(focusPanel.Width(min(76, width)).Render(m.settingsInput.View()))
		if m.repoHint != "" {
			if m.repoOK {
				c.writeln("  " + okStyle.Render("✓ "+m.repoHint))
			} else {
				c.writeln("  " + errStyle.Render("✕ "+m.repoHint))
			}
		}
		c.writeln("")
		c.writeln(dimStyle.Render("Tab completes folder names. Enter saves. Esc cancels."))
	case "keys":
		m.writeKeys(c)
	default:
		values := []string{
			displayPath(m.settings.ReposDir),
			strings.Title(m.keys.Preset) + " preset",
			"",
			displayPath(m.paths.SettingsPath()),
		}
		for i, item := range settingItems {
			text := pad(item, 24)
			if values[i] != "" {
				text += dimStyle.Render(values[i])
			}
			c.hit("setting", i)
			c.writeln(row(text, i == m.settingsCursor, width))
		}
		c.writeln("")
		c.writeln(dimStyle.Render("Changes save as soon as you make them."))
	}
}

func (m Model) writeKeys(c *canvas) {
	width := m.bodyWidth()
	c.writeln(dimStyle.Render("Enter sets a new key. Backspace removes it. " + m.keys.HelpKey("refresh") + " resets it. Help and Quit always keep a key."))
	c.writeln("")
	ids := m.keys.IDs()
	listH := bodyHeight(m.height) - 4
	conflicts := m.keys.Conflicts()
	if len(conflicts) > 0 {
		listH -= len(conflicts) + 2
	}
	start, end := window(len(ids), m.keyCursor, max(3, listH))
	for i := start; i < end; i++ {
		keys := faintStyle.Render("no key")
		if current := m.keys.Current(ids[i]); len(current) > 0 {
			keys = strings.Join(current, "  ")
		}
		if m.recording && i == m.keyCursor {
			keys = "press a key…"
		}
		c.hit("key", i)
		c.writeln(row(pad(m.keys.Desc(ids[i]), 24)+keys, i == m.keyCursor, width))
	}
	if len(conflicts) > 0 {
		c.writeln("")
		c.writeln(warnStyle.Render("These keys do two things on the same screen:"))
		for _, conflict := range conflicts {
			c.writeln(warnStyle.Render("  " + conflict.String()))
		}
	}
}

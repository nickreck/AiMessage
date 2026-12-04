package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/session"
)

func createStepTitle(step int) string {
	switch step {
	case 0:
		return "Repository"
	case 1:
		return "Starting branch"
	case 2:
		return "Branch"
	case 3:
		return "Agent"
	case 4:
		return "Model"
	case 5:
		return "Name"
	default:
		return "New session"
	}
}

func (m Model) startCreate() (tea.Model, tea.Cmd) {
	m.step = 0
	m.err = ""
	m.notice = ""
	m.otherPath = false
	m.repoFilter = ""
	m.repoCursor = 0
	m.branchCursor = 0
	m.choiceCursor = 0
	m.modelCursor = 0
	m.useExisting = false
	m.selectDefaultProvider()
	m.push(screenCreate)
	return m, m.loadRepos()
}

func (m Model) loadRepos() tea.Cmd {
	dir := m.settings.ReposDir
	svc := m.svc
	return func() tea.Msg {
		if strings.TrimSpace(dir) == "" {
			return reposMsg{err: fmt.Errorf("no repositories folder yet. Choose Other path, or set one in settings")}
		}
		repos, err := gitx.FindRepos(dir, 2)
		recent := map[string]time.Time{}
		if svc != nil {
			if views, listErr := svc.List(true); listErr == nil {
				for _, view := range views {
					stamp := view.Session.UpdatedAt
					if prev, ok := recent[view.Session.RepoPath]; !ok || stamp.After(prev) {
						recent[view.Session.RepoPath] = stamp
					}
				}
			}
		}
		sort.SliceStable(repos, func(i, j int) bool {
			ti, oi := recent[repos[i].Root]
			tj, oj := recent[repos[j].Root]
			if oi != oj {
				return oi
			}
			if oi && oj && !ti.Equal(tj) {
				return ti.After(tj)
			}
			if repos[i].Name != repos[j].Name {
				return repos[i].Name < repos[j].Name
			}
			return repos[i].Root < repos[j].Root
		})
		return reposMsg{repos: repos, err: err}
	}
}

func (m Model) filteredRepos() []gitx.Repository {
	q := strings.ToLower(strings.TrimSpace(m.repoFilter))
	if q == "" {
		return m.repos
	}
	var out []gitx.Repository
	for _, repo := range m.repos {
		if strings.Contains(strings.ToLower(repo.Name), q) || strings.Contains(strings.ToLower(repo.Root), q) {
			out = append(out, repo)
		}
	}
	return out
}

func (m Model) updateCreate(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.keys.Match(msg, "back") == "back" {
		if m.step == 0 && m.otherPath {
			m.otherPath = false
			m.repo.Blur()
			return m, nil
		}
		m.pop()
		return m, m.loadDash()
	}
	if msg.String() == "f" && strings.Contains(m.lastErr, "already checked out") {
		m.useExisting = false
		m.lastErr = ""
		return m, m.submit()
	}
	switch m.step {
	case 0:
		return m.updateRepoStep(msg)
	case 1:
		switch m.keys.Match(msg, "down", "up", "open") {
		case "down":
			if m.branchCursor < len(m.branches)-1 {
				m.branchCursor++
			}
		case "up":
			if m.branchCursor > 0 {
				m.branchCursor--
			}
		case "open":
			if len(m.branches) == 0 {
				return m, nil
			}
			chosen := m.branches[m.branchCursor]
			m.branchName = chosen.Name
			m.choiceCursor = 0
			if chosen.IsDefault {
				m.useExisting = false
				m.step = 3
				m.selectDefaultProvider()
			} else {
				m.step = 2
			}
		}
	case 2:
		switch m.keys.Match(msg, "down", "up", "open") {
		case "down":
			m.choiceCursor = clamp(m.choiceCursor+1, 0, 1)
		case "up":
			m.choiceCursor = clamp(m.choiceCursor-1, 0, 1)
		case "open":
			m.useExisting = m.choiceCursor == 0
			m.step = 3
			m.selectDefaultProvider()
		}
		switch msg.String() {
		case "e":
			m.useExisting = true
			m.choiceCursor = 0
			m.step = 3
			m.selectDefaultProvider()
		case "b":
			m.useExisting = false
			m.choiceCursor = 1
			m.step = 3
			m.selectDefaultProvider()
		}
	case 3:
		providers := []string{}
		if m.svc != nil {
			for range m.svc.Providers.All() {
				providers = append(providers, "")
			}
		}
		switch m.keys.Match(msg, "down", "up", "open") {
		case "down":
			if m.providerCursor < len(providers)-1 {
				m.providerCursor++
			}
		case "up":
			if m.providerCursor > 0 {
				m.providerCursor--
			}
		case "open":
			return m, m.discoverModel()
		}
	case 4:
		return m.updateModelStep(msg, m.advanceToName)
	case 5:
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(msg)
		if m.keys.Match(msg, "open") == "open" && strings.TrimSpace(m.name.Value()) != "" {
			return m, m.submit()
		}
		return m, cmd
	}
	return m, nil
}

func (m Model) advanceToName() (tea.Model, tea.Cmd) {
	m.step = 5
	m.name.Focus()
	return m, textinput.Blink
}

func (m Model) updateRepoStep(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.otherPath {
		if msg.String() == "tab" {
			if next, ok := completePath(m.repo.Value()); ok {
				m.repo.SetValue(next)
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.repo, cmd = m.repo.Update(msg)
		if m.keys.Match(msg, "open") == "open" {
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
	}
	rows := m.filteredRepos()
	switch m.keys.Match(msg, "down", "up", "open") {
	case "down":
		if m.repoCursor < len(rows) {
			m.repoCursor++
		}
	case "up":
		if m.repoCursor > 0 {
			m.repoCursor--
		}
	case "open":
		if m.repoCursor == len(rows) {
			m.otherPath = true
			m.repo.SetValue("")
			m.repo.Focus()
			m.repo.Prompt = "Repository path: "
			return m, textinput.Blink
		}
		if m.repoCursor >= len(rows) {
			return m, nil
		}
		chosen := rows[m.repoCursor]
		m.repo.SetValue(chosen.Root)
		return m, func() tea.Msg {
			branches, err := gitx.Branches(context.Background(), chosen.Root)
			return branchesMsg{branches: branches, err: err}
		}
	default:
		switch msg.String() {
		case "backspace":
			if m.repoFilter != "" {
				runes := []rune(m.repoFilter)
				m.repoFilter = string(runes[:len(runes)-1])
				m.repoCursor = 0
			}
		default:
			if msg.Type == tea.KeyRunes {
				m.repoFilter += string(msg.Runes)
				m.repoCursor = 0
			}
		}
	}
	return m, nil
}

func (m Model) discoverModel() tea.Cmd {
	if m.svc == nil {
		return func() tea.Msg { return modelsMsg{err: fmt.Errorf("no providers configured")} }
	}
	all := m.svc.Providers.All()
	if m.providerCursor < 0 || m.providerCursor >= len(all) {
		return nil
	}
	p := all[m.providerCursor]
	return func() tea.Msg {
		found, err := p.Discover(context.Background())
		return modelsMsg{models: found.Models, manual: found.Manual, note: found.Note, err: err}
	}
}

func (m Model) onModels(msg modelsMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err.Error()
		return m, nil
	}
	m.models = msg.models
	m.manualModel = msg.manual
	m.modelNote = msg.note
	m.modelCursor = 0
	if !msg.manual && m.settings.DefaultModel != "" {
		for i, model := range msg.models {
			if model == m.settings.DefaultModel {
				m.modelCursor = i
				break
			}
		}
	}
	if m.screen == screenSetup {
		m.setupSub = 1
	} else if m.screen == screenSettings {
		m.settingsMode = "model"
	} else {
		m.step = 4
	}
	if msg.manual {
		if m.settings.DefaultModel != "" {
			m.model.SetValue(m.settings.DefaultModel)
		}
		m.model.Focus()
		return m, textinput.Blink
	}
	return m, nil
}

func (m Model) updateModelStep(msg tea.KeyMsg, done func() (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	if m.manualModel {
		var cmd tea.Cmd
		m.model, cmd = m.model.Update(msg)
		if m.keys.Match(msg, "open") == "open" && strings.TrimSpace(m.model.Value()) != "" {
			return done()
		}
		return m, cmd
	}
	switch m.keys.Match(msg, "down", "up", "open") {
	case "down":
		if m.modelCursor < len(m.models)-1 {
			m.modelCursor++
		}
	case "up":
		if m.modelCursor > 0 {
			m.modelCursor--
		}
	case "open":
		if len(m.models) == 0 {
			return m, nil
		}
		m.model.SetValue(m.models[m.modelCursor])
		return done()
	}
	return m, nil
}

func (m Model) submit() tea.Cmd {
	req := session.CreateRequest{
		RepoPath: m.repo.Value(), Provider: m.providerID(),
		Model: strings.TrimSpace(m.model.Value()), Name: strings.TrimSpace(m.name.Value()),
		UseExisting: m.useExisting, StartBranch: m.branchName,
	}
	return func() tea.Msg {
		sess, err := m.svc.Create(context.Background(), req)
		return createdMsg{view: session.View{Session: sess}, err: err}
	}
}

func (m Model) onCreated(msg createdMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if conflict, ok := session.IsConflict(msg.err); ok {
			m.confirm = &dialog{
				prompt:  conflict.Error(),
				yesText: "Create a new branch",
				noText:  "Cancel",
				yes: func() tea.Cmd {
					m.useExisting = false
					return m.submit()
				},
			}
			return m, nil
		}
		m.err = msg.err.Error()
		if msg.view.Session.ID != "" {
			m.push(screenSession)
			m.current = msg.view
			m.input.Focus()
			return m, textinput.Blink
		}
		return m, nil
	}
	m.stack = nil
	m.screen = screenSession
	m.current = msg.view
	m.err = ""
	m.input.Focus()
	return m, tea.Batch(textinput.Blink, m.openCmd(msg.view.Session.ID))
}

func (m Model) writeCreate(c *canvas) {
	switch m.step {
	case 0:
		m.writeRepoStep(c)
	case 1:
		c.writeln("Choose the branch this session starts from.")
		c.writeln("")
		if len(m.branches) == 0 {
			c.writeln("This repository has no branches.")
			return
		}
		start, end := window(len(m.branches), m.branchCursor, bodyHeight(m.height))
		for i := start; i < end; i++ {
			branch := m.branches[i]
			line := branch.Name
			if branch.IsDefault {
				line += "  default"
			}
			if branch.CheckedOut != "" {
				line += "  checked out"
			}
			c.hit("branch", i)
			if i == m.branchCursor {
				line = selStyle.Render(line)
			}
			c.writeln(line)
		}
	case 2:
		c.writeln("What should the session use " + m.branchName + " for?")
		c.writeln("")
		options := []string{
			"Use " + m.branchName + " as the session branch",
			"Create a new branch from " + m.branchName,
		}
		for i, option := range options {
			c.hit("choice", i)
			line := option
			if i == m.choiceCursor {
				line = selStyle.Render(line)
			}
			c.writeln(line)
		}
		c.writeln("")
		c.writeln(dimStyle.Render("e uses this branch. b creates a new one."))
	case 3:
		c.writeln("Choose the agent. Enter keeps the highlighted one.")
		c.writeln("")
		if m.svc == nil {
			c.writeln("No agents are configured.")
			return
		}
		for i, p := range m.svc.Providers.All() {
			line := p.Name()
			if p.ID() == m.settings.DefaultProvider {
				line += "  default"
			}
			c.hit("provider", i)
			if i == m.providerCursor {
				line = selStyle.Render(line)
			}
			c.writeln(line)
		}
	case 4:
		c.writeln("Choose a model.")
		if m.modelNote != "" {
			c.writeln(dimStyle.Render(m.modelNote))
		}
		c.writeln("")
		m.writeModelList(c)
	case 5:
		c.writeln("Name this session. You'll see this name on the dashboard.")
		c.writeln("")
		c.writeln(m.name.View())
	}
}

func (m Model) writeRepoStep(c *canvas) {
	if m.otherPath {
		c.writeln("Path to a git repository. Tab completes directories.")
		c.writeln("")
		c.writeln(m.repo.View())
		return
	}
	dir := displayPath(m.settings.ReposDir)
	if dir == "" {
		dir = "not set"
	}
	c.writeln("Repositories in " + dir + ". Type to filter.")
	if m.repoFilter != "" {
		c.writeln("Filter: " + m.repoFilter)
	}
	c.writeln("")
	rows := m.filteredRepos()
	total := len(rows) + 1
	start, end := window(total, m.repoCursor, bodyHeight(m.height))
	for i := start; i < end; i++ {
		var line string
		if i == len(rows) {
			line = "Other path..."
		} else {
			line = fmt.Sprintf("%-20s %s", trim(rows[i].Name, 20), displayPath(rows[i].Root))
		}
		c.hit("repo", i)
		if i == m.repoCursor {
			line = selStyle.Render(line)
		}
		c.writeln(line)
	}
	if len(rows) == 0 && m.repoFilter == "" {
		c.writeln("")
		c.writeln(dimStyle.Render("No git repositories found there. Choose Other path to type one."))
	}
}

func (m Model) writeModelList(c *canvas) {
	if m.manualModel {
		c.writeln(m.model.View())
		return
	}
	if len(m.models) == 0 {
		c.writeln("No models were found.")
		return
	}
	start, end := window(len(m.models), m.modelCursor, bodyHeight(m.height))
	for i := start; i < end; i++ {
		line := m.models[i]
		if m.models[i] == m.settings.DefaultModel {
			line += "  default"
		}
		c.hit("model", i)
		if i == m.modelCursor {
			line = selStyle.Render(m.models[i])
			if m.models[i] == m.settings.DefaultModel {
				line += "  default"
			}
		}
		c.writeln(line)
	}
}

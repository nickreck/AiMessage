package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/session"
)

type fieldID int

const (
	fieldRepo fieldID = iota
	fieldBranch
	fieldMode
	fieldModel
	fieldName
	fieldSubmit
)

var fieldLabels = map[fieldID]string{
	fieldRepo:   "Repository",
	fieldBranch: "Branch",
	fieldMode:   "Work on",
	fieldModel:  "Model",
	fieldName:   "Name",
}

// form is the new-session screen: every choice is visible at once, and
// list choices open as dropdowns under their field.
type form struct {
	focus fieldID

	repoDD   dropdown
	branchDD dropdown
	modeDD   dropdown
	modelDD  dropdown

	repoPath   string
	repoName   string
	branches   []gitx.Branch
	branch     gitx.Branch
	useExist   bool
	provider   string
	model      string
	repoOther  bool
	modelOther string

	loadingRepos    bool
	loadingBranches bool
	loadingModels   bool
	submitting      bool
	errs            map[fieldID]string
}

func (f form) typing() bool {
	return f.focus == fieldName || (f.focus == fieldRepo && f.repoOther) || (f.focus == fieldModel && f.modelOther != "") ||
		(f.openDropdownConst() != nil)
}

func (f *form) fields() []fieldID {
	out := []fieldID{fieldRepo, fieldBranch}
	if f.branch.Name != "" && !f.branch.IsDefault {
		out = append(out, fieldMode)
	}
	return append(out, fieldModel, fieldName, fieldSubmit)
}

func (f *form) dropdownFor(id fieldID) *dropdown {
	switch id {
	case fieldRepo:
		return &f.repoDD
	case fieldBranch:
		return &f.branchDD
	case fieldMode:
		return &f.modeDD
	case fieldModel:
		return &f.modelDD
	}
	return nil
}

func (f *form) openDropdown() *dropdown {
	if dd := f.dropdownFor(f.focus); dd != nil && dd.open {
		return dd
	}
	return nil
}

func (f form) openDropdownConst() *dropdown {
	return (&f).openDropdown()
}

func (f *form) moveFocus(delta int) {
	fields := f.fields()
	pos := 0
	for i, id := range fields {
		if id == f.focus {
			pos = i
		}
	}
	pos = clamp(pos+delta, 0, len(fields)-1)
	f.focus = fields[pos]
}

type reposMsg struct {
	repos  []gitx.Repository
	recent map[string]bool
	err    error
}
type branchesMsg struct {
	path     string
	branches []gitx.Branch
	err      error
}
type modelGroup struct {
	id, name string
	found    provider.Discovery
	err      error
}
type catalogMsg struct{ groups []modelGroup }

func (m Model) startCreate() (tea.Model, tea.Cmd) {
	m.form = form{focus: fieldRepo, loadingRepos: true, loadingModels: true, errs: map[fieldID]string{}}
	m.name.SetValue("")
	m.name.Blur()
	m.model.SetValue("")
	m.err = ""
	m.push(screenCreate)
	return m, tea.Batch(m.loadRepos(), m.loadCatalog())
}

func (m Model) loadRepos() tea.Cmd {
	dir := m.settings.ReposDir
	svc := m.svc
	return func() tea.Msg {
		if strings.TrimSpace(dir) == "" {
			return reposMsg{err: fmt.Errorf("no repositories folder is set")}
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
			return strings.ToLower(repos[i].Name) < strings.ToLower(repos[j].Name)
		})
		used := map[string]bool{}
		for path := range recent {
			used[path] = true
		}
		return reposMsg{repos: repos, recent: used, err: err}
	}
}

func (m Model) loadCatalog() tea.Cmd {
	if m.svc == nil {
		return func() tea.Msg { return catalogMsg{} }
	}
	providers := m.svc.Providers.All()
	return func() tea.Msg {
		groups := make([]modelGroup, len(providers))
		var wg sync.WaitGroup
		for i, p := range providers {
			wg.Add(1)
			go func(i int, p provider.Provider) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				found, err := p.Discover(ctx)
				groups[i] = modelGroup{id: p.ID(), name: p.Name(), found: found, err: err}
			}(i, p)
		}
		wg.Wait()
		return catalogMsg{groups: groups}
	}
}

func loadBranches(path string) tea.Cmd {
	return func() tea.Msg {
		repo, err := gitx.Discover(path)
		if err != nil {
			return branchesMsg{path: path, err: err}
		}
		branches, err := gitx.Branches(context.Background(), repo.Root)
		return branchesMsg{path: repo.Root, branches: branches, err: err}
	}
}

func modelValue(providerID, model string) string { return providerID + "\x00" + model }

func splitModelValue(v string) (string, string) {
	providerID, model, _ := strings.Cut(v, "\x00")
	return providerID, model
}

func (m Model) updateFormData(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := &m.form
	switch msg := msg.(type) {
	case reposMsg:
		f.loadingRepos = false
		var items []ddItem
		for _, repo := range msg.repos {
			detail := displayPath(repo.Root)
			if msg.recent[repo.Root] {
				detail = "recent  ·  " + detail
			}
			items = append(items, ddItem{label: repo.Name, detail: detail, value: repo.Root})
		}
		items = append(items, ddItem{label: "Other folder…", detail: "type a path", kind: itemOther})
		f.repoDD = dropdown{items: items}
		f.repoDD.clampCursor()
		if msg.err != nil {
			f.errs[fieldRepo] = msg.err.Error()
		}
		if m.screen == screenCreate && f.focus == fieldRepo && f.repoPath == "" {
			f.repoDD.open = true
		}
	case branchesMsg:
		f.loadingBranches = false
		if msg.err != nil {
			f.errs[fieldRepo] = msg.err.Error()
			f.repoPath = ""
			return m, nil
		}
		f.repoPath = msg.path
		f.branches = msg.branches
		var items []ddItem
		chosen := ""
		for _, b := range msg.branches {
			var tags []string
			if b.IsDefault {
				tags = append(tags, "default")
				chosen = b.Name
			}
			if b.CheckedOut != "" {
				tags = append(tags, "checked out at "+displayPath(b.CheckedOut))
			}
			items = append(items, ddItem{label: b.Name, detail: strings.Join(tags, "  ·  "), value: b.Name})
		}
		f.branchDD = dropdown{items: items}
		if chosen == "" && len(msg.branches) > 0 {
			chosen = msg.branches[0].Name
		}
		f.branchDD.selectValue(chosen)
		m.chooseBranch(chosen)
	case catalogMsg:
		f.loadingModels = false
		f.modelDD = buildCatalog(msg.groups)
		f.modelDD.clampCursor()
		preferred := ""
		if m.settings.DefaultProvider != "" && m.settings.DefaultModel != "" {
			preferred = modelValue(m.settings.DefaultProvider, m.settings.DefaultModel)
		}
		if preferred == "" || !f.modelDD.selectValue(preferred) {
			for _, g := range msg.groups {
				if g.found.Default != "" && f.modelDD.selectValue(modelValue(g.id, g.found.Default)) {
					break
				}
			}
		}
		if f.model == "" {
			if item, ok := f.modelDD.current(); ok && item.kind == itemOption {
				f.provider, f.model = splitModelValue(item.value)
			}
		}
	}
	return m, nil
}

func buildCatalog(groups []modelGroup) dropdown {
	var items []ddItem
	for _, g := range groups {
		header := ddItem{label: g.name, group: g.id, kind: itemHeader}
		switch {
		case g.err != nil:
			header.detail = g.err.Error()
		case g.found.Missing:
			header.detail = "not installed  ·  run agentctl setup to install it"
		default:
			header.detail = g.found.Note
		}
		items = append(items, header)
		if g.err != nil || g.found.Missing {
			continue
		}
		for _, model := range g.found.Models {
			detail := ""
			if model == g.found.Default {
				detail = "default"
			}
			items = append(items, ddItem{label: model, detail: detail, value: modelValue(g.id, model), group: g.id})
		}
		if g.found.Manual || len(g.found.Models) == 0 {
			items = append(items, ddItem{label: "Other " + g.name + " model…", detail: "type a model id", value: g.id, group: g.id, kind: itemOther})
		}
	}
	if len(items) == 0 {
		items = append(items, ddItem{label: "No agents are configured", kind: itemNote})
	}
	return dropdown{items: items}
}

func (m *Model) chooseBranch(name string) {
	f := &m.form
	for _, b := range f.branches {
		if b.Name != name {
			continue
		}
		f.branch = b
		f.useExist = false
		label := "A new branch from " + b.Name
		f.modeDD = dropdown{items: []ddItem{
			{label: label, detail: "recommended", value: "new"},
			{label: "The " + b.Name + " branch itself", detail: checkedOutNote(b), value: "existing"},
		}}
		f.modeDD.clampCursor()
		delete(f.errs, fieldBranch)
		return
	}
}

func checkedOutNote(b gitx.Branch) string {
	if b.CheckedOut != "" {
		return "already checked out elsewhere"
	}
	return "commits go straight to it"
}

func (m Model) updateCreate(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.form
	if f.submitting {
		return m, nil
	}
	if f.openDropdown() != nil {
		return m.updateOpenDropdown(msg)
	}
	key := msg.String()
	if f.focus == fieldRepo && f.repoOther {
		return m.updateTypedRepo(msg)
	}
	if f.focus == fieldModel && f.modelOther != "" {
		return m.updateTypedModel(msg)
	}
	switch key {
	case "tab":
		m.focusField(1)
		return m, m.focusCmd()
	case "shift+tab":
		m.focusField(-1)
		return m, m.focusCmd()
	}
	if f.focus == fieldName {
		switch key {
		case "up":
			m.focusField(-1)
			return m, nil
		case "down":
			m.focusField(1)
			return m, nil
		case "esc":
			m.pop()
			return m, m.loadDash()
		case "enter":
			m.focusField(1)
			return m, nil
		}
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(msg)
		delete(f.errs, fieldName)
		return m, cmd
	}
	switch m.keys.Match(msg, "back", "up", "down", "open") {
	case "back":
		m.pop()
		return m, m.loadDash()
	case "up":
		m.focusField(-1)
		return m, m.focusCmd()
	case "down":
		m.focusField(1)
		return m, m.focusCmd()
	case "open":
		return m.activateField()
	}
	if key == " " || key == "space" {
		return m.activateField()
	}
	return m, nil
}

func (m *Model) focusField(delta int) {
	m.form.moveFocus(delta)
	if m.form.focus == fieldName {
		m.name.Focus()
	} else {
		m.name.Blur()
	}
}

func (m Model) focusCmd() tea.Cmd {
	if m.form.focus == fieldName {
		return textinput.Blink
	}
	return nil
}

func (m Model) activateField() (tea.Model, tea.Cmd) {
	f := &m.form
	switch f.focus {
	case fieldSubmit:
		return m.submitForm()
	case fieldName:
		m.focusField(1)
		return m, nil
	case fieldBranch:
		if f.repoPath == "" {
			f.errs[fieldBranch] = "Choose a repository first."
			return m, nil
		}
	case fieldModel:
		if f.loadingModels {
			return m, nil
		}
	case fieldRepo:
		if f.loadingRepos {
			return m, nil
		}
	}
	if dd := f.dropdownFor(f.focus); dd != nil {
		dd.open = true
		dd.filter = ""
		dd.clampCursor()
	}
	return m, nil
}

func (m Model) updateOpenDropdown(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dd := m.form.openDropdown()
	switch msg.String() {
	case "esc":
		dd.close()
		return m, nil
	case "up", "shift+tab", "ctrl+p":
		dd.move(-1)
		return m, nil
	case "down", "tab", "ctrl+n":
		dd.move(1)
		return m, nil
	case "enter":
		return m.pickOption()
	case "backspace":
		if dd.filter != "" {
			runes := []rune(dd.filter)
			dd.setFilter(string(runes[:len(runes)-1]))
		}
		return m, nil
	}
	if msg.Type == tea.KeyRunes {
		dd.setFilter(dd.filter + string(msg.Runes))
	}
	return m, nil
}

func (m Model) pickOption() (tea.Model, tea.Cmd) {
	f := &m.form
	dd := f.dropdownFor(f.focus)
	if dd == nil {
		return m, nil
	}
	item, ok := dd.current()
	if !ok {
		return m, nil
	}
	dd.close()
	delete(f.errs, f.focus)
	switch f.focus {
	case fieldRepo:
		if item.kind == itemOther {
			f.repoOther = true
			m.repo.SetValue("")
			if m.settings.ReposDir != "" {
				m.repo.SetValue(displayPath(m.settings.ReposDir) + "/")
			}
			m.repo.CursorEnd()
			m.repo.Focus()
			return m, textinput.Blink
		}
		f.repoName = item.label
		return m.useRepo(item.value)
	case fieldBranch:
		m.chooseBranch(item.value)
	case fieldMode:
		f.useExist = item.value == "existing"
	case fieldModel:
		if item.kind == itemOther {
			f.modelOther = item.value
			m.model.SetValue("")
			m.model.Focus()
			return m, textinput.Blink
		}
		f.provider, f.model = splitModelValue(item.value)
	}
	m.advance()
	return m, m.focusCmd()
}

func (m Model) useRepo(path string) (tea.Model, tea.Cmd) {
	f := &m.form
	f.repoPath = ""
	f.branch = gitx.Branch{}
	f.branches = nil
	f.loadingBranches = true
	m.repo.SetValue(path)
	m.advance()
	return m, tea.Batch(loadBranches(path), m.focusCmd())
}

// advance moves to the next field that still needs an answer, or Name.
func (m *Model) advance() {
	f := &m.form
	switch {
	case f.repoPath == "" && !f.loadingBranches:
		f.focus = fieldRepo
	case f.model == "":
		f.focus = fieldModel
	default:
		f.focus = fieldName
	}
	if f.focus == fieldName {
		m.name.Focus()
	} else {
		m.name.Blur()
	}
}

func (m Model) updateTypedRepo(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.form
	switch msg.String() {
	case "esc":
		f.repoOther = false
		m.repo.Blur()
		return m, nil
	case "tab":
		if next, ok := completePath(m.repo.Value()); ok {
			m.repo.SetValue(next)
			m.repo.CursorEnd()
		}
		return m, nil
	case "enter":
		path, err := config.ExpandPath(m.repo.Value())
		if err != nil {
			f.errs[fieldRepo] = err.Error()
			return m, nil
		}
		f.repoOther = false
		m.repo.Blur()
		f.repoName = ""
		return m.useRepo(path)
	}
	var cmd tea.Cmd
	m.repo, cmd = m.repo.Update(msg)
	return m, cmd
}

func (m Model) updateTypedModel(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.form
	switch msg.String() {
	case "esc":
		f.modelOther = ""
		m.model.Blur()
		return m, nil
	case "enter":
		value := strings.TrimSpace(m.model.Value())
		if value == "" {
			f.errs[fieldModel] = "Type a model id, or press Esc to pick from the list."
			return m, nil
		}
		f.provider, f.model = f.modelOther, value
		f.modelOther = ""
		m.model.Blur()
		delete(f.errs, fieldModel)
		m.advance()
		return m, m.focusCmd()
	}
	var cmd tea.Cmd
	m.model, cmd = m.model.Update(msg)
	return m, cmd
}

func (m Model) clickField(index int) (tea.Model, tea.Cmd) {
	f := &m.form
	id := fieldID(index)
	if dd := f.openDropdown(); dd != nil {
		dd.close()
	}
	f.focus = id
	if id == fieldName {
		m.name.Focus()
		return m, textinput.Blink
	}
	m.name.Blur()
	return m.activateField()
}

func (m Model) clickOption(pos int) (tea.Model, tea.Cmd) {
	dd := m.form.openDropdown()
	if dd == nil {
		return m, nil
	}
	vis := dd.visible()
	if pos < 0 || pos >= len(vis) || !dd.items[vis[pos]].selectable() {
		return m, nil
	}
	dd.cursor = pos
	return m.pickOption()
}

func (m Model) submitForm() (tea.Model, tea.Cmd) {
	f := &m.form
	f.errs = map[fieldID]string{}
	name := strings.TrimSpace(m.name.Value())
	switch {
	case f.repoPath == "":
		f.errs[fieldRepo] = "Choose a repository."
		f.focus = fieldRepo
	case f.branch.Name == "":
		f.errs[fieldBranch] = "Choose a branch."
		f.focus = fieldBranch
	case f.model == "":
		f.errs[fieldModel] = "Choose a model."
		f.focus = fieldModel
	case name == "":
		f.errs[fieldName] = "Give the session a name."
		f.focus = fieldName
		m.name.Focus()
		return m, textinput.Blink
	default:
		f.submitting = true
		m.notice = "Creating the worktree and starting the agent…"
		return m, m.submit(f.useExist)
	}
	return m, nil
}

func (m Model) submit(useExisting bool) tea.Cmd {
	f := m.form
	req := session.CreateRequest{
		RepoPath: f.repoPath, StartBranch: f.branch.Name, UseExisting: useExisting,
		Provider: f.provider, Model: f.model, Name: strings.TrimSpace(m.name.Value()),
		Width: m.paneWidth(), Height: m.paneHeight(),
	}
	return func() tea.Msg {
		sess, err := m.svc.Create(context.Background(), req)
		return createdMsg{view: session.View{Session: sess}, provider: req.Provider, model: req.Model, err: err}
	}
}

func (m Model) onCreated(msg createdMsg) (tea.Model, tea.Cmd) {
	m.form.submitting = false
	m.notice = ""
	if msg.err != nil {
		if conflict, ok := session.IsConflict(msg.err); ok {
			m.confirm = &dialog{
				prompt:  conflict.Branch + " is checked out elsewhere. Start a new branch from it instead?",
				yesText: "New branch",
				noText:  "Cancel",
				yes: func() tea.Cmd {
					return m.submit(false)
				},
			}
			return m, nil
		}
		m.err = msg.err.Error()
		if msg.view.Session.ID != "" {
			m.stack = nil
			m.screen = screenSession
			m.current = msg.view
			m.input.Focus()
			return m, textinput.Blink
		}
		return m, nil
	}
	m.settings.DefaultProvider = msg.provider
	m.settings.DefaultModel = msg.model
	m.save()
	m.stack = []screen{screenDash}
	m.screen = screenSession
	m.current = msg.view
	m.err = ""
	m.input.Focus()
	m.sizeViewport()
	return m, tea.Batch(textinput.Blink, m.openCmd(msg.view.Session.ID))
}

const labelWidth = 12

func (m Model) writeCreate(c *canvas) {
	f := m.form
	width := m.bodyWidth()
	c.writeln(dimStyle.Render("Each session runs an agent in its own copy of the repository, on its own branch."))
	c.writeln("")
	for _, id := range (&f).fields() {
		if id == fieldSubmit {
			c.writeln("")
			style := buttonStyle
			if f.focus == fieldSubmit {
				style = buttonFocus
			}
			label := "Create session"
			if f.submitting {
				label = "Creating…"
			}
			c.hitLines("field", int(fieldSubmit), 3)
			c.writeln(style.Render(label))
			continue
		}
		m.writeField(c, id, width)
	}
}

func (m Model) writeField(c *canvas, id fieldID, width int) {
	f := m.form
	focused := f.focus == id
	label := pad(fieldLabels[id], labelWidth)
	if focused {
		label = accentStyle.Bold(true).Render(label)
	} else {
		label = dimStyle.Render(label)
	}
	value, placeholder := m.fieldValue(id)
	valueWidth := max(10, width-labelWidth-4)
	var shown string
	switch {
	case id == fieldName:
		m.name.Width = valueWidth - 2
		shown = m.name.View()
	case id == fieldRepo && f.repoOther:
		m.repo.Width = valueWidth - 2
		shown = m.repo.View()
	case id == fieldModel && f.modelOther != "":
		m.model.Width = valueWidth - 2
		shown = m.model.View()
	case value == "":
		shown = faintStyle.Render(placeholder)
	default:
		shown = value
	}
	arrow := ""
	if dd := (&f).dropdownFor(id); dd != nil && !(id == fieldRepo && f.repoOther) && !(id == fieldModel && f.modelOther != "") {
		arrow = faintStyle.Render(" ▾")
		if dd.open {
			arrow = accentStyle.Render(" ▴")
		}
	}
	marker := "  "
	if focused {
		marker = accentStyle.Render("▌ ")
	}
	c.hit("field", int(id))
	c.writeln(marker + label + fit(shown, valueWidth) + arrow)
	if msg := f.errs[id]; msg != "" {
		c.writeln(strings.Repeat(" ", labelWidth+2) + errStyle.Render(msg))
	} else if hint := m.fieldHint(id); hint != "" && focused {
		c.writeln(strings.Repeat(" ", labelWidth+2) + faintStyle.Render(hint))
	}
	if dd := (&f).dropdownFor(id); dd != nil && dd.open && focused {
		m.writeDropdown(c, *dd, width)
	}
}

func (m Model) fieldValue(id fieldID) (string, string) {
	f := m.form
	switch id {
	case fieldRepo:
		if f.loadingBranches {
			return dimStyle.Render("loading branches…"), ""
		}
		if f.repoPath == "" {
			if f.loadingRepos {
				return "", "looking for repositories…"
			}
			return "", "choose a repository"
		}
		name := f.repoName
		if name == "" {
			name = gitx.SanitizeName(lastPathPart(f.repoPath))
		}
		return name + "  " + faintStyle.Render(displayPath(f.repoPath)), ""
	case fieldBranch:
		if f.branch.Name == "" {
			return "", "choose a repository first"
		}
		text := f.branch.Name
		if f.branch.IsDefault {
			text += faintStyle.Render("  default")
		}
		return text, ""
	case fieldMode:
		if f.useExist {
			return "The " + f.branch.Name + " branch itself", ""
		}
		return "A new branch from " + f.branch.Name, ""
	case fieldModel:
		if f.model == "" {
			if f.loadingModels {
				return "", "finding models…"
			}
			return "", "choose a model"
		}
		return f.model + faintStyle.Render("  "+m.providerName(f.provider)), ""
	}
	return "", ""
}

func (m Model) fieldHint(id fieldID) string {
	f := m.form
	switch id {
	case fieldRepo:
		if f.repoOther {
			return "Tab completes folders. Enter uses this path. Esc goes back to the list."
		}
		return "Enter opens the list. Type to filter it."
	case fieldBranch:
		return "The session starts from this branch."
	case fieldMode:
		return "A new branch keeps your branch untouched until you merge."
	case fieldModel:
		if f.modelOther != "" {
			return "Type the exact model id. Enter saves it. Esc goes back to the list."
		}
		return "Models from every agent you have installed."
	case fieldName:
		return "Shown on the dashboard and used for the branch name."
	}
	return ""
}

func (m Model) writeDropdown(c *canvas, dd dropdown, width int) {
	inner := max(20, width-labelWidth-4)
	left := strings.Repeat(" ", labelWidth+2)
	vis := dd.visible()
	maxRows := max(3, bodyHeight(m.height)-len(c.lines)-6)
	start, end := window(len(vis), dd.cursor, maxRows)
	if dd.filter != "" {
		c.writeln(left + faintStyle.Render("filter: ") + dd.filter)
	} else {
		c.writeln(left + faintStyle.Render("type to filter  ·  ↑↓ move  ·  enter choose  ·  esc close"))
	}
	if len(vis) == 0 {
		c.writeln(left + dimStyle.Render("  nothing matches"))
		return
	}
	if start > 0 {
		c.writeln(left + faintStyle.Render("  ↑ more"))
	}
	for pos := start; pos < end; pos++ {
		item := dd.items[vis[pos]]
		switch item.kind {
		case itemHeader:
			text := titleStyle.Render(item.label)
			if item.detail != "" {
				text += "  " + dimStyle.Render(item.detail)
			}
			c.writeln(left + fit(text, inner))
			continue
		case itemNote:
			c.writeln(left + dimStyle.Render("  "+item.label))
			continue
		}
		label := item.label
		if item.kind == itemOther {
			label = accentStyle.Render(label)
		}
		labelW := min(32, max(12, inner/2))
		text := pad(label, labelW)
		if item.detail != "" {
			text += " " + dimStyle.Render(item.detail)
		}
		c.hit("option", pos)
		c.writeln(left + "  " + row(fit(text, inner-4), pos == dd.cursor, inner-2))
	}
	if end < len(vis) {
		c.writeln(left + faintStyle.Render("  ↓ more"))
	}
}

func lastPathPart(path string) string {
	path = strings.TrimRight(path, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

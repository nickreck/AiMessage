package tui

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/gitx"
	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/session"
)

type createStep int

const (
	stepRepo createStep = iota
	stepDetails
)

type fieldID int

const (
	fieldName fieldID = iota
	fieldModel
	fieldBranch
	fieldRepo
	fieldSubmit
)

var detailFields = []fieldID{fieldName, fieldModel, fieldBranch, fieldRepo, fieldSubmit}

var fieldLabels = map[fieldID]string{
	fieldModel:  "Model",
	fieldBranch: "Branch",
	fieldRepo:   "Repository",
}

// form is the new-session flow: pick a repository, then name the work.
// Model and branch start with sensible choices and open as full lists.
type form struct {
	step    createStep
	focus   fieldID
	picking bool

	repoDD   dropdown
	branchDD dropdown
	modelDD  dropdown

	repoPath   string
	repoName   string
	branches   []gitx.Branch
	branch     gitx.Branch
	useExist   bool
	provider   string
	model      string
	modelLabel string
	repoOther  bool
	modelOther string
	hidden     []string

	loadingRepos    bool
	loadingBranches bool
	loadingModels   bool
	submitting      bool
	errs            map[fieldID]string
}

func (f form) typing() bool {
	return f.step == stepRepo || f.picking || f.modelOther != "" || f.focus == fieldName
}

// list is the list currently filling the screen, if any.
func (f *form) list() *dropdown {
	if f.step == stepRepo {
		if f.repoOther {
			return nil
		}
		return &f.repoDD
	}
	if !f.picking {
		return nil
	}
	switch f.focus {
	case fieldModel:
		return &f.modelDD
	case fieldBranch:
		return &f.branchDD
	}
	return nil
}

func (f *form) moveFocus(delta int) {
	pos := 0
	for i, id := range detailFields {
		if id == f.focus {
			pos = i
		}
	}
	f.focus = detailFields[clamp(pos+delta, 0, len(detailFields)-1)]
}

func (m *Model) wheelCreate(delta int) {
	if dd := m.form.list(); dd != nil {
		dd.move(delta)
		return
	}
	if m.form.step == stepDetails {
		m.focusField(delta)
	}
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
	auth     provider.AuthResult
	err      error
}
type catalogMsg struct{ groups []modelGroup }

func (m Model) startCreate() (tea.Model, tea.Cmd) {
	m.form = form{step: stepRepo, loadingRepos: true, loadingModels: true, errs: map[fieldID]string{}}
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
	providers := selectableProviders(m.svc.Providers.All())
	return func() tea.Msg {
		groups := make([]modelGroup, len(providers))
		var wg sync.WaitGroup
		for i, p := range providers {
			wg.Add(1)
			go func(i int, p provider.Provider) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				g := modelGroup{id: p.ID(), name: p.Name()}
				g.found, g.err = p.Discover(ctx)
				if g.err == nil && !g.found.Missing {
					g.auth, _ = p.Auth(ctx)
				}
				groups[i] = g
			}(i, p)
		}
		wg.Wait()
		return catalogMsg{groups: groups}
	}
}

// selectableProviders is the model list. The grok CLI only offers grok-4.7,
// which is already covered by Cursor Agent, so it is not a choice here.
// It stays registered so existing sessions still open.
func selectableProviders(all []provider.Provider) []provider.Provider {
	var out []provider.Provider
	for _, p := range all {
		if p.ID() == "grok" {
			continue
		}
		out = append(out, p)
	}
	return out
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
				detail += "  ·  recent"
			}
			items = append(items, ddItem{label: repo.Name, detail: detail, value: repo.Root})
		}
		items = append(items, ddItem{label: "Other folder…", detail: "type a path", kind: itemOther})
		f.repoDD = dropdown{items: items, open: true}
		f.repoDD.clampCursor()
		if msg.err != nil {
			f.errs[fieldRepo] = msg.err.Error()
		}
	case branchesMsg:
		f.loadingBranches = false
		if msg.err != nil {
			f.errs[fieldRepo] = msg.err.Error()
			f.repoPath = ""
			f.step = stepRepo
			m.name.Blur()
			return m, nil
		}
		f.repoPath = msg.path
		f.branches = msg.branches
		f.branchDD = buildBranches(msg.branches)
		chosen := ""
		for _, b := range msg.branches {
			if b.IsDefault {
				chosen = b.Name
			}
		}
		if chosen == "" && len(msg.branches) > 0 {
			chosen = msg.branches[0].Name
		}
		f.branchDD.selectValue(branchValue(false, chosen))
		m.chooseBranch(branchValue(false, chosen))
	case catalogMsg:
		f.loadingModels = false
		if m.notice == "Loading models…" {
			m.notice = ""
		}
		f.modelDD, f.hidden = buildCatalog(msg.groups)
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
				f.modelLabel = item.label
			}
		}
	}
	return m, nil
}

// buildCatalog lists the models of every agent that is installed and signed
// in. Agents left out are returned as short reasons to show under the field.
func buildCatalog(groups []modelGroup) (dropdown, []string) {
	var items, others, signIn []ddItem
	var hidden []string
	for _, g := range groups {
		switch {
		case g.err != nil:
			hidden = append(hidden, g.name+" could not list models")
			continue
		case g.found.Missing || g.auth.Status == provider.AuthMissing:
			hidden = append(hidden, g.name+" is not installed")
			continue
		case g.auth.Status == provider.AuthLoggedOut:
			hidden = append(hidden, g.name+" is not signed in")
			if len(g.auth.Login) > 0 {
				signIn = append(signIn, ddItem{
					label: "Sign in to " + g.name + "…", detail: "its models appear here afterwards",
					value: loginValue(g.auth.Login), group: "signin", kind: itemOther,
				})
			}
			continue
		}
		items = append(items, ddItem{label: g.name, detail: g.found.Note, group: g.id, kind: itemHeader})
		for _, model := range g.found.Models {
			label := g.found.Label(model)
			var parts []string
			if label != model {
				parts = append(parts, model)
			}
			if model == g.found.Default {
				parts = append(parts, "default")
			}
			if d := g.found.Details[model]; d != "" {
				parts = append(parts, d)
			}
			items = append(items, ddItem{label: label, detail: strings.Join(parts, "  ·  "), value: modelValue(g.id, model), group: g.id})
		}
		if g.found.Manual || len(g.found.Models) == 0 {
			others = append(others, ddItem{label: "Other " + g.name + " model…", detail: "type a model id", value: g.id, group: g.id, kind: itemOther})
		}
	}
	items = append(items, others...)
	if len(signIn) > 0 {
		items = append(items, ddItem{label: "Not signed in", group: "signin", kind: itemHeader})
		items = append(items, signIn...)
	}
	if len(items) == 0 {
		items = append(items, ddItem{label: "No agents are ready. Run setup from Settings to install one.", kind: itemNote})
	}
	return dropdown{items: items}, hidden
}

const loginPrefix = "login\x00"

func loginValue(argv []string) string { return loginPrefix + strings.Join(argv, "\x00") }

type loginDoneMsg struct{ err error }

// signIn runs an agent's login command in the terminal, then reloads models.
func (m Model) signIn(value string) (tea.Model, tea.Cmd) {
	argv := strings.Split(strings.TrimPrefix(value, loginPrefix), "\x00")
	cmd := exec.Command(argv[0], argv[1:]...)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return loginDoneMsg{err: err} })
}

func (m Model) onLoginDone(msg loginDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = "Sign-in did not finish: " + msg.err.Error()
	}
	m.form.loadingModels = true
	m.form.provider, m.form.model, m.form.modelLabel = "", "", ""
	m.notice = "Loading models…"
	return m, m.loadCatalog()
}

func branchValue(existing bool, name string) string {
	if existing {
		return "existing\x00" + name
	}
	return "new\x00" + name
}

// buildBranches offers a new branch from any branch, or working directly on a
// branch other than the default one.
func buildBranches(branches []gitx.Branch) dropdown {
	items := []ddItem{{label: "Start a new branch from", group: "new", kind: itemHeader}}
	var direct []ddItem
	ordered := append([]gitx.Branch(nil), branches...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].IsDefault && !ordered[j].IsDefault })
	for _, b := range ordered {
		detail := ""
		if b.IsDefault {
			detail = "default  ·  recommended"
		}
		items = append(items, ddItem{label: b.Name, detail: detail, value: branchValue(false, b.Name), group: "new"})
		if b.IsDefault {
			continue
		}
		detail = "commits go straight to it"
		if b.CheckedOut != "" {
			detail = "checked out at " + displayPath(b.CheckedOut)
		}
		direct = append(direct, ddItem{label: b.Name, detail: detail, value: branchValue(true, b.Name), group: "existing"})
	}
	if len(direct) > 0 {
		items = append(items, ddItem{label: "Work directly on", group: "existing", kind: itemHeader})
		items = append(items, direct...)
	}
	return dropdown{items: items}
}

func (m *Model) chooseBranch(value string) {
	f := &m.form
	mode, name, _ := strings.Cut(value, "\x00")
	for _, b := range f.branches {
		if b.Name == name {
			f.branch = b
			f.useExist = mode == "existing"
			delete(f.errs, fieldBranch)
			return
		}
	}
}

func (m Model) updateCreate(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.form
	if f.submitting {
		return m, nil
	}
	if f.step == stepRepo {
		if f.repoOther {
			return m.updateTypedRepo(msg)
		}
		return m.updateList(msg)
	}
	if f.picking {
		return m.updateList(msg)
	}
	if f.modelOther != "" {
		return m.updateTypedModel(msg)
	}
	key := msg.String()
	switch key {
	case "tab", "down":
		m.focusField(1)
		return m, m.focusCmd()
	case "shift+tab", "up":
		m.focusField(-1)
		return m, m.focusCmd()
	case "esc":
		return m.backToRepos()
	}
	if f.focus == fieldName {
		if key == "enter" {
			return m.submitForm()
		}
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(msg)
		delete(f.errs, fieldName)
		return m, cmd
	}
	switch m.keys.Match(msg, "back", "up", "down", "open") {
	case "back":
		return m.backToRepos()
	case "up":
		m.focusField(-1)
		return m, m.focusCmd()
	case "down":
		m.focusField(1)
		return m, m.focusCmd()
	case "open":
		return m.activateField()
	}
	if key == " " {
		return m.activateField()
	}
	return m, nil
}

func (m Model) backToRepos() (tea.Model, tea.Cmd) {
	m.form.step = stepRepo
	m.form.picking = false
	m.name.Blur()
	m.form.repoDD.close()
	m.form.repoDD.open = true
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
		m.name.Focus()
		return m, textinput.Blink
	case fieldRepo:
		return m.backToRepos()
	case fieldBranch:
		if f.loadingBranches || len(f.branches) == 0 {
			return m, nil
		}
	case fieldModel:
		if f.loadingModels {
			return m, nil
		}
	}
	if dd := f.list(); dd == nil {
		f.picking = true
		dd = f.list()
		dd.filter = ""
		dd.clampCursor()
	}
	return m, nil
}

// updateList drives whichever list fills the screen: the repository step or
// an open model or branch list.
func (m Model) updateList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.form
	dd := f.list()
	if dd == nil {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		if dd.filter != "" {
			dd.setFilter("")
			return m, nil
		}
		if f.step == stepRepo {
			m.pop()
			return m, m.loadDash()
		}
		f.picking = false
		return m, nil
	case "up", "shift+tab", "ctrl+p":
		dd.move(-1)
		return m, nil
	case "down", "tab", "ctrl+n":
		dd.move(1)
		return m, nil
	case "pgup":
		for i := 0; i < 10; i++ {
			dd.move(-1)
		}
		return m, nil
	case "pgdown":
		for i := 0; i < 10; i++ {
			dd.move(1)
		}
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
	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		dd.setFilter(dd.filter + string(msg.Runes))
	}
	return m, nil
}

func (m Model) pickOption() (tea.Model, tea.Cmd) {
	f := &m.form
	dd := f.list()
	if dd == nil {
		return m, nil
	}
	item, ok := dd.current()
	if !ok {
		return m, nil
	}
	if f.step == stepRepo {
		delete(f.errs, fieldRepo)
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
	}
	f.picking = false
	dd.filter = ""
	delete(f.errs, f.focus)
	switch f.focus {
	case fieldBranch:
		m.chooseBranch(item.value)
	case fieldModel:
		if strings.HasPrefix(item.value, loginPrefix) {
			return m.signIn(item.value)
		}
		if item.kind == itemOther {
			f.modelOther = item.value
			m.model.SetValue("")
			m.model.Focus()
			return m, textinput.Blink
		}
		f.provider, f.model = splitModelValue(item.value)
		f.modelLabel = item.label
	}
	return m, nil
}

func (m Model) useRepo(path string) (tea.Model, tea.Cmd) {
	f := &m.form
	f.repoPath = ""
	f.branch = gitx.Branch{}
	f.branches = nil
	f.loadingBranches = true
	f.step = stepDetails
	f.focus = fieldName
	m.repo.SetValue(path)
	m.name.Focus()
	return m, tea.Batch(loadBranches(path), textinput.Blink)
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
		f.repoName = gitx.SanitizeName(lastPathPart(path))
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
			f.errs[fieldModel] = "Type a model id, or press Esc to cancel."
			return m, nil
		}
		f.provider, f.model, f.modelLabel = f.modelOther, value, value
		f.modelOther = ""
		m.model.Blur()
		delete(f.errs, fieldModel)
		return m, nil
	}
	var cmd tea.Cmd
	m.model, cmd = m.model.Update(msg)
	return m, cmd
}

func (m Model) clickField(index int) (tea.Model, tea.Cmd) {
	f := &m.form
	if f.step != stepDetails {
		return m, nil
	}
	f.picking = false
	f.modelOther = ""
	f.focus = fieldID(index)
	if f.focus == fieldName {
		m.name.Focus()
		return m, textinput.Blink
	}
	m.name.Blur()
	return m.activateField()
}

func (m Model) clickOption(pos int) (tea.Model, tea.Cmd) {
	dd := m.form.list()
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
	case f.repoPath == "" && !f.loadingBranches:
		f.errs[fieldRepo] = "Choose a repository."
		return m.backToRepos()
	case f.loadingBranches || f.loadingModels:
		m.notice = "Still loading. Try again in a moment."
		return m, nil
	case name == "":
		f.errs[fieldName] = "Describe the work in a few words. It names the session and its branch."
		f.focus = fieldName
		m.name.Focus()
		return m, textinput.Blink
	case f.model == "":
		f.errs[fieldModel] = "Choose a model."
		f.focus = fieldModel
		m.name.Blur()
	case f.branch.Name == "":
		f.errs[fieldBranch] = "Choose a branch."
		f.focus = fieldBranch
		m.name.Blur()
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

const labelWidth = 13

func (m Model) writeCreate(c *canvas) {
	f := m.form
	width := min(m.bodyWidth(), 96)
	m.writeSteps(c)
	c.writeln("")
	switch {
	case f.step == stepRepo:
		m.writeRepoStep(c, width)
	case f.picking && f.focus == fieldModel:
		c.writeln(titleStyle.Render("Choose a model"))
		c.writeln(dimStyle.Render("Models from the agents you have installed and signed in to."))
		c.writeln("")
		m.writeList(c, f.modelDD, modelValue(f.provider, f.model), width)
		m.writeHidden(c)
	case f.picking && f.focus == fieldBranch:
		c.writeln(titleStyle.Render("Choose where the work goes"))
		c.writeln(dimStyle.Render("A new branch keeps your branches untouched until you merge."))
		c.writeln("")
		m.writeList(c, f.branchDD, branchValue(f.useExist, f.branch.Name), width)
	default:
		m.writeDetailsStep(c, width)
	}
}

func (m Model) writeSteps(c *canvas) {
	repo := accentStyle.Bold(true).Render("1  Repository")
	details := faintStyle.Render("2  Details")
	if m.form.step == stepDetails {
		repo = okStyle.Render("✓") + dimStyle.Render(" Repository")
		details = accentStyle.Bold(true).Render("2  Details")
	}
	c.writeln(repo + faintStyle.Render("  ───  ") + details)
}

func (m Model) writeRepoStep(c *canvas, width int) {
	f := m.form
	c.writeln(titleStyle.Render("Which repository should the agent work in?"))
	c.writeln(dimStyle.Render("The agent gets its own copy of it, so your checkout is never touched."))
	c.writeln("")
	if f.repoOther {
		m.repo.Width = max(20, width-4)
		c.writeln(focusPanel.Width(width - 2).Render(m.repo.View()))
		if msg := f.errs[fieldRepo]; msg != "" {
			c.writeln(errStyle.Render(msg))
		} else {
			c.writeln(faintStyle.Render("Tab completes folder names. Enter uses this folder. Esc goes back to the list."))
		}
		return
	}
	if msg := f.errs[fieldRepo]; msg != "" {
		c.writeln(errStyle.Render(msg))
		c.writeln("")
	}
	if f.loadingRepos {
		c.writeln(dimStyle.Render("Looking for repositories in " + displayPath(m.settings.ReposDir) + "…"))
		return
	}
	m.writeList(c, f.repoDD, "", width)
}

// writeList renders a search line and a scrolling list with group headings.
func (m Model) writeList(c *canvas, dd dropdown, current string, width int) {
	search := faintStyle.Render("Type to search")
	if dd.filter != "" {
		search = dd.filter + accentStyle.Render("▏")
	}
	c.writeln(dimStyle.Render("Search  ") + search)
	c.writeln("")
	vis := dd.visible()
	if len(vis) == 0 {
		c.writeln(dimStyle.Render("Nothing matches. Backspace edits the search, Esc clears it."))
		return
	}
	maxRows := max(3, bodyHeight(m.height)-len(c.lines)-2)
	start, end := window(len(vis), dd.cursor, maxRows)
	if start > 0 {
		c.writeln(faintStyle.Render("  ↑ more"))
	}
	labelW := min(28, max(14, width/3))
	for pos := start; pos < end; pos++ {
		item := dd.items[vis[pos]]
		switch item.kind {
		case itemHeader:
			text := colHeader.Render(strings.ToUpper(item.label))
			if item.detail != "" {
				text += "  " + faintStyle.Render(item.detail)
			}
			if pos > start {
				c.writeln("")
			}
			c.writeln(fit(text, width))
			continue
		case itemNote:
			c.writeln(dimStyle.Render(item.label))
			continue
		}
		label := item.label
		if item.kind == itemOther {
			label = accentStyle.Render(label)
		}
		mark := "  "
		if current != "" && item.value == current {
			mark = okStyle.Render("✓ ")
		}
		text := mark + pad(label, labelW) + "  " + dimStyle.Render(item.detail)
		c.hit("option", pos)
		c.writeln(row(fit(text, width-2), pos == dd.cursor, width))
	}
	if end < len(vis) {
		c.writeln(faintStyle.Render("  ↓ more"))
	}
}

// writeHidden lists agents left out of the list that have no sign-in entry.
func (m Model) writeHidden(c *canvas) {
	var reasons []string
	for _, r := range m.form.hidden {
		if !strings.HasSuffix(r, "is not signed in") {
			reasons = append(reasons, r)
		}
	}
	if len(reasons) == 0 {
		return
	}
	c.writeln("")
	c.writeln(faintStyle.Render("Not shown: " + strings.Join(reasons, ", ") + "."))
}

func (m Model) writeDetailsStep(c *canvas, width int) {
	f := m.form
	c.writeln(titleStyle.Render("What should the agent work on?"))
	box := panelStyle
	if f.focus == fieldName {
		box = focusPanel
	}
	m.name.Width = max(10, width-6)
	c.hitLines("field", int(fieldName), 3)
	c.writeln(box.Width(width - 2).Render(m.name.View()))
	if msg := f.errs[fieldName]; msg != "" {
		c.writeln(errStyle.Render(msg))
	} else {
		c.writeln(faintStyle.Render(m.nameHint()))
	}
	c.writeln("")
	for _, id := range []fieldID{fieldModel, fieldBranch, fieldRepo} {
		m.writeRow(c, id, width)
	}
	c.writeln("")
	style := buttonStyle
	if f.focus == fieldSubmit {
		style = buttonFocus
	}
	label := "Start session"
	if f.submitting {
		label = "Starting…"
	}
	c.hitLines("field", int(fieldSubmit), 3)
	c.writeln(style.Render(label))
	c.writeln(faintStyle.Render("Enter in the box above starts the session. ↑ ↓ move to the settings to change them."))
}

func (m Model) nameHint() string {
	f := m.form
	switch {
	case f.branch.Name == "":
		return "Names the session and its branch."
	case f.useExist:
		return "Names the session. Commits go straight to " + f.branch.Name + "."
	}
	name := strings.TrimSpace(m.name.Value())
	if name == "" {
		return "Names the session and its branch, which starts from " + f.branch.Name + "."
	}
	return "Creates branch " + session.BranchName(name, "0000") + " from " + f.branch.Name + "."
}

func (m Model) writeRow(c *canvas, id fieldID, width int) {
	f := m.form
	focused := f.focus == id
	marker := "  "
	label := dimStyle.Render(pad(fieldLabels[id], labelWidth))
	if focused {
		marker = accentStyle.Render("▌ ")
		label = accentStyle.Bold(true).Render(pad(fieldLabels[id], labelWidth))
	}
	value := m.rowValue(id)
	if id == fieldModel && f.modelOther != "" {
		m.model.Width = max(10, width-labelWidth-8)
		value = m.model.View()
	}
	action := ""
	if focused && !(id == fieldModel && f.modelOther != "") {
		action = faintStyle.Render("  enter to change")
	}
	c.hit("field", int(id))
	c.writeln(marker + label + fit(value, width-labelWidth-2-ansi.StringWidth(action)) + action)
	indentText := strings.Repeat(" ", labelWidth+2)
	if msg := f.errs[id]; msg != "" {
		c.writeln(indentText + errStyle.Render(msg))
	} else if id == fieldModel && f.modelOther != "" {
		c.writeln(indentText + faintStyle.Render("Type the exact model id. Enter saves it. Esc cancels."))
	} else if id == fieldModel && len(f.hidden) > 0 {
		c.writeln(indentText + faintStyle.Render("Not shown: "+strings.Join(f.hidden, ", ")+". Open the list to sign in."))
	}
}

func (m Model) rowValue(id fieldID) string {
	f := m.form
	switch id {
	case fieldModel:
		if f.model == "" {
			if f.loadingModels {
				return faintStyle.Render("finding models…")
			}
			return warnStyle.Render("No agents are ready. Run setup from Settings.")
		}
		label := f.modelLabel
		if label == "" {
			label = f.model
		}
		return label + faintStyle.Render("  ·  "+m.providerName(f.provider))
	case fieldBranch:
		switch {
		case f.loadingBranches:
			return faintStyle.Render("loading branches…")
		case f.branch.Name == "":
			return faintStyle.Render("no branches found")
		case f.useExist:
			return "Directly on " + f.branch.Name
		}
		return "New branch from " + f.branch.Name
	case fieldRepo:
		name := f.repoName
		if name == "" {
			name = gitx.SanitizeName(lastPathPart(m.repo.Value()))
		}
		path := f.repoPath
		if path == "" {
			path = m.repo.Value()
		}
		return name + faintStyle.Render("  "+displayPath(path))
	}
	return ""
}

func lastPathPart(path string) string {
	path = strings.TrimRight(path, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

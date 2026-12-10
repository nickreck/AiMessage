package main

import (
	"context"
	"fmt"
	"os"

	"github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/doctor"
	"github.com/nickreck/agentctl/internal/githubx"
	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/provider/claude"
	"github.com/nickreck/agentctl/internal/provider/cursoragent"
	"github.com/nickreck/agentctl/internal/provider/grok"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/supervisor"
	"github.com/nickreck/agentctl/internal/theme"
	"github.com/nickreck/agentctl/internal/tui"
	"github.com/nickreck/agentctl/internal/usage"
)

var version = "0.4.1"

func main() {
	forceSetup := false
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-v":
			fmt.Printf("agentctl %s\n", version)
			return
		case "doctor":
			fmt.Print(doctor.Format(doctor.Inspect(context.Background())))
			return
		case "setup":
			forceSetup = true
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q\n\nagentctl starts the terminal UI.\nagentctl setup\nagentctl version\nagentctl doctor\n", os.Args[1])
			os.Exit(2)
		}
	}
	paths, err := config.Load()
	if err != nil {
		fatal(err)
	}
	settings, err := config.LoadSettings(paths)
	if err != nil {
		fatal(err)
	}
	st, err := store.Open(paths.DB)
	if err != nil {
		fatal(err)
	}
	defer st.Close()
	prices, err := usage.Load(paths.Pricing)
	if err != nil {
		fatal(err)
	}
	svc := &session.Service{
		Store:      st,
		Providers:  provider.NewRegistry(cursoragent.Provider{}, grok.Provider{}, claude.Provider{}),
		Supervisor: supervisor.Tmux{Theme: theme.Detect()},
		GitHub:     githubx.New(),
		Prices:     prices,
	}
	svc.Paths.Worktrees = paths.Worktrees
	svc.Paths.Sessions = paths.Sessions
	if err := svc.Reconcile(context.Background()); err != nil {
		fatal(err)
	}
	program := tea.NewProgram(tui.New(svc, paths, settings, forceSetup), tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := program.Run(); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

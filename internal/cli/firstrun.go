package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nickreck/agentctl/internal/paths"
	"github.com/nickreck/agentctl/internal/store"

	"golang.org/x/term"
)

// firstRun offers setup the first time agentctl is used in a terminal:
// it installs missing agents, signs in and wires memory. Declining is
// remembered, so the question is asked once. Commands that run inside an
// agent, serve the daemon or only print text never ask. Opening the app is
// left to the app's own welcome sheet.
func firstRun(args []string) {
	if len(args) == 0 || os.Getenv("AGENTCTL_SESSION") != "" {
		return
	}
	switch args[0] {
	case "setup", "daemon", "mcp", "hook", "api-schema", "version", "--version", "-V", "help", "--help", "-h", "app":
		return
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	if paths.Ensure() != nil {
		return
	}
	declined := filepath.Join(paths.Home(), "setup-declined")
	if _, err := os.Stat(declined); err == nil {
		return
	}
	st, err := store.Open(paths.DB())
	if err != nil {
		return
	}
	cfg, err := st.LoadConfig()
	_ = st.Close()
	if err != nil || cfg.SetupComplete {
		return
	}
	fmt.Print("agentctl has not been set up yet. Set it up now? It installs the agents you pick if they are missing, signs you in and wires memory. [Y/n] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		setupCmd(nil)
	default:
		_ = os.WriteFile(declined, nil, 0o600)
		fmt.Println("Skipped. Run agentctl setup whenever you want it.")
	}
}

package cli

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/work"
)

// workChatCmd is `work chat WORK [--json]`: the owner's conversation with the planner.
func workChatCmd(base string, args []string) error {
	for _, a := range args {
		if a != "--json" {
			return usageErr("work chat WORK [--json]")
		}
	}
	var view work.ChatView
	if err := client.Do(http.MethodGet, base+"/chat", nil, &view); err != nil {
		return err
	}
	if hasFlag(args, "--json") {
		return dumpJSON(view)
	}
	printChat(view)
	return nil
}

func printChat(view work.ChatView) {
	if len(view.Messages) == 0 {
		fmt.Println("No conversation yet. Write to the planner with: aimessage work message WORK TEXT")
		return
	}
	for _, m := range view.Messages {
		who := "you"
		if m.From == work.ChatFromPlanner {
			who = "planner"
		}
		tag := ""
		switch {
		case m.Kind == work.ChatQuestion && m.Open:
			tag = fmt.Sprintf(" (question #%d, open)", m.QuestionID)
		case m.Kind == work.ChatQuestion:
			tag = fmt.Sprintf(" (question #%d)", m.QuestionID)
		case m.Kind == work.ChatUpdate:
			tag = " (update)"
		}
		text := m.Text
		if m.Kind == work.ChatUpdate && m.Title != "" {
			text = m.Title + "\n" + m.Text
		}
		fmt.Printf("#%-5d %s  %s%s\n", m.ID, m.At.Local().Format("Jan 02 15:04"), who, tag)
		for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
			fmt.Println("        " + line)
		}
	}
	if view.Unread > 0 {
		fmt.Printf("\n%d unread from the planner.\n", view.Unread)
	}
}

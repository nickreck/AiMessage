package work

import (
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/factory"
)

// The owner's written rubrics (factory.Rubrics.Library) in prompts. A work item with none gets
// empty text everywhere, so its prompts are what they were before the library existed.

func checkNames(d factory.RubricDoc) string {
	var names []string
	for _, c := range d.Checks {
		names = append(names, c.Name)
	}
	return strings.Join(names, ", ")
}

// libraryBlock lists the rubrics with their full markdown and the names of their checks.
func libraryBlock(lib []factory.RubricDoc) string {
	var b strings.Builder
	for _, d := range lib {
		fmt.Fprintf(&b, "## %s\n", d.Name)
		if md := strings.TrimSpace(d.Markdown); md != "" {
			b.WriteString(md + "\n")
		}
		if len(d.Checks) > 0 {
			fmt.Fprintf(&b, "Checks the daemon runs (Python, exit code 0 passes): %s\n", checkNames(d))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// libraryPlannerText is the planner's section on the owner's rubrics, or "".
func libraryPlannerText(r factory.Rubrics) string {
	if len(r.Library) == 0 {
		return ""
	}
	return "# The owner's rubrics\n\nThe owner wrote these rubrics for this project. Every piece is held to them: builders are told them, a reviewer must judge each written rubric, and the daemon runs each check on the branch when a builder reports done (a failed check always asks for changes). Plan so the pieces can meet them, and add their requirements to a piece's acceptance criteria where they matter.\n\n" + libraryBlock(r.Library) + "\n"
}

// routingGuideText is the planner's section on the owner's routing guide, or "".
func routingGuideText(r factory.Rubrics) string {
	if strings.TrimSpace(r.Routing) == "" {
		return ""
	}
	return "\n# The owner's routing guide\n\nThe owner wrote this guide for choosing the builder model of a piece. Follow it when you set each piece's \"model\" field; it does not change grades, and code still ignores a model that is unavailable, over budget or more than one tier from the grade.\n\n" + strings.TrimSpace(r.Routing) + "\n\n"
}

// libraryBuilderText is the builder's section on the owner's rubrics, or "".
func libraryBuilderText(r factory.Rubrics) string {
	if len(r.Library) == 0 {
		return ""
	}
	return "# The owner's rubrics\n\nYour piece is held to these. A reviewer judges each written rubric. Each check listed runs by itself on your branch after you call report_done; if one fails you are sent back with its output, so run what you can yourself first.\n\n" + libraryBlock(r.Library) + "\n"
}

// libraryReviewerText is the reviewer's copy of the written rubrics, or "".
func libraryReviewerText(lib []factory.RubricDoc) string {
	var b strings.Builder
	for _, d := range lib {
		if strings.TrimSpace(d.Markdown) == "" {
			continue
		}
		fmt.Fprintf(&b, "## %s (item %s)\n%s\n\n", d.Name, factory.LibraryItemID(d.ID), strings.TrimSpace(d.Markdown))
	}
	if b.Len() == 0 {
		return ""
	}
	return "\nThe owner's written rubrics. Judge the change against each one and answer its item (pass only when the whole rubric is met; say in the evidence what you checked):\n\n" + b.String()
}

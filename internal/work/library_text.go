package work

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nickreck/guild/internal/factory"
)

// The owner's rubric files (factory.Rubrics: Library, ReviewScripts, Estimating, Guides) in
// prompts. A work item with none gets empty text everywhere, so its prompts are what they were
// before the library existed, and a work item recorded before rubrics were files per use (Library
// with Checks, a Routing string) gets exactly the text it always had.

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

// reviewScriptNames are the check names of the code-review scripts, as "review/a, review/b".
func reviewScriptNames(r factory.Rubrics) string {
	var names []string
	for _, c := range r.ReviewScripts {
		names = append(names, factory.ReviewCheckName(c.Name))
	}
	return strings.Join(names, ", ")
}

// reviewScriptsBlock is the line naming the code-review scripts, or "".
func reviewScriptsBlock(r factory.Rubrics) string {
	if len(r.ReviewScripts) == 0 {
		return ""
	}
	return "Checks the daemon runs on every branch (Python, exit code 0 passes): " + reviewScriptNames(r) + "\n\n"
}

// hasReviewRubrics reports whether the work item has code-review markdown or scripts.
func hasReviewRubrics(r factory.Rubrics) bool {
	return len(r.Library) > 0 || len(r.ReviewScripts) > 0
}

// libraryPlannerText is the planner's section on the owner's rubrics, or "".
func libraryPlannerText(r factory.Rubrics) string {
	if !hasReviewRubrics(r) {
		return ""
	}
	return "# The owner's rubrics\n\nThe owner wrote these rubrics for this project. Every piece is held to them: builders are told them, a reviewer must judge each written rubric, and the daemon runs each check on the branch when a builder reports done (a failed check always asks for changes). Plan so the pieces can meet them, and add their requirements to a piece's acceptance criteria where they matter.\n\n" + libraryBlock(r.Library) + reviewScriptsBlock(r) + "\n"
}

// docsBlock lists markdown documents under their names.
func docsBlock(docs []factory.RubricDoc) string {
	var b strings.Builder
	for _, d := range docs {
		fmt.Fprintf(&b, "## %s\n%s\n\n", d.Name, strings.TrimSpace(d.Markdown))
	}
	return b.String()
}

// estimatingText is the planner's section on the owner's estimating guidance, or "". It follows
// the grading rules.
func estimatingText(r factory.Rubrics) string {
	if len(r.Estimating) == 0 {
		return ""
	}
	return "\n\n# The owner's estimating guidance\n\nThe owner wrote this guidance for answering the grading facts of each piece. Use it when you answer them; code still computes the grade, the cost and the time from your answers.\n\n" + docsBlock(r.Estimating)
}

// routingGuideText is the planner's section on the owner's routing guides, or "". A work item
// recorded before rubrics were files per use has at most the one guide of its Routing string, and
// gets the text it always had.
func routingGuideText(r factory.Rubrics) string {
	if len(r.Guides) == 0 {
		if strings.TrimSpace(r.Routing) == "" {
			return ""
		}
		return "\n# The owner's routing guide\n\nThe owner wrote this guide for choosing the builder model of a piece. Follow it when you set each piece's \"model\" field; it does not change grades. Your choice stands: a model that is unavailable or over budget leaves the piece waiting for the owner, so choose one that can run.\n\n" + strings.TrimSpace(r.Routing) + "\n\n"
	}
	guides := r.Guides
	if strings.TrimSpace(r.Routing) != "" {
		guides = append(slices.Clone(guides), factory.RubricDoc{Name: "Routing guide", Markdown: r.Routing})
	}
	return "\n# The owner's routing guides\n\nThe owner wrote these guides for choosing the models of a piece. Follow them when you set each piece's \"model\" (its builder) and \"reviewer_model\" (its reviewer) fields. They do not change grades. Your choice stands: a model that is unavailable or over budget leaves the piece waiting for the owner, so choose one that can run.\n\n" + docsBlock(guides)
}

// libraryBuilderText is the builder's section on the owner's rubrics, or "".
func libraryBuilderText(r factory.Rubrics) string {
	if !hasReviewRubrics(r) {
		return ""
	}
	return "# The owner's rubrics\n\nYour piece is held to these. A reviewer judges each written rubric. Each check listed runs by itself on your branch after you call report_done; if one fails you are sent back with its output, so run what you can yourself first.\n\n" + libraryBlock(r.Library) + reviewScriptsBlock(r) + "\n"
}

// reviewScriptsReviewerText is the reviewer's note on the code-review scripts, or "".
func reviewScriptsReviewerText(r factory.Rubrics) string {
	if len(r.ReviewScripts) == 0 {
		return ""
	}
	return "\n\n# The owner's checks\n\nBefore each review the daemon runs the owner's checks on the branch: " + reviewScriptNames(r) + ". Their results come with the review request; they are final, and a failed check already asks for changes."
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

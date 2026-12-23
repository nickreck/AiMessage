package guard

import (
	"fmt"
	"strings"
)

// gitReadOnly are the git subcommands that only read, with any arguments except the ones
// gitCommon refuses.
var gitReadOnly = map[string]bool{
	"log": true, "diff": true, "show": true, "status": true, "blame": true, "rev-parse": true, "rev-list": true,
	"ls-files": true, "ls-tree": true, "cat-file": true, "describe": true, "shortlog": true, "grep": true,
	"merge-base": true, "name-rev": true, "for-each-ref": true, "show-ref": true, "diff-tree": true,
	"diff-index": true, "diff-files": true, "count-objects": true, "version": true, "whatchanged": true,
	"check-ignore": true, "var": true, "show-branch": true, "cherry": true, "range-diff": true,
	"ls-remote": true, "verify-commit": true, "verify-tag": true, "help": true, "annotate": true, "archive": true,
}

// gitCheck judges `git ARGS`.
func gitCheck(args []string) string {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		switch a := args[i]; {
		case a == "-C" && i+1 < len(args):
			i += 2
		case a == "--no-pager" || a == "--no-optional-locks" || a == "-P" || a == "--no-replace-objects" || a == "--literal-pathspecs":
			i++
		case a == "--version" || a == "-h" || a == "--help":
			return ""
		default:
			return fmt.Sprintf("git %s changes how git runs (-c and --git-dir could run programs or point at other repositories)", a)
		}
	}
	if i >= len(args) {
		return ""
	}
	sub, rest := args[i], args[i+1:]
	if reason := gitCommon(sub, rest); reason != "" {
		return reason
	}
	if gitReadOnly[sub] {
		return ""
	}
	switch sub {
	case "branch":
		return gitBranch(rest)
	case "tag":
		return gitTag(rest)
	case "stash":
		if len(rest) > 0 && (rest[0] == "list" || rest[0] == "show") {
			return ""
		}
	case "remote":
		if len(rest) == 0 || rest[0] == "-v" || rest[0] == "show" || rest[0] == "get-url" {
			return ""
		}
	case "config":
		if hasFlag(rest, "--get", "--get-all", "--get-regexp", "--list", "--show-origin") || hasShort(rest, "l") {
			if !hasFlag(rest, "--add", "--unset", "--unset-all", "--replace-all", "--edit", "--set") && !hasShort(rest, "e") {
				return ""
			}
		}
	case "worktree":
		if len(rest) > 0 && rest[0] == "list" {
			return ""
		}
	case "reflog":
		if len(rest) == 0 || rest[0] == "show" || strings.HasPrefix(rest[0], "-") {
			return ""
		}
	case "submodule":
		if len(rest) > 0 && (rest[0] == "status" || rest[0] == "summary") {
			return ""
		}
	case "notes":
		if len(rest) > 0 && (rest[0] == "list" || rest[0] == "show") {
			return ""
		}
	}
	return fmt.Sprintf("git %s can change the repository or its history; a read-only session may only read it", sub)
}

// gitProgramOptions write a file or name a program for git to run (a pager, a diff driver, or the
// other side of a transport, even for a local path), whatever the subcommand.
var gitProgramOptions = []string{"output", "open-files-in-pager", "ext-diff", "upload-pack", "receive-pack", "exec"}

// gitSubcommandOptions are the options that do the same for one subcommand: short letters, found in
// any cluster, and long names, found in any abbreviation.
var gitSubcommandOptions = map[string]struct {
	short string
	long  []string
}{
	"grep":      {short: "O"},
	"archive":   {short: "o", long: []string{"remote"}},
	"ls-remote": {short: "u"},
	"help":      {short: "w", long: []string{"web"}},
}

// gitCommon refuses the options that make an otherwise read-only subcommand write, reach another
// repository or run a program.
func gitCommon(sub string, rest []string) string {
	own := gitSubcommandOptions[sub]
	for _, a := range rest {
		if a == "--" {
			break
		}
		if abbreviates(a, gitProgramOptions...) || abbreviates(a, own.long...) || (isShort(a) && strings.ContainsAny(a[1:], own.short)) {
			return fmt.Sprintf("git %s %s writes a file, reaches another repository or runs a program", sub, a)
		}
	}
	return ""
}

func gitBranch(rest []string) string {
	valueFlags := []string{"--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--sort", "--format", "--abbrev"}
	afterValue := false
	for _, a := range rest {
		if strings.HasPrefix(a, "-") {
			switch a {
			case "-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "--copy", "-f", "--force", "-u",
				"--set-upstream-to", "--unset-upstream", "--edit-description", "-t", "--track", "--create-reflog":
				return "git branch would create, delete or rename a branch"
			}
			if strings.HasPrefix(a, "--set-upstream-to") || strings.HasPrefix(a, "--track") {
				return "git branch would change a branch"
			}
			afterValue = contains(valueFlags, a)
			continue
		}
		if afterValue {
			afterValue = false
			continue
		}
		if !hasFlag(rest, "--list") && !hasShort(rest, "l") {
			return "git branch NAME would create a branch; use git branch --list"
		}
	}
	return ""
}

func gitTag(rest []string) string {
	listing := hasFlag(rest, "--list", "--contains", "--no-contains", "--points-at", "--merged", "--no-merged", "--sort") || hasShort(rest, "ln")
	if len(rest) == 0 {
		return ""
	}
	for _, a := range rest {
		switch a {
		case "-a", "-s", "-u", "-f", "-d", "-m", "-F", "--delete", "--annotate", "--sign", "--force", "--message", "--file":
			return "git tag would create or delete a tag"
		}
	}
	if !listing && positionals(rest) > 0 {
		return "git tag NAME would create a tag; use git tag --list"
	}
	return ""
}

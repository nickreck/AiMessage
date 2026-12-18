// Command dummytodo is a tiny todo list CLI used as an example app.
//
// Exit codes: 0 success, 1 a todo was not found, 2 usage error.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"dummytodo/todo"
)

const (
	exitOK      = 0
	exitMissing = 1
	exitUsage   = 2
)

const usage = `usage: dummytodo <command> [args]

commands:
  add <title...>  add a todo
  list            list todos
  done <id>       mark a todo done
  rm <id>         remove a todo

Todos are kept in memory only, so each run starts with an empty list.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command against a fresh, empty store.
func run(args []string, stdout, stderr io.Writer) int {
	return execute(todo.New(), args, stdout, stderr)
}

// execute runs one command against s. It is separate from run so tests can
// seed a store and run several commands against the same list.
func execute(s *todo.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "add":
		return cmdAdd(s, rest, stdout, stderr)
	case "list":
		return cmdList(s, rest, stdout, stderr)
	case "done":
		return cmdDone(s, rest, stdout, stderr)
	case "rm":
		return cmdRemove(s, rest, stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", cmd)
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
}

func cmdAdd(s *todo.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "add: missing title")
		return exitUsage
	}
	it, err := s.Add(strings.Join(args, " "))
	if errors.Is(err, todo.ErrEmptyTitle) {
		fmt.Fprintln(stderr, "add: title must not be blank")
		return exitUsage
	}
	if err != nil {
		fmt.Fprintf(stderr, "add: %v\n", err)
		return exitMissing
	}
	fmt.Fprintf(stdout, "added %d: %s\n", it.ID, it.Title)
	return exitOK
}

func cmdList(s *todo.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "list: takes no arguments")
		return exitUsage
	}
	items := s.List()
	if len(items) == 0 {
		fmt.Fprintln(stdout, "no todos")
		return exitOK
	}
	for _, it := range items {
		mark := " "
		if it.Done {
			mark = "x"
		}
		fmt.Fprintf(stdout, "%d [%s] %s\n", it.ID, mark, it.Title)
	}
	return exitOK
}

func cmdDone(s *todo.Store, args []string, stdout, stderr io.Writer) int {
	id, code := parseID("done", args, stderr)
	if code != exitOK {
		return code
	}
	it, err := s.Done(id)
	if errors.Is(err, todo.ErrNotFound) {
		fmt.Fprintf(stderr, "done: todo %d not found\n", id)
		return exitMissing
	}
	if err != nil {
		fmt.Fprintf(stderr, "done: %v\n", err)
		return exitMissing
	}
	fmt.Fprintf(stdout, "done %d: %s\n", it.ID, it.Title)
	return exitOK
}

func cmdRemove(s *todo.Store, args []string, stdout, stderr io.Writer) int {
	id, code := parseID("rm", args, stderr)
	if code != exitOK {
		return code
	}
	it, err := s.Remove(id)
	if errors.Is(err, todo.ErrNotFound) {
		fmt.Fprintf(stderr, "rm: todo %d not found\n", id)
		return exitMissing
	}
	if err != nil {
		fmt.Fprintf(stderr, "rm: %v\n", err)
		return exitMissing
	}
	fmt.Fprintf(stdout, "removed %d: %s\n", it.ID, it.Title)
	return exitOK
}

// parseID checks that args holds exactly one positive integer ID.
func parseID(cmd string, args []string, stderr io.Writer) (int, int) {
	if len(args) != 1 {
		fmt.Fprintf(stderr, "%s: want exactly one todo id\n", cmd)
		return 0, exitUsage
	}
	id, err := strconv.Atoi(args[0])
	if err != nil || id < 1 {
		fmt.Fprintf(stderr, "%s: invalid todo id %q\n", cmd, args[0])
		return 0, exitUsage
	}
	return id, exitOK
}

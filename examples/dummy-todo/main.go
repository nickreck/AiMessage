// Command dummy-todo is a throwaway todo CLI.
//
// Usage:
//
//	dummy-todo add <title...>
//	dummy-todo list
//	dummy-todo done <id>
//
// The list is held in memory only, so each run starts empty and `list` in a
// separate run shows nothing. That is intentional. See README.md for ideas on
// adding persistence.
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
	exitOK    = 0
	exitError = 1 // the command ran but failed, e.g. unknown ID
	exitUsage = 2 // bad arguments or unknown command
)

func main() {
	os.Exit(run(todo.New(), os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one CLI command against store and returns the process exit
// code. It takes its store and writers as arguments so tests can drive it
// without touching the process's real stdio or global state.
func run(store *todo.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return exitUsage
	}

	switch args[0] {
	case "add":
		return runAdd(store, args[1:], stdout, stderr)
	case "list":
		return runList(store, args[1:], stdout, stderr)
	case "done":
		return runDone(store, args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printUsage(stdout)
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printUsage(stderr)
		return exitUsage
	}
}

func runAdd(store *todo.Store, args []string, stdout, stderr io.Writer) int {
	title := strings.Join(args, " ")
	item, err := store.Add(title)
	if errors.Is(err, todo.ErrEmptyTitle) {
		fmt.Fprintln(stderr, "add: a title is required, e.g. dummy-todo add Buy milk")
		return exitUsage
	}
	if err != nil {
		fmt.Fprintf(stderr, "add: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "added %d: %s\n", item.ID, item.Title)
	return exitOK
}

func runList(store *todo.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "list: takes no arguments")
		return exitUsage
	}

	items := store.List()
	if len(items) == 0 {
		fmt.Fprintln(stdout, "no todos")
		return exitOK
	}
	for _, it := range items {
		mark := " "
		if it.Done {
			mark = "x"
		}
		fmt.Fprintf(stdout, "[%s] %d %s\n", mark, it.ID, it.Title)
	}
	return exitOK
}

func runDone(store *todo.Store, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "done: expected exactly one ID, e.g. dummy-todo done 1")
		return exitUsage
	}

	id, err := strconv.Atoi(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "done: invalid ID %q: must be a number\n", args[0])
		return exitUsage
	}

	item, err := store.Done(id)
	if errors.Is(err, todo.ErrNotFound) {
		fmt.Fprintf(stderr, "done: no todo with ID %d\n", id)
		return exitError
	}
	if err != nil {
		fmt.Fprintf(stderr, "done: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "done %d: %s\n", item.ID, item.Title)
	return exitOK
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `usage:
  dummy-todo add <title...>   add a todo
  dummy-todo list             list todos
  dummy-todo done <id>        mark a todo as done
  dummy-todo help             show this help

Note: the list is in memory only, so each run starts empty.
`)
}

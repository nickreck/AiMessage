// Command dummy-todo is a tiny sandbox CLI for trying AiMessage sessions and
// work items. It is not part of the AiMessage product.
//
// The list lives in memory only: each run starts empty, so "list" in a
// separate run shows nothing. That is intentional.
package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const usage = `usage: dummy-todo <command> [args]

commands:
  add <text>   add a todo
  list         print the todos
  done <n>     mark todo n (1-based) as done
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command against a fresh, empty list and returns the exit
// code. It takes its I/O as arguments so tests can drive it without a process.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var list List
	switch args[0] {
	case "add":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "add: missing text")
			return 2
		}
		if err := list.Add(strings.Join(args[1:], " ")); err != nil {
			fmt.Fprintln(stderr, "add:", err)
			return 1
		}
		fmt.Fprintln(stdout, "added")
		return 0
	case "list":
		for i, it := range list.Items() {
			fmt.Fprintln(stdout, Format(i+1, it))
		}
		return 0
	case "done":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "done: want one item number")
			return 2
		}
		n, err := strconv.Atoi(args[1])
		if err != nil {
			fmt.Fprintf(stderr, "done: %q is not a number\n", args[1])
			return 2
		}
		if err := list.Done(n); err != nil {
			fmt.Fprintln(stderr, "done:", err)
			return 1
		}
		fmt.Fprintln(stdout, "done")
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		fmt.Fprint(stderr, usage)
		return 2
	}
}

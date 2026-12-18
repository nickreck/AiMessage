package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// run executes one command against a fresh in-memory list. The list does not
// persist between invocations, so "list" after "add" shows nothing; this is
// intentional for a sandbox and is one of the things you can change.
func run(args []string, out *os.File) error {
	list := NewList()
	if len(args) == 0 {
		usage(out)
		return nil
	}
	switch args[0] {
	case "greet":
		name := ""
		if len(args) > 1 {
			name = strings.Join(args[1:], " ")
		}
		fmt.Fprintln(out, Greeting(name))
	case "add":
		if len(args) < 2 {
			return fmt.Errorf("usage: add <title>")
		}
		item, err := list.Add(strings.Join(args[1:], " "))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "added #%d: %s\n", item.ID, item.Title)
	case "complete":
		if len(args) < 2 {
			return fmt.Errorf("usage: complete <id>")
		}
		id, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("invalid id %q", args[1])
		}
		if err := list.Complete(id); err != nil {
			return err
		}
		fmt.Fprintf(out, "completed #%d\n", id)
	case "list":
		for _, it := range list.Items() {
			mark := " "
			if it.Done {
				mark = "x"
			}
			fmt.Fprintf(out, "[%s] %d %s\n", mark, it.ID, it.Title)
		}
	default:
		usage(out)
		return fmt.Errorf("unknown command %q", args[0])
	}
	return nil
}

func usage(out *os.File) {
	fmt.Fprintln(out, "usage: dummyproject <greet|add|complete|list> [args]")
}

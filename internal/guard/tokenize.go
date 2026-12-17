package guard

import (
	"errors"
	"strings"
)

// tokKind is the kind of a shell token.
type tokKind int

const (
	tokWord  tokKind = iota // a command word or argument, quotes removed
	tokSep                  // ; && || | |& & newline ( )
	tokRedir                // a redirection operator, with the fd number before it if any
)

type token struct {
	kind tokKind
	text string
	// dollar is set on a word that contains a $ expansion (unquoted or in double quotes).
	dollar bool
}

var errParse = errors.New("cannot parse the command")

// tokenize splits a shell command line into words, separators and redirections. It refuses
// (returns an error) whatever it cannot reason about: unterminated quotes, command and process
// substitution, a trailing backslash. The result is meant for classification, not execution.
func tokenize(s string) ([]token, error) {
	var (
		toks    []token
		cur     strings.Builder
		started bool // a word is in progress (an empty "" still counts)
		dollar  bool
		allNum  = true // the word so far is only unquoted digits (a possible fd number)
	)
	reset := func() {
		cur.Reset()
		started, dollar, allNum = false, false, true
	}
	flush := func() {
		if started {
			toks = append(toks, token{kind: tokWord, text: cur.String(), dollar: dollar})
		}
		reset()
	}
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		case c == '\n':
			flush()
			toks = append(toks, token{kind: tokSep, text: "\n"})
		case c == '\\':
			if i+1 >= len(r) {
				return nil, errParse
			}
			i++
			if r[i] == '\n' {
				continue // line continuation
			}
			cur.WriteRune(r[i])
			started, allNum = true, false
		case c == '\'':
			j := i + 1
			for j < len(r) && r[j] != '\'' {
				j++
			}
			if j >= len(r) {
				return nil, errParse
			}
			cur.WriteString(string(r[i+1 : j]))
			started, allNum = true, false
			i = j
		case c == '"':
			j := i + 1
			closed := false
			for ; j < len(r); j++ {
				d := r[j]
				if d == '"' {
					closed = true
					break
				}
				if d == '`' || (d == '$' && j+1 < len(r) && r[j+1] == '(') {
					return nil, errors.New("command substitution")
				}
				if d == '\\' && j+1 < len(r) {
					n := r[j+1]
					if n == '$' || n == '`' || n == '"' || n == '\\' {
						cur.WriteRune(n)
						j++
						continue
					}
					if n == '\n' {
						j++
						continue
					}
				}
				if d == '$' {
					dollar = true
				}
				cur.WriteRune(d)
			}
			if !closed {
				return nil, errParse
			}
			started, allNum = true, false
			i = j
		case c == '`':
			return nil, errors.New("command substitution")
		case c == '$':
			if i+1 < len(r) && r[i+1] == '(' {
				return nil, errors.New("command substitution")
			}
			cur.WriteRune(c)
			started, dollar, allNum = true, true, false
		case c == '#' && !started:
			for i+1 < len(r) && r[i+1] != '\n' {
				i++
			}
		case c == ';' || c == '|' || c == '&' || c == '(' || c == ')' || c == '<' || c == '>':
			if (c == '<' || c == '>') && i+1 < len(r) && r[i+1] == '(' {
				return nil, errors.New("process substitution")
			}
			op, n := readOp(r, i)
			fd := ""
			if (c == '<' || c == '>') && started && allNum {
				fd = cur.String() // in 2>&1 the 2 belongs to the redirection
				reset()
			}
			flush()
			if c == '<' || c == '>' || op == "&>" || op == "&>>" {
				toks = append(toks, token{kind: tokRedir, text: fd + op})
			} else {
				toks = append(toks, token{kind: tokSep, text: op})
			}
			i += n - 1
		default:
			cur.WriteRune(c)
			started = true
			if c < '0' || c > '9' {
				allNum = false
			}
		}
	}
	flush()
	return toks, nil
}

// readOp reads the shell operator that starts at r[i] and returns it with its length.
func readOp(r []rune, i int) (string, int) {
	rest := string(r[i:min(len(r), i+3)])
	for _, op := range []string{"&>>", "<<<", "&&", "||", "|&", ";;", "&>", ">>", ">&", ">|", "<<", "<&", "<>"} {
		if strings.HasPrefix(rest, op) {
			return op, len(op)
		}
	}
	return string(r[i]), 1
}

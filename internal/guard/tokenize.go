package guard

import (
	"errors"
	"regexp"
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
	// dollar is set on a word that contains an expansion: a $ (unquoted or in double quotes), or a
	// command or process substitution, whose raw text stays in the word.
	dollar bool
}

var (
	errParse      = errors.New("cannot parse the command")
	errUnbalanced = errors.New("an unbalanced parenthesis or command substitution")
	errHeredoc    = errors.New("a here-document without its delimiter")
	errArithmetic = errors.New("arithmetic on anything but plain numbers can run commands")
	errParameter  = errors.New("this parameter expansion can run commands")
	errNested     = errors.New("substitutions nested too deeply to check")
)

// heredoc is a here-document whose body starts at the next newline.
type heredoc struct {
	delim  string
	strip  bool // <<- strips leading tabs
	quoted bool // a quoted delimiter: the body is not expanded
}

// lexer splits a shell command line into words, separators and redirections, and collects the
// bodies of its command and process substitutions so they can be judged as commands of their own.
// It refuses (returns an error) whatever it cannot reason about. The result is meant for
// classification, not execution.
type lexer struct {
	r    []rune
	i    int
	toks []token
	subs []string

	cur     strings.Builder
	started bool // a word is in progress (an empty "" still counts)
	dollar  bool
	quoted  bool
	allNum  bool // the word so far is only unquoted digits (a possible fd number)

	delimOp string // "<<" or "<<-" waiting for its delimiter word
	pending []heredoc

	nested bool // the body of a substitution: stops at the ) that closes it
	depth  int  // how many substitutions this body is inside
	parens int  // ( opened and not yet closed
}

// tokenize returns the tokens of s and the bodies of the substitutions in it (also those in
// here-documents with an unquoted delimiter, which the shell expands).
func tokenize(s string) ([]token, []string, error) {
	l := &lexer{r: []rune(s), allNum: true}
	if err := l.run(); err != nil {
		return nil, nil, err
	}
	return l.toks, l.subs, nil
}

// run lexes from l.i to the end, or in a nested body to the closing ), where it leaves l.i.
func (l *lexer) run() error {
	for ; l.i < len(l.r); l.i++ {
		c := l.r[l.i]
		var err error
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			l.flush()
		case c == '\n':
			err = l.newline()
		case c == '\\':
			err = l.escape()
		case c == '\'':
			err = l.single()
		case c == '"':
			l.i++
			err = l.double(true)
		case c == '`':
			err = l.backtick()
		case c == '$':
			err = l.dollarSign()
		case c == '#' && !l.started:
			l.comment()
		case (c == '<' || c == '>') && l.peek(1) == '(':
			err = l.substitution(2)
		case c == ')' && l.nested && l.parens == 0:
			return l.end()
		case strings.ContainsRune(";|&()<>", c):
			err = l.operator()
		default:
			l.write(string(c))
		}
		if err != nil {
			return err
		}
	}
	if l.nested || l.parens > 0 {
		return errUnbalanced
	}
	return l.end()
}

func (l *lexer) peek(n int) rune {
	if l.i+n < len(l.r) {
		return l.r[l.i+n]
	}
	return 0
}

func (l *lexer) write(s string) {
	l.cur.WriteString(s)
	l.started, l.allNum = true, false
}

func (l *lexer) reset() {
	l.cur.Reset()
	l.started, l.dollar, l.quoted, l.allNum = false, false, false, true
}

func (l *lexer) flush() {
	if l.started {
		l.toks = append(l.toks, token{kind: tokWord, text: l.cur.String(), dollar: l.dollar})
		if l.delimOp != "" {
			l.pending = append(l.pending, heredoc{delim: l.cur.String(), strip: l.delimOp == "<<-", quoted: l.quoted})
			l.delimOp = ""
		}
	}
	l.reset()
}

// end finishes the last word; a here-document still waiting for its body is an error.
func (l *lexer) end() error {
	l.flush()
	if l.delimOp != "" || len(l.pending) > 0 {
		return errHeredoc
	}
	return nil
}

func (l *lexer) newline() error {
	l.flush()
	if l.delimOp != "" {
		return errHeredoc
	}
	l.toks = append(l.toks, token{kind: tokSep, text: "\n"})
	return l.heredocBodies()
}

// heredocBodies skips the bodies of the pending here-documents, which start after the newline at
// l.i, and leaves l.i on the newline that ends the last delimiter line.
func (l *lexer) heredocBodies() error {
	p := l.i + 1
	for _, h := range l.pending {
		start := p
		for {
			if p >= len(l.r) {
				return errHeredoc
			}
			e := p
			for e < len(l.r) && l.r[e] != '\n' {
				e++
			}
			line := string(l.r[p:e])
			if h.strip {
				line = strings.TrimLeft(line, "\t")
			}
			body := l.r[start:p]
			p = e + 1
			if line != h.delim {
				continue
			}
			if !h.quoted {
				if err := l.expandedBody(body); err != nil {
					return err
				}
			}
			break
		}
	}
	l.pending = nil
	l.i = p - 1
	return nil
}

// expandedBody collects the substitutions of a here-document body the shell expands, which it
// reads as if it were in double quotes.
func (l *lexer) expandedBody(body []rune) error {
	b := &lexer{r: body, depth: l.depth, allNum: true}
	if err := b.double(false); err != nil {
		return err
	}
	l.subs = append(l.subs, b.subs...)
	return nil
}

func (l *lexer) escape() error {
	if l.i+1 >= len(l.r) {
		return errParse
	}
	l.i++
	if l.r[l.i] == '\n' {
		return nil // line continuation
	}
	l.write(string(l.r[l.i]))
	l.quoted = true
	return nil
}

func (l *lexer) single() error {
	j := l.i + 1
	for j < len(l.r) && l.r[j] != '\'' {
		j++
	}
	if j >= len(l.r) {
		return errParse
	}
	l.write(string(l.r[l.i+1 : j]))
	l.quoted = true
	l.i = j
	return nil
}

// double reads double-quoted text from l.i up to the closing quote (left at l.i), or with closing
// false (a here-document body) to the end.
func (l *lexer) double(closing bool) error {
	l.write("")
	l.quoted = true
	for ; l.i < len(l.r); l.i++ {
		d := l.r[l.i]
		var err error
		switch {
		case d == '"' && closing:
			return nil
		case d == '\\' && strings.ContainsRune("$`\"\\\n", l.peek(1)):
			l.i++
			if l.r[l.i] != '\n' {
				l.cur.WriteRune(l.r[l.i])
			}
		case d == '`':
			err = l.backtick()
		case d == '$':
			err = l.dollarSign()
		default:
			l.cur.WriteRune(d)
		}
		if err != nil {
			return err
		}
	}
	if closing {
		return errParse
	}
	return nil
}

// braceParameter matches the start of a ${...} expansion that evaluates nothing: a name or a
// special parameter, maybe its length, then the closing brace or a default, alternative, pattern or
// case operator. Subscripts, substring offsets (both arithmetic), indirection and transformations
// such as @P can run a command hidden in a variable's value, so they do not match.
var braceParameter = regexp.MustCompile(`^#?([A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*#?$!-])(\}|:[-=+?]|[-=+?#%/^,])`)

// braceWindow bounds how much of the command braceParameter looks at.
const braceWindow = 128

// dollarSign handles the $ at l.i: an expansion, a substitution or arithmetic.
func (l *lexer) dollarSign() error {
	switch next := l.peek(1); {
	case next == '(' && l.peek(2) == '(':
		return l.arithmetic()
	case next == '(':
		return l.substitution(2)
	case next == '[':
		return errArithmetic
	case next == '{':
		if !braceParameter.MatchString(string(l.r[l.i+2 : min(len(l.r), l.i+2+braceWindow)])) {
			return errParameter
		}
	case next == '_' || isLetter(next):
		j := l.i + 1
		for j < len(l.r) && (l.r[j] == '_' || isLetter(l.r[j]) || (l.r[j] >= '0' && l.r[j] <= '9')) {
			j++
		}
		if j < len(l.r) && l.r[j] == '[' {
			return errParameter // a subscript in zsh
		}
	}
	l.write("$")
	l.dollar = true
	return nil
}

func isLetter(c rune) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// substitution reads the command or process substitution at l.i, whose body starts skip runes on,
// records the body and keeps the raw text in the word. l.i is left on the closing ).
func (l *lexer) substitution(skip int) error {
	if l.depth >= maxDepth {
		return errNested
	}
	start := l.i + skip
	inner := &lexer{r: l.r, i: start, nested: true, depth: l.depth + 1, allNum: true}
	if err := inner.run(); err != nil {
		return err
	}
	l.subs = append(l.subs, string(l.r[start:inner.i]))
	l.write(string(l.r[l.i : inner.i+1]))
	l.dollar = true
	l.i = inner.i
	return nil
}

// backtick reads the `...` substitution at l.i. A backslash in it is refused: inside backticks it
// changes how the body is read.
func (l *lexer) backtick() error {
	j := l.i + 1
	for j < len(l.r) && l.r[j] != '`' {
		if l.r[j] == '\\' {
			return errParse
		}
		j++
	}
	if j >= len(l.r) {
		return errUnbalanced
	}
	l.subs = append(l.subs, string(l.r[l.i+1:j]))
	l.write(string(l.r[l.i : j+1]))
	l.dollar = true
	l.i = j
	return nil
}

// arithmetic reads the $((...)) at l.i. Only numbers and operators are allowed: the shell evaluates
// a name in it as an expression, so a variable could hide a command (a[$(cmd)]).
func (l *lexer) arithmetic() error {
	depth := 0
	for j := l.i + 3; j < len(l.r); j++ {
		switch c := l.r[j]; {
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case c == ')':
			if j+1 >= len(l.r) || l.r[j+1] != ')' {
				return errArithmetic
			}
			l.write(string(l.r[l.i : j+2]))
			l.dollar = true
			l.i = j + 1
			return nil
		case !strings.ContainsRune("0123456789 \t+-*/%<>=!&|^~?:,", c):
			return errArithmetic
		}
	}
	return errUnbalanced
}

func (l *lexer) comment() {
	for l.i+1 < len(l.r) && l.r[l.i+1] != '\n' {
		l.i++
	}
}

func (l *lexer) operator() error {
	c := l.r[l.i]
	op, n := readOp(l.r, l.i)
	fd := ""
	if (c == '<' || c == '>') && l.started && l.allNum {
		fd = l.cur.String() // in 2>&1 the 2 belongs to the redirection
		l.reset()
	}
	l.flush()
	if l.delimOp != "" {
		return errHeredoc
	}
	switch {
	case c == '<' || c == '>' || op == "&>" || op == "&>>":
		l.toks = append(l.toks, token{kind: tokRedir, text: fd + op})
		if op == "<<" || op == "<<-" {
			l.delimOp = op
		}
	case op == "(":
		l.parens++
		l.toks = append(l.toks, token{kind: tokSep, text: op})
	case op == ")":
		if l.parens == 0 {
			return errUnbalanced
		}
		l.parens--
		l.toks = append(l.toks, token{kind: tokSep, text: op})
	default:
		l.toks = append(l.toks, token{kind: tokSep, text: op})
	}
	l.i += n - 1
	return nil
}

// readOp reads the shell operator that starts at r[i] and returns it with its length.
func readOp(r []rune, i int) (string, int) {
	rest := string(r[i:min(len(r), i+3)])
	for _, op := range []string{"&>>", "<<<", "<<-", "&&", "||", "|&", ";;", "&>", ">>", ">&", ">|", "<<", "<&", "<>"} {
		if strings.HasPrefix(rest, op) {
			return op, len(op)
		}
	}
	return string(r[i]), 1
}

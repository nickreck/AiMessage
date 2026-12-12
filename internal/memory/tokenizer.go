package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// wordPiece is a BERT tokenizer: clean, lowercase, strip accents, split on
// whitespace and punctuation, then greedy longest-match WordPiece against the
// model vocabulary. It reads the vocabulary from a Hugging Face tokenizer.json.
type wordPiece struct {
	vocab     map[string]int32
	unk       int32
	cls, sep  int32
	prefix    string
	maxChars  int
	lowercase bool
}

// loadWordPiece reads a tokenizer.json with a WordPiece model.
func loadWordPiece(path string) (*wordPiece, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Normalizer struct {
			Lowercase bool `json:"lowercase"`
		} `json:"normalizer"`
		Model struct {
			Type     string           `json:"type"`
			Unk      string           `json:"unk_token"`
			Prefix   string           `json:"continuing_subword_prefix"`
			MaxChars int              `json:"max_input_chars_per_word"`
			Vocab    map[string]int32 `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("tokenizer.json: %w", err)
	}
	if f.Model.Type != "WordPiece" || len(f.Model.Vocab) == 0 {
		return nil, fmt.Errorf("tokenizer.json: expected a WordPiece vocabulary, got %q", f.Model.Type)
	}
	t := &wordPiece{vocab: f.Model.Vocab, prefix: f.Model.Prefix, maxChars: f.Model.MaxChars, lowercase: f.Normalizer.Lowercase}
	if t.prefix == "" {
		t.prefix = "##"
	}
	if t.maxChars == 0 {
		t.maxChars = 100
	}
	need := func(tok string) (int32, error) {
		id, ok := t.vocab[tok]
		if !ok {
			return 0, fmt.Errorf("tokenizer.json: vocabulary has no %s", tok)
		}
		return id, nil
	}
	if f.Model.Unk == "" {
		f.Model.Unk = "[UNK]"
	}
	if t.unk, err = need(f.Model.Unk); err != nil {
		return nil, err
	}
	if t.cls, err = need("[CLS]"); err != nil {
		return nil, err
	}
	if t.sep, err = need("[SEP]"); err != nil {
		return nil, err
	}
	return t, nil
}

// encode returns [CLS] tokens... [SEP], at most maxLen ids long.
func (t *wordPiece) encode(text string, maxLen int) []int64 {
	ids := make([]int64, 0, min(maxLen, len(text)/3+2))
	ids = append(ids, int64(t.cls))
	budget := maxLen - 2
	var word []rune
	flush := func() bool {
		if len(word) > 0 {
			ids = t.piece(ids, word, &budget)
			word = word[:0]
		}
		return budget > 0
	}
	// Normalize on the fly: clean control characters, lowercase, and strip
	// accents (NFD, then drop combining marks).
	for _, r := range t.normalize(text) {
		switch {
		case unicode.IsSpace(r):
			if !flush() {
				goto done
			}
		case isPunct(r) || isCJK(r):
			if !flush() {
				goto done
			}
			word = append(word, r)
			if !flush() {
				goto done
			}
		default:
			word = append(word, r)
		}
	}
	flush()
done:
	if len(ids) > maxLen-1 {
		ids = ids[:maxLen-1]
	}
	return append(ids, int64(t.sep))
}

// piece appends the WordPiece ids of one word, or [UNK] when it cannot be split.
func (t *wordPiece) piece(ids []int64, word []rune, budget *int) []int64 {
	if len(word) > t.maxChars {
		*budget--
		return append(ids, int64(t.unk))
	}
	start := len(ids)
	for lo := 0; lo < len(word); {
		hi, found := len(word), int32(-1)
		for ; hi > lo; hi-- {
			sub := string(word[lo:hi])
			if lo > 0 {
				sub = t.prefix + sub
			}
			if id, ok := t.vocab[sub]; ok {
				found = id
				break
			}
		}
		if found < 0 {
			ids = append(ids[:start], int64(t.unk))
			*budget--
			return ids
		}
		ids = append(ids, int64(found))
		lo = hi
	}
	*budget -= len(ids) - start
	return ids
}

func (t *wordPiece) normalize(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch {
		case r == 0 || r == utf8.RuneError:
			continue
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case unicode.IsControl(r):
			continue
		default:
			if t.lowercase {
				r = unicode.ToLower(r)
			}
			b.WriteRune(r)
		}
	}
	s := b.String()
	if !t.lowercase || isASCII(s) {
		return s
	}
	// Accents are stripped whenever the model lowercases (BERT's behavior).
	var out strings.Builder
	out.Grow(len(s))
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// isPunct matches BERT's rule: every ASCII symbol counts as punctuation, as
// does any Unicode punctuation category.
func isPunct(r rune) bool {
	if r < 128 {
		return (r >= 33 && r <= 47) || (r >= 58 && r <= 64) || (r >= 91 && r <= 96) || (r >= 123 && r <= 126)
	}
	return unicode.IsPunct(r)
}

// isCJK reports CJK ideographs, which BERT tokenizes one character at a time.
func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x20000 && r <= 0x2A6DF) ||
		(r >= 0x2A700 && r <= 0x2B73F) || (r >= 0x2B740 && r <= 0x2B81F) || (r >= 0x2B820 && r <= 0x2CEAF) ||
		(r >= 0xF900 && r <= 0xFAFF) || (r >= 0x2F800 && r <= 0x2FA1F)
}

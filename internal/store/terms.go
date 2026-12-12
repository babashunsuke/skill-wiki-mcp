package store

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Term is a search term extracted from a natural-language query.
type Term struct {
	Text   string
	Weight float64
}

type runeClass int

const (
	classSep runeClass = iota
	classWord
	classKatakana
	classHan
	classHiragana
)

func classify(r rune) runeClass {
	switch {
	case unicode.In(r, unicode.Hiragana):
		return classHiragana
	case unicode.In(r, unicode.Katakana) || r == 'ー':
		return classKatakana
	case unicode.In(r, unicode.Han):
		return classHan
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#' || r == '_' || r == '-' || r == '.':
		return classWord
	}
	return classSep
}

var stopTerms = map[string]struct{}{
	// English
	"the": {}, "and": {}, "for": {}, "with": {}, "using": {}, "use": {}, "to": {}, "of": {},
	"in": {}, "on": {}, "an": {}, "is": {}, "are": {}, "be": {}, "by": {}, "from": {}, "into": {},
	"how": {}, "what": {}, "please": {}, "that": {}, "this": {}, "it": {}, "or": {}, "at": {},
	"as": {}, "do": {}, "via": {}, "my": {}, "our": {},
	// Japanese words too generic to discriminate
	"使用": {}, "利用": {}, "方法": {}, "場合": {}, "作業": {}, "実施": {}, "対応": {},
}

// ExtractTerms splits a query into search terms. It handles space-free
// Japanese by splitting at script boundaries (Latin/digits, katakana, kanji,
// hiragana) and dropping hiragana runs, which are mostly particles and
// inflections. Long kanji compounds also yield their bigrams at lower weight.
func ExtractTerms(query string) []Term {
	q := strings.ToLower(strings.TrimSpace(query))
	seen := map[string]struct{}{}
	var out []Term
	add := func(t string, w float64) {
		t = strings.Trim(t, "-_.")
		if utf8.RuneCountInString(t) < 2 {
			return
		}
		if _, stop := stopTerms[t]; stop {
			return
		}
		if _, dup := seen[t]; dup {
			return
		}
		seen[t] = struct{}{}
		out = append(out, Term{Text: t, Weight: w})
	}

	var run []rune
	cur := classSep
	flush := func() {
		if len(run) == 0 {
			return
		}
		text := string(run)
		switch cur {
		case classWord, classKatakana:
			add(text, 1)
		case classHan:
			add(text, 1)
			if len(run) >= 4 {
				for i := 0; i+2 <= len(run); i++ {
					add(string(run[i:i+2]), 0.5)
				}
			}
		}
		run = run[:0]
	}
	for _, r := range q {
		c := classify(r)
		if c != cur {
			flush()
			cur = c
		}
		if c != classSep {
			run = append(run, r)
		}
	}
	flush()
	return out
}

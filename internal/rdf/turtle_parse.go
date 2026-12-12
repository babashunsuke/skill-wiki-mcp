package rdf

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxTurtleBytes bounds the input accepted by ParseTurtle.
const MaxTurtleBytes = 8 << 20

// ParseTurtle parses the supported Turtle subset (see the package comment).
// It returns the triples and the prefixes declared in the document.
func ParseTurtle(src string) ([]Triple, Prefixes, error) {
	if len(src) > MaxTurtleBytes {
		return nil, nil, fmt.Errorf("turtle input exceeds %d bytes", MaxTurtleBytes)
	}
	p := &parser{src: src, prefixes: Prefixes{}}
	for {
		p.skipWS()
		if p.eof() {
			break
		}
		if err := p.statement(); err != nil {
			line := 1 + strings.Count(p.src[:p.pos], "\n")
			return nil, nil, fmt.Errorf("turtle line %d: %w", line, err)
		}
	}
	return p.out, p.prefixes, nil
}

type parser struct {
	src      string
	pos      int
	prefixes Prefixes
	base     string
	out      []Triple
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) peek() rune {
	if p.eof() {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(p.src[p.pos:])
	return r
}

func (p *parser) skipWS() {
	for !p.eof() {
		r := p.peek()
		if r == '#' {
			for !p.eof() && p.src[p.pos] != '\n' {
				p.pos++
			}
			continue
		}
		if !unicode.IsSpace(r) {
			return
		}
		p.pos += utf8.RuneLen(r)
	}
}

func (p *parser) hasKeyword(kw string, caseInsensitive bool) bool {
	if len(p.src)-p.pos < len(kw) {
		return false
	}
	s := p.src[p.pos : p.pos+len(kw)]
	match := s == kw || (caseInsensitive && strings.EqualFold(s, kw))
	if !match {
		return false
	}
	if p.pos+len(kw) < len(p.src) {
		next, _ := utf8.DecodeRuneInString(p.src[p.pos+len(kw):])
		if unicode.IsLetter(next) || unicode.IsDigit(next) || next == ':' || next == '_' {
			return false
		}
	}
	return true
}

func (p *parser) expect(c byte) error {
	p.skipWS()
	if p.eof() || p.src[p.pos] != c {
		return fmt.Errorf("expected %q", c)
	}
	p.pos++
	return nil
}

func (p *parser) statement() error {
	switch {
	case p.hasKeyword("@prefix", false):
		p.pos += len("@prefix")
		return p.prefixDecl(true)
	case p.hasKeyword("PREFIX", true):
		p.pos += len("PREFIX")
		return p.prefixDecl(false)
	case p.hasKeyword("@base", false):
		p.pos += len("@base")
		return p.baseDecl(true)
	case p.hasKeyword("BASE", true):
		p.pos += len("BASE")
		return p.baseDecl(false)
	}
	subj, err := p.subject()
	if err != nil {
		return err
	}
	if err := p.predicateObjectList(subj); err != nil {
		return err
	}
	return p.expect('.')
}

func (p *parser) prefixDecl(dot bool) error {
	p.skipWS()
	start := p.pos
	for !p.eof() && p.src[p.pos] != ':' {
		r := p.peek()
		if unicode.IsSpace(r) {
			return fmt.Errorf("bad prefix name")
		}
		p.pos += utf8.RuneLen(r)
	}
	if p.eof() {
		return fmt.Errorf("unterminated prefix")
	}
	name := p.src[start:p.pos]
	p.pos++ // ':'
	p.skipWS()
	iri, err := p.iriRef()
	if err != nil {
		return err
	}
	p.prefixes[name] = iri
	if dot {
		return p.expect('.')
	}
	return nil
}

func (p *parser) baseDecl(dot bool) error {
	p.skipWS()
	iri, err := p.iriRef()
	if err != nil {
		return err
	}
	p.base = iri
	if dot {
		return p.expect('.')
	}
	return nil
}

func (p *parser) iriRef() (string, error) {
	if p.eof() || p.src[p.pos] != '<' {
		return "", fmt.Errorf("expected IRI")
	}
	end := strings.IndexByte(p.src[p.pos:], '>')
	if end < 0 {
		return "", fmt.Errorf("unterminated IRI")
	}
	raw := p.src[p.pos+1 : p.pos+end]
	p.pos += end + 1
	if strings.ContainsAny(raw, " \n\t\"{}|^`") {
		return "", fmt.Errorf("invalid character in IRI <%s>", raw)
	}
	if p.base != "" && !strings.Contains(raw, ":") {
		if strings.HasPrefix(raw, "#") || strings.HasSuffix(p.base, "/") || strings.HasSuffix(p.base, "#") {
			raw = p.base + raw
		} else {
			raw = p.base[:strings.LastIndexAny(p.base, "/#")+1] + raw
		}
	}
	return raw, nil
}

func (p *parser) subject() (Term, error) {
	p.skipWS()
	switch p.peek() {
	case '[':
		return Term{}, fmt.Errorf("anonymous blank nodes ([ ]) are not supported")
	case '(':
		return Term{}, fmt.Errorf("collections ( ) are not supported")
	}
	return p.iriOrBlank()
}

func (p *parser) iriOrBlank() (Term, error) {
	p.skipWS()
	if p.peek() == '<' {
		iri, err := p.iriRef()
		return NewIRI(iri), err
	}
	if strings.HasPrefix(p.src[p.pos:], "_:") {
		p.pos += 2
		label := p.name()
		if label == "" {
			return Term{}, fmt.Errorf("empty blank node label")
		}
		return Term{Kind: Blank, Value: label}, nil
	}
	return p.prefixedName()
}

func (p *parser) name() string {
	start := p.pos
	for !p.eof() {
		r := p.peek()
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == ':' || r == '%' {
			p.pos += utf8.RuneLen(r)
			continue
		}
		break
	}
	// A trailing '.' ends the statement, not the name.
	for p.pos > start && p.src[p.pos-1] == '.' {
		p.pos--
	}
	return p.src[start:p.pos]
}

func (p *parser) prefixedName() (Term, error) {
	start := p.pos
	n := p.name()
	pre, local, ok := strings.Cut(n, ":")
	if !ok {
		p.pos = start
		return Term{}, fmt.Errorf("expected IRI, prefixed name, or blank node near %q", snippet(p.src[start:]))
	}
	ns, ok := p.prefixes[pre]
	if !ok {
		return Term{}, fmt.Errorf("undeclared prefix %q", pre)
	}
	return NewIRI(ns + local), nil
}

func snippet(s string) string {
	if len(s) > 20 {
		return s[:20]
	}
	return s
}

func (p *parser) predicateObjectList(subj Term) error {
	for {
		p.skipWS()
		var pred Term
		if p.hasKeyword("a", false) {
			p.pos++
			pred = NewIRI(NSRDF + "type")
		} else {
			t, err := p.iriOrBlank()
			if err != nil {
				return err
			}
			if t.Kind != IRI {
				return fmt.Errorf("predicate must be an IRI")
			}
			pred = t
		}
		for {
			obj, err := p.object()
			if err != nil {
				return err
			}
			p.out = append(p.out, Triple{S: subj, P: pred, O: obj})
			p.skipWS()
			if p.peek() == ',' {
				p.pos++
				continue
			}
			break
		}
		p.skipWS()
		if p.peek() != ';' {
			return nil
		}
		for p.peek() == ';' {
			p.pos++
			p.skipWS()
		}
		if p.peek() == '.' || p.eof() {
			return nil
		}
	}
}

func (p *parser) object() (Term, error) {
	p.skipWS()
	r := p.peek()
	switch {
	case r == '"' || r == '\'':
		return p.literal()
	case r == '[':
		return Term{}, fmt.Errorf("anonymous blank nodes ([ ]) are not supported")
	case r == '(':
		return Term{}, fmt.Errorf("collections ( ) are not supported")
	case r == '+' || r == '-' || unicode.IsDigit(r):
		return p.number()
	case p.hasKeyword("true", false):
		p.pos += 4
		return NewTyped("true", NSXSD+"boolean"), nil
	case p.hasKeyword("false", false):
		p.pos += 5
		return NewTyped("false", NSXSD+"boolean"), nil
	}
	return p.iriOrBlank()
}

func (p *parser) number() (Term, error) {
	start := p.pos
	if c := p.src[p.pos]; c == '+' || c == '-' {
		p.pos++
	}
	dot, exp := false, false
	for !p.eof() {
		c := p.src[p.pos]
		switch {
		case c >= '0' && c <= '9':
		case c == '.' && !dot && !exp && p.pos+1 < len(p.src) && p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9':
			dot = true
		case (c == 'e' || c == 'E') && !exp:
			exp = true
			if p.pos+1 < len(p.src) && (p.src[p.pos+1] == '+' || p.src[p.pos+1] == '-') {
				p.pos++
			}
		default:
			goto done
		}
		p.pos++
	}
done:
	lex := p.src[start:p.pos]
	switch {
	case exp:
		return NewTyped(lex, NSXSD+"double"), nil
	case dot:
		return NewTyped(lex, NSXSD+"decimal"), nil
	}
	if _, err := strconv.ParseInt(lex, 10, 64); err != nil {
		return Term{}, fmt.Errorf("bad number %q", lex)
	}
	return NewTyped(lex, NSXSD+"integer"), nil
}

func (p *parser) literal() (Term, error) {
	q := p.src[p.pos]
	long := strings.HasPrefix(p.src[p.pos:], strings.Repeat(string(q), 3))
	if long {
		p.pos += 3
	} else {
		p.pos++
	}
	var b strings.Builder
	for {
		if p.eof() {
			return Term{}, fmt.Errorf("unterminated string literal")
		}
		if long && strings.HasPrefix(p.src[p.pos:], strings.Repeat(string(q), 3)) {
			p.pos += 3
			break
		}
		c := p.src[p.pos]
		if !long && c == q {
			p.pos++
			break
		}
		if !long && (c == '\n' || c == '\r') {
			return Term{}, fmt.Errorf("newline in short string literal")
		}
		if c == '\\' {
			if p.pos+1 >= len(p.src) {
				return Term{}, fmt.Errorf("bad escape")
			}
			e := p.src[p.pos+1]
			p.pos += 2
			switch e {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case '"', '\'', '\\':
				b.WriteByte(e)
			case 'u', 'U':
				n := 4
				if e == 'U' {
					n = 8
				}
				if p.pos+n > len(p.src) {
					return Term{}, fmt.Errorf("bad unicode escape")
				}
				v, err := strconv.ParseUint(p.src[p.pos:p.pos+n], 16, 32)
				if err != nil {
					return Term{}, fmt.Errorf("bad unicode escape")
				}
				b.WriteRune(rune(v))
				p.pos += n
			default:
				return Term{}, fmt.Errorf("unknown escape \\%c", e)
			}
			continue
		}
		b.WriteByte(c)
		p.pos++
	}
	t := NewLiteral(b.String(), "")
	if !p.eof() && p.src[p.pos] == '@' {
		p.pos++
		start := p.pos
		for !p.eof() {
			c := p.src[p.pos]
			if c == '-' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
				p.pos++
				continue
			}
			break
		}
		t.Lang = strings.ToLower(p.src[start:p.pos])
	} else if strings.HasPrefix(p.src[p.pos:], "^^") {
		p.pos += 2
		dt, err := p.iriOrBlank()
		if err != nil {
			return Term{}, err
		}
		if dt.Kind != IRI {
			return Term{}, fmt.Errorf("datatype must be an IRI")
		}
		t.Datatype = dt.Value
	}
	return t, nil
}

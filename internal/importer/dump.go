// Package importer moves a hotel from the old MySQL system into HMS. It
// reads a normal mysqldump or phpMyAdmin SQL export, so no MySQL driver or
// database connection is needed.
package importer

import (
	"fmt"
	"io"
	"strings"
)

// Table is one table from the dump.
type Table struct {
	Columns []string
	Rows    []Row
}

// Row maps column name to value; NULL is a nil pointer.
type Row map[string]*string

// Dump holds the tables found in an export.
type Dump struct {
	Tables map[string]*Table
}

// ParseDump reads a MySQL export.
func ParseDump(r io.Reader) (*Dump, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	d := &Dump{Tables: map[string]*Table{}}
	for _, stmt := range splitStatements(string(raw)) {
		s := strings.TrimSpace(stmt)
		upper := strings.ToUpper(firstWords(s, 4))
		switch {
		case strings.HasPrefix(upper, "CREATE TABLE"):
			name, cols, err := parseCreate(s)
			if err != nil {
				return nil, err
			}
			d.Tables[name] = &Table{Columns: cols}
		case strings.HasPrefix(upper, "INSERT INTO"), strings.HasPrefix(upper, "INSERT IGNORE INTO"),
			strings.HasPrefix(upper, "REPLACE INTO"):
			if err := d.parseInsert(s); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

func firstWords(s string, n int) string {
	f := strings.Fields(s)
	if len(f) > n {
		f = f[:n]
	}
	return strings.Join(f, " ")
}

// splitStatements splits on ';' outside quotes and comments, and drops
// comments (including /*!40101 ... */ version comments).
func splitStatements(s string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := skipQuoted(s, i)
			cur.WriteString(s[i:j])
			i = j - 1
		case c == '-' && i+1 < len(s) && s[i+1] == '-' && (i+2 >= len(s) || s[i+2] == ' ' || s[i+2] == '\t' || s[i+2] == '\n' || s[i+2] == '\r'):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				i = len(s)
			} else {
				i += end + 3
			}
		case c == ';':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, cur.String())
	}
	return out
}

// skipQuoted returns the index just after the quoted run starting at i.
func skipQuoted(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch {
		case s[j] == '\\' && q != '`':
			j++
		case s[j] == q:
			if j+1 < len(s) && s[j+1] == q { // doubled quote
				j++
				continue
			}
			return j + 1
		}
	}
	return len(s)
}

func unquoteIdent(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "`\"")
	if i := strings.LastIndex(s, "`.`"); i >= 0 { // db.table
		s = s[i+3:]
	}
	return strings.ToLower(s)
}

func parseCreate(s string) (string, []string, error) {
	open := strings.Index(s, "(")
	close := strings.LastIndex(s, ")")
	if open < 0 || close < open {
		return "", nil, fmt.Errorf("cannot read CREATE TABLE")
	}
	head := strings.Fields(s[:open])
	name := unquoteIdent(head[len(head)-1])
	var cols []string
	for _, def := range splitTop(s[open+1 : close]) {
		def = strings.TrimSpace(def)
		if def == "" {
			continue
		}
		up := strings.ToUpper(def)
		for _, kw := range []string{"PRIMARY ", "KEY ", "UNIQUE ", "CONSTRAINT ", "INDEX ", "FULLTEXT ", "SPATIAL ", "CHECK "} {
			if strings.HasPrefix(up, kw) {
				goto next
			}
		}
		cols = append(cols, unquoteIdent(strings.Fields(def)[0]))
	next:
	}
	return name, cols, nil
}

// splitTop splits on commas that are not inside parentheses or quotes.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`':
			i = skipQuoted(s, i) - 1
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

func (d *Dump) parseInsert(s string) error {
	up := strings.ToUpper(s)
	into := strings.Index(up, "INTO")
	vals := indexKeyword(up, "VALUES")
	if into < 0 || vals < 0 {
		return nil
	}
	target := strings.TrimSpace(s[into+4 : vals])
	var cols []string
	if p := strings.Index(target, "("); p >= 0 {
		for _, c := range splitTop(target[p+1 : strings.LastIndex(target, ")")]) {
			cols = append(cols, unquoteIdent(c))
		}
		target = target[:p]
	}
	name := unquoteIdent(target)
	t := d.Tables[name]
	if t == nil {
		t = &Table{Columns: cols}
		d.Tables[name] = t
	}
	if cols == nil {
		cols = t.Columns
	}
	if len(cols) == 0 {
		return fmt.Errorf("table %s: INSERT without column names and no CREATE TABLE in the file", name)
	}
	p := &valueParser{s: s, i: vals + len("VALUES")}
	for {
		p.space()
		if p.i >= len(s) || s[p.i] != '(' {
			break
		}
		tuple, err := p.tuple()
		if err != nil {
			return fmt.Errorf("table %s: %w", name, err)
		}
		if len(tuple) != len(cols) {
			return fmt.Errorf("table %s: row has %d values but %d columns", name, len(tuple), len(cols))
		}
		row := Row{}
		for i, c := range cols {
			row[c] = tuple[i]
		}
		t.Rows = append(t.Rows, row)
		p.space()
		if p.i < len(s) && s[p.i] == ',' {
			p.i++
			continue
		}
		break
	}
	return nil
}

// indexKeyword finds a keyword outside quotes.
func indexKeyword(up, kw string) int {
	for i := 0; i < len(up); i++ {
		switch up[i] {
		case '\'', '"', '`':
			i = skipQuoted(up, i) - 1
			continue
		}
		if strings.HasPrefix(up[i:], kw) && (i == 0 || !isWord(up[i-1])) && (i+len(kw) >= len(up) || !isWord(up[i+len(kw)])) {
			return i
		}
	}
	return -1
}

func isWord(c byte) bool {
	return c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

type valueParser struct {
	s string
	i int
}

func (p *valueParser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\n' || p.s[p.i] == '\r' || p.s[p.i] == '\t') {
		p.i++
	}
}

func (p *valueParser) tuple() ([]*string, error) {
	p.i++ // (
	var out []*string
	for {
		p.space()
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.space()
		if p.i >= len(p.s) {
			return nil, fmt.Errorf("unexpected end of file in a row")
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case ')':
			p.i++
			return out, nil
		default:
			return nil, fmt.Errorf("unexpected %q in a row", p.s[p.i])
		}
	}
}

func (p *valueParser) value() (*string, error) {
	s := p.s
	if p.i >= len(s) {
		return nil, fmt.Errorf("unexpected end of file")
	}
	if strings.HasPrefix(strings.ToUpper(s[p.i:min(p.i+5, len(s))]), "NULL") {
		p.i += 4
		return nil, nil
	}
	if strings.HasPrefix(s[p.i:], "_binary ") {
		p.i += len("_binary ")
	}
	c := s[p.i]
	if c == '\'' || c == '"' {
		return p.quoted(c)
	}
	start := p.i
	for p.i < len(s) && s[p.i] != ',' && s[p.i] != ')' && s[p.i] != ' ' && s[p.i] != '\n' {
		p.i++
	}
	v := s[start:p.i]
	return &v, nil
}

func (p *valueParser) quoted(q byte) (*string, error) {
	var b strings.Builder
	p.i++
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\\' && p.i+1 < len(p.s):
			p.i++
			switch e := p.s[p.i]; e {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '0':
				b.WriteByte(0)
			case 'Z':
				b.WriteByte(26)
			default:
				b.WriteByte(e)
			}
		case c == q && p.i+1 < len(p.s) && p.s[p.i+1] == q:
			b.WriteByte(q)
			p.i++
		case c == q:
			p.i++
			v := b.String()
			return &v, nil
		default:
			b.WriteByte(c)
		}
		p.i++
	}
	return nil, fmt.Errorf("unterminated string")
}

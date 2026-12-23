package format

import (
	"strings"
	"unicode"

	pg "github.com/pganalyze/pg_query_go/v6"
)

// the case rules print every word in one case. when
// one of them is off, the printed statement is scanned again and each word it
// covers takes the spelling the author used for that word in the statement.
// a word pgfmt added, such as the as of an alias, follows the case of the
// author's other keywords.

// spellingRules are the rules restoreSpelling handles
var spellingRules = []string{"keyword-case", "identifier-case", "function-and-type-case", "literal-case"}

// restoreSpelling respells the words of printed, the statement in span,
// for the spelling rules that are off
func (p *printer) restoreSpelling(printed string, span *statementSpan) string {
	anyOff := false
	for _, rule := range spellingRules {
		anyOff = anyOff || p.opts.off(rule)
	}
	if !anyOff {
		return printed
	}
	written, _, upper := p.src.spellings(span.start, span.withFragments())
	tokens, ok := p.scanPrinted(printed)
	if !ok {
		return printed
	}
	var out strings.Builder
	last := 0
	for index, token := range tokens {
		word := printed[token.Start:token.End]
		if !isWord(token) || strings.HasPrefix(word, `"`) {
			continue
		}
		key := strings.ToLower(word)
		spelling := word
		switch rule := wordRule(tokens, index); {
		case !p.opts.off(rule):
		case written[key] != "":
			spelling = written[key]
		case upper && rule != "identifier-case" && token.KeywordKind != pg.KeywordKind_NO_KEYWORD:
			spelling = strings.ToUpper(word)
		}
		out.WriteString(printed[last:token.Start])
		out.WriteString(spelling)
		last = int(token.End)
	}
	out.WriteString(printed[last:])
	return out.String()
}

// scanPrinted scans printed text with its marks, fragments, and
// placeholders replaced by text of the same length, so offsets match
func (p *printer) scanPrinted(printed string) ([]*pg.ScanToken, bool) {
	masked := markPattern.ReplaceAllStringFunc(printed, func(mark string) string {
		return strings.Repeat(" ", len(mark))
	})
	masked = markedFragment.ReplaceAllStringFunc(masked, func(fragment string) string {
		return "/*" + strings.Repeat("_", len(fragment)-4) + "*/"
	})
	text, err := p.params.substitute(strings.ReplaceAll(masked, literalNewline, "\n"))
	if err != nil || len(text) != len(printed) {
		return nil, false
	}
	scan, err := pg.Scan(text)
	if err != nil {
		return nil, false
	}
	return scan.Tokens, true
}

// isWord reports whether token is a keyword or a name
func isWord(token *pg.ScanToken) bool {
	return token.Token == pg.Token_IDENT || token.KeywordKind != pg.KeywordKind_NO_KEYWORD
}

// wordRule names the rule that decides the case of the word at index:
// true, false, and null are literals; a word directly followed by ( is a
// function or type, as is a built-in type name or a word after ::; other
// keywords are keywords, except an unreserved keyword used as a name; the
// rest are identifiers
func wordRule(tokens []*pg.ScanToken, index int) string {
	token := tokens[index]
	switch {
	case token.Token == pg.Token_TRUE_P || token.Token == pg.Token_FALSE_P || token.Token == pg.Token_NULL_P:
		return "literal-case"
	case index+1 < len(tokens) && tokens[index+1].Token == pg.Token_ASCII_40 && tokens[index+1].Start == token.End:
		return "function-and-type-case"
	case typeWords[token.Token] || index > 0 && tokens[index-1].Token == pg.Token_TYPECAST:
		return "function-and-type-case"
	case token.Token == pg.Token_IDENT:
		return "identifier-case"
	case token.KeywordKind == pg.KeywordKind_UNRESERVED_KEYWORD && (qualifies(tokens, index-1) || qualifies(tokens, index+1) ||
		index > 0 && tokens[index-1].Token == pg.Token_AS):
		// a keyword such as name used as a column or alias name
		return "identifier-case"
	}
	return "keyword-case"
}

// qualifies reports whether the token at index is the dot of a qualified name
func qualifies(tokens []*pg.ScanToken, index int) bool {
	return index >= 0 && index < len(tokens) && tokens[index].Token == pg.Token_ASCII_46
}

// spellings reads the words of the source between from and to: the first
// spelling of each unquoted word, keyed by its lowercase form; the names the
// author quoted that need no quotes; and whether most keywords are uppercase
func (src *source) spellings(from, to int32) (written map[string]string, quoted map[string]bool, upper bool) {
	written, quoted = map[string]string{}, map[string]bool{}
	uppercase, lowercase := 0, 0
	for _, token := range src.tokens {
		if token.Start < from || token.End > to || !isWord(token) {
			continue
		}
		word := src.orig[token.Start:token.End]
		if strings.HasPrefix(word, `"`) {
			// only quotes the author chose: the printer adds the required ones,
			// and a reserved word needs them as a table name but not as an alias
			name := strings.ReplaceAll(word[1:len(word)-1], `""`, `"`)
			if ident(name) == name && funcIdent(name) == name {
				quoted[name] = true
			}
			continue
		}
		if _, seen := written[strings.ToLower(word)]; !seen {
			written[strings.ToLower(word)] = word
		}
		if token.KeywordKind != pg.KeywordKind_NO_KEYWORD {
			switch {
			case strings.IndexFunc(word, unicode.IsLower) < 0:
				uppercase++
			case strings.IndexFunc(word, unicode.IsUpper) < 0:
				lowercase++
			}
		}
	}
	return written, quoted, uppercase > lowercase
}

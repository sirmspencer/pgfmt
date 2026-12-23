// learn: every go file starts with a package clause. all .go files in one directory belong to the
// learn: same package, here `format`. other code imports it by module path plus directory:
// learn: github.com/sirmspencer/pgfmt/format.
package format

// learn: imports are grouped by convention: standard library first, then third party. `pg` before
// learn: the path is an alias, so we write pg.Parse instead of pg_query.Parse. go refuses to
// learn: compile a file with an unused import or an unused local variable.
import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	pg "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// placeholderName matches a :name placeholder body. names follow clojure
// keywords as inquery uses them: kebab-case segments, and ? or ! allowed.
var placeholderName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_?!]*(-[A-Za-z0-9_?!]+)*`)

// placeholderMode is how a placeholder is shown to the parser. inquery
// replaces :name with raw text, so a placeholder can stand for a value, a sql
// fragment such as `and status = 'open'`, or a table or column name.
type placeholderMode int

// learn: a defined type over int plus iota gives an enum; the zero value, asValue, is the default
// learn: for any name missing from the modes map.
const (
	asValue      placeholderMode = iota // a parameter: $0001
	asFragment                          // a comment the parser skips: /*__*/
	asName                              // an identifier: _0001
	asList                              // a parenthesized list, as after values or in: ($001)
	asAssignment                        // a set assignment: _1=$0001
)

// placeholders maps :name placeholders to stand-ins postgres can parse
type placeholders struct {
	numbers  map[string]int32
	names    map[int32]string
	modes    map[string]placeholderMode
	restores map[string]string // stand-in text -> :name
	next     int32
}

// newPlaceholders starts with every placeholder treated as a value, except the
// modes already learned from earlier parse attempts
func newPlaceholders(modes map[string]placeholderMode) *placeholders {
	if modes == nil {
		modes = map[string]placeholderMode{}
	}
	return &placeholders{
		numbers:  map[string]int32{},
		names:    map[int32]string{},
		modes:    modes,
		restores: map[string]string{},
		next:     1,
	}
}

// substitute replaces each :name with a stand-in of the same length, so every
// byte offset in the parse tree still points into the original text
// learn: this is a method. (ph *placeholders) is the receiver, similar to `this` in other
// learn: languages; a pointer receiver lets the method modify ph.
func (ph *placeholders) substitute(src string) (string, error) {
	scan, err := pg.Scan(src)
	if err != nil {
		return "", err
	}
	for _, token := range scan.Tokens {
		if token.Token == pg.Token_PARAM {
			if number, err := strconv.Atoi(src[token.Start+1 : token.End]); err == nil && int32(number) >= ph.next {
				ph.next = int32(number) + 1
			}
		}
	}
	var out strings.Builder
	last := 0
	// one entry per open bracket: true for an array[...] constructor, whose
	// elements can be placeholders, false for a subscript such as a[1:n]
	var brackets []bool
	for index, token := range scan.Tokens {
		var previous *pg.ScanToken
		if index > 0 {
			previous = scan.Tokens[index-1]
		}
		switch token.Token {
		case pg.Token_ASCII_91:
			brackets = append(brackets, previous != nil && previous.Token == pg.Token_ARRAY)
		case pg.Token_ASCII_93:
			if len(brackets) > 0 {
				brackets = brackets[:len(brackets)-1]
			}
		case pg.Token_ASCII_58:
			if len(brackets) > 0 {
				// in a subscript a colon is a slice; in an array constructor
				// only an element can start with one
				inArray := brackets[len(brackets)-1] && previous != nil &&
					(previous.Token == pg.Token_ASCII_91 || previous.Token == pg.Token_ASCII_44)
				if !inArray {
					continue
				}
			}
			name := placeholderName.FindString(src[token.End:])
			if name == "" {
				continue
			}
			// after a dot, as in t.:column, the placeholder can only be a
			// name. read as a fragment it would vanish and join its neighbors.
			if _, known := ph.modes[name]; !known && previous != nil &&
				previous.Token == pg.Token_ASCII_46 && previous.End == token.Start {
				ph.modes[name] = asName
			}
			// right after a word, as in g.id:more or salesforce_:column, this
			// use can only be a fragment: any other stand-in would become part
			// of the word, since names can contain $ and _
			glued := token.Start > 0 && isWordByte(src[token.Start-1])
			standIn, err := ph.standIn(name, glued)
			if err != nil {
				return "", err
			}
			out.WriteString(src[last:token.Start])
			out.WriteString(standIn)
			last = int(token.End) + len(name)
		}
	}
	out.WriteString(src[last:])
	return out.String(), nil
}

// standIn returns the text that replaces :name, exactly as long as :name
func (ph *placeholders) standIn(name string, glued bool) (string, error) {
	width := len(name) + 1
	number := ph.numberFor(name)
	digits := strconv.Itoa(int(number))
	text := ""
	mode := ph.modes[name]
	if glued {
		mode = asFragment
	}
	switch mode {
	case asFragment:
		text = "/*" + strings.Repeat("_", width-4) + "*/"
	case asName:
		text = "_" + strings.Repeat("0", max(width-1-len(digits), 0)) + digits
	case asList:
		text = "($" + strings.Repeat("0", max(width-3-len(digits), 0)) + digits + ")"
	case asAssignment:
		// the column part stays short so it barely affects the alignment of the others
		text = "_" + digits + "=$" + strings.Repeat("0", max(width-3-2*len(digits), 0)) + digits
	default:
		text = "$" + strings.Repeat("0", max(width-1-len(digits), 0)) + digits
	}
	if len(text) != width {
		return "", fmt.Errorf("placeholder :%s is too short to substitute", name)
	}
	ph.restores[text] = ":" + name
	return text, nil
}

// next mode to try for a placeholder the parser rejected, or false when none is left
func (ph *placeholders) escalate(name string) bool {
	switch ph.modes[name] {
	case asValue:
		ph.modes[name] = asFragment
		// a fragment needs room for /* and */
		if len(name)+1 < 4 {
			ph.modes[name] = asName
		}
		return true
	case asFragment:
		ph.modes[name] = asName
		return true
	case asName:
		// ($1) needs four characters, _1=$1 five
		if len(name)+1 >= 4 {
			ph.modes[name] = asList
			return true
		}
		fallthrough
	case asList:
		if len(name)+1 >= 5 {
			ph.modes[name] = asAssignment
			return true
		}
	}
	return false
}

// assignment returns the placeholder a set target stands in for, when the
// target is an assignment stand-in such as _1=$0001
func (ph *placeholders) assignment(target *pg.ResTarget) (string, bool) {
	param := target.Val.GetParamRef()
	if param == nil {
		return "", false
	}
	name, ok := ph.names[param.Number]
	if !ok || ph.modes[name] != asAssignment || target.Name != "_"+strconv.Itoa(int(param.Number)) {
		return "", false
	}
	return name, true
}

// leaked reports whether a value stand-in is still in printed text, which
// means a placeholder was printed as part of another token
func (ph *placeholders) leaked(text string) bool {
	for standIn := range ph.restores {
		if strings.HasPrefix(standIn, "$") && strings.Contains(text, standIn) {
			return true
		}
	}
	return false
}

// unwrap puts back placeholders whose stand-ins printed as more than one
// token: a list's parentheses and an assignment's column are dropped, leaving
// :name where the stand-in was
func (ph *placeholders) unwrap(text string) string {
	for name, mode := range ph.modes {
		placeholder := regexp.QuoteMeta(":" + name)
		var pattern *regexp.Regexp
		switch mode {
		case asList:
			pattern = regexp.MustCompile(`\(((?:` + markStart + `\d+` + markEnd + `)?)` + placeholder + `\)`)
		case asAssignment:
			number := strconv.Itoa(int(ph.numberFor(name)))
			pattern = regexp.MustCompile(`((?:` + markStart + `\d+` + markEnd + `)?)_` + number + ` *= *` + placeholder + `([^A-Za-z0-9_?!-]|$)`)
		default:
			continue
		}
		text = pattern.ReplaceAllString(text, "${1}:"+name+"${2}")
	}
	return text
}

// learn: \w is not enough here because stand-ins start with $ or _, so the class lists them.
var standInWord = regexp.MustCompile(`[$A-Za-z0-9_]+`)

// restore puts :name back wherever a stand-in appears as a whole word, such as
// in a printed identifier or a parser error message
func (ph *placeholders) restore(text string) string {
	if len(ph.restores) == 0 {
		return text
	}
	return standInWord.ReplaceAllStringFunc(text, func(word string) string {
		if name, ok := ph.restores[word]; ok {
			return name
		}
		return word
	})
}

func (ph *placeholders) numberFor(name string) int32 {
	if number, ok := ph.numbers[name]; ok {
		return number
	}
	number := ph.next
	ph.next++
	ph.numbers[name] = number
	ph.names[number] = name
	return number
}

// source holds the substituted text and its tokens, indexed by start offset
// learn: []*pg.ScanToken is a slice (a growable array view) of pointers to token structs. pg_query
// learn: generates these structs from libpg_query's protobuf schema. tokenAt is an index we build
// learn: so we can jump from a byte offset to its token without scanning the slice.
type source struct {
	orig    string
	text    string
	tokens  []*pg.ScanToken
	tokenAt map[int32]int
}

func newSource(orig, text string) (*source, error) {
	scan, err := pg.Scan(text)
	if err != nil {
		return nil, err
	}
	src := &source{orig: orig, text: text, tokens: scan.Tokens, tokenAt: map[int32]int{}}
	for index, token := range scan.Tokens {
		src.tokenAt[token.Start] = index
	}
	return src, nil
}

func isComment(token *pg.ScanToken) bool {
	return token.Token == pg.Token_SQL_COMMENT || token.Token == pg.Token_C_COMMENT
}

// tokenText returns the original text of the token starting at loc
// learn: returning (string, bool) is the same comma-ok idiom as map lookups. the parser reports a
// learn: negative number's location on the minus sign, so the minus is glued to the token after it.
func (src *source) tokenText(loc int32) (string, bool) {
	index, ok := src.tokenAt[loc]
	if !ok {
		return "", false
	}
	token := src.tokens[index]
	text := src.orig[token.Start:token.End]
	if token.Token == pg.Token_ASCII_45 && index+1 < len(src.tokens) {
		next := src.tokens[index+1]
		return "-" + src.orig[next.Start:next.End], true
	}
	return text, true
}

// stringAfter returns the first string constant token after loc
func (src *source) stringAfter(loc int32) (string, bool) {
	for _, token := range src.tokens {
		if token.Start > loc && token.Token == pg.Token_SCONST {
			return src.orig[token.Start:token.End], true
		}
	}
	return "", false
}

// ownLine reports whether only whitespace precedes pos on its line
// learn: indexing a string returns a byte, not a character. that is fine here because we only
// learn: compare against ascii bytes. single quotes are character literals ('\n'); double quotes
// learn: are strings.
func (src *source) ownLine(pos int32) bool {
	for index := int(pos) - 1; index >= 0; index-- {
		switch src.orig[index] {
		case '\n':
			return true
		case ' ', '\t', '\r':
			continue
		default:
			return false
		}
	}
	return true
}

// blankLineBetween reports whether the text between two offsets contains an empty line
func (src *source) blankLineBetween(from, to int32) bool {
	if from < 0 || to <= from {
		return false
	}
	return strings.Count(src.orig[from:to], "\n") >= 2
}

// lineCol converts a byte offset to a 1-based line and column
// learn: most string helpers live in the strings package as functions (strings.Count,
// learn: strings.LastIndex) rather than as methods on the string type.
func lineCol(text string, pos int) (int, int) {
	if pos > len(text) {
		pos = len(text)
	}
	before := text[:pos]
	line := strings.Count(before, "\n") + 1
	col := utf8.RuneCountInString(before[strings.LastIndex(before, "\n")+1:]) + 1
	return line, col
}

// typedLiteralTypes are built-in types a value placeholder may follow, as in
// `date :day` or `interval :span`. keyword types such as integer and
// timestamp parse as pg_catalog names and are always allowed.
var typedLiteralTypes = map[string]bool{
	"date": true, "text": true, "json": true, "jsonb": true, "uuid": true, "bytea": true,
	"inet": true, "cidr": true, "macaddr": true, "money": true, "xml": true, "timestamptz": true,
	"timetz": true, "int2": true, "int4": true, "int8": true, "float4": true, "float8": true, "bool": true,
}

// misreadPlaceholder finds a value placeholder the parser read as a typed
// literal after an ordinary name, as in `where active :filters`, which parses
// as a cast to a type called active. it returns the placeholder's offset, or -1.
func misreadPlaceholder(tree *pg.ParseResult, params *placeholders) int {
	found := -1
	var walk func(protoreflect.Message)
	walk = func(msg protoreflect.Message) {
		if cast, ok := msg.Interface().(*pg.TypeCast); ok && found < 0 {
			param := cast.Arg.GetParamRef()
			typ := cast.TypeName
			if param != nil && params.names[param.Number] != "" && typ.Location >= 0 && typ.Location < param.Location &&
				len(typ.Names) == 1 && !typedLiteralTypes[typ.Names[0].GetString_().Sval] {
				found = int(param.Location)
			}
		}
		msg.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
			switch {
			case field.IsList() && field.Kind() == protoreflect.MessageKind:
				list := value.List()
				for index := 0; index < list.Len(); index++ {
					walk(list.Get(index).Message())
				}
			case !field.IsList() && !field.IsMap() && field.Kind() == protoreflect.MessageKind:
				walk(value.Message())
			}
			return true
		})
	}
	walk(tree.ProtoReflect())
	return found
}

// continuesExpression lists tokens that, right after a closing parenthesis,
// mean the parenthesized group was only the start of a longer condition
var continuesExpression = map[pg.Token]bool{
	pg.Token_AND: true, pg.Token_OR: true, pg.Token_IS: true, pg.Token_IN_P: true,
	pg.Token_NOT: true, pg.Token_NOT_LA: true, pg.Token_LIKE: true, pg.Token_ILIKE: true,
	pg.Token_BETWEEN: true, pg.Token_SIMILAR: true, pg.Token_COLLATE: true, pg.Token_AT: true,
	pg.Token_ISNULL: true, pg.Token_NOTNULL: true, pg.Token_Op: true, pg.Token_TYPECAST: true,
	pg.Token_LESS_EQUALS: true, pg.Token_GREATER_EQUALS: true, pg.Token_NOT_EQUALS: true,
	pg.Token_ASCII_37: true, pg.Token_ASCII_42: true, pg.Token_ASCII_43: true, pg.Token_ASCII_45: true,
	pg.Token_ASCII_46: true, pg.Token_ASCII_47: true, pg.Token_ASCII_60: true, pg.Token_ASCII_61: true,
	pg.Token_ASCII_62: true, pg.Token_ASCII_91: true, pg.Token_ASCII_94: true,
}

// tokenIs reports whether the token starting at loc is kind
func (src *source) tokenIs(loc int32, kind pg.Token) bool {
	index, ok := src.tokenAt[loc]
	return ok && src.tokens[index].Token == kind
}

// joinWords returns the words the author wrote for the join whose right side
// starts at loc, such as "join" or "left outer join", lowercased, or "" when
// they cannot be found
func (src *source) joinWords(loc int32) string {
	index, ok := src.tokenAt[loc]
	if !ok {
		return ""
	}
	// step back over the parentheses and lateral in front of a subquery
	index--
	for index >= 0 && (isComment(src.tokens[index]) || src.tokens[index].Token == pg.Token_ASCII_40 || src.tokens[index].Token == pg.Token_LATERAL_P) {
		index--
	}
	if index < 0 || src.tokens[index].Token != pg.Token_JOIN {
		return ""
	}
	words := []string{"join"}
	for index--; index >= 0; index-- {
		token := src.tokens[index]
		switch token.Token {
		case pg.Token_NATURAL, pg.Token_INNER_P, pg.Token_LEFT, pg.Token_RIGHT, pg.Token_FULL, pg.Token_OUTER_P, pg.Token_CROSS:
			words = append([]string{strings.ToLower(src.orig[token.Start:token.End])}, words...)
			continue
		}
		if !isComment(token) {
			break
		}
	}
	return strings.Join(words, " ")
}

// endsItem lists the tokens that can follow an alias at the end of a select
// item or a from item
var endsItem = map[pg.Token]bool{
	pg.Token_ASCII_44: true, pg.Token_ASCII_41: true, pg.Token_ASCII_59: true,
	pg.Token_FROM: true, pg.Token_INTO: true, pg.Token_WHERE: true, pg.Token_GROUP_P: true,
	pg.Token_HAVING: true, pg.Token_ORDER: true, pg.Token_LIMIT: true, pg.Token_OFFSET: true,
	pg.Token_FETCH: true, pg.Token_FOR: true, pg.Token_WINDOW: true, pg.Token_UNION: true,
	pg.Token_INTERSECT: true, pg.Token_EXCEPT: true, pg.Token_RETURNING: true, pg.Token_ON: true,
	pg.Token_USING: true, pg.Token_JOIN: true, pg.Token_INNER_P: true, pg.Token_LEFT: true,
	pg.Token_RIGHT: true, pg.Token_FULL: true, pg.Token_CROSS: true, pg.Token_NATURAL: true,
	pg.Token_TABLESAMPLE: true, pg.Token_SET: true,
}

// writtenAs reports whether the author wrote as before the alias name of the
// item starting at loc. the alias is the name, at the item's own depth, that
// is followed by the end of the item, or by its column names when columns is
// set. ok is false when the alias is not found before the item ends.
func (src *source) writtenAs(loc int32, name string, columns bool) (as, ok bool) {
	index, found := src.tokenAt[loc]
	if !found {
		return false, false
	}
	depth := 0
	previous := -1
	for ; index < len(src.tokens); index++ {
		token := src.tokens[index]
		if isComment(token) {
			continue
		}
		if depth == 0 && src.names(token, name) {
			next := src.nextCode(index)
			if next < 0 || endsItem[src.tokens[next].Token] || columns && src.tokens[next].Token == pg.Token_ASCII_40 {
				return previous >= 0 && src.tokens[previous].Token == pg.Token_AS, true
			}
		}
		switch token.Token {
		case pg.Token_ASCII_40:
			depth++
		case pg.Token_ASCII_41:
			depth--
		case pg.Token_ASCII_44:
			if depth == 0 {
				return false, false
			}
		}
		if depth < 0 {
			return false, false
		}
		previous = index
	}
	return false, false
}

// names reports whether token is the name, written quoted or not
func (src *source) names(token *pg.ScanToken, name string) bool {
	text := src.orig[token.Start:token.End]
	if strings.HasPrefix(text, `"`) {
		return strings.ReplaceAll(strings.Trim(text, `"`), `""`, `"`) == name
	}
	return strings.ToLower(text) == name
}

// openParen returns the location of the parenthesis that encloses loc
func (src *source) openParen(loc int32) int32 {
	index, ok := src.tokenAt[loc]
	if !ok {
		return -1
	}
	depth := 0
	for index--; index >= 0; index-- {
		switch src.tokens[index].Token {
		case pg.Token_ASCII_41:
			depth++
		case pg.Token_ASCII_40:
			if depth == 0 {
				return src.tokens[index].Start
			}
			depth--
		}
	}
	return -1
}

// typeWords lists the keywords that spell built-in types
var typeWords = map[pg.Token]bool{
	pg.Token_INT_P: true, pg.Token_INTEGER: true, pg.Token_SMALLINT: true, pg.Token_BIGINT: true,
	pg.Token_REAL: true, pg.Token_FLOAT_P: true, pg.Token_DOUBLE_P: true, pg.Token_PRECISION: true,
	pg.Token_DECIMAL_P: true, pg.Token_DEC: true, pg.Token_NUMERIC: true, pg.Token_BOOLEAN_P: true,
	pg.Token_CHARACTER: true, pg.Token_CHAR_P: true, pg.Token_VARCHAR: true, pg.Token_VARYING: true,
	pg.Token_NATIONAL: true, pg.Token_NCHAR: true, pg.Token_BIT: true, pg.Token_TIMESTAMP: true,
	pg.Token_TIME: true, pg.Token_INTERVAL: true,
}

// typeSpelling returns how the author spelled the built-in type starting at
// loc, lowercased: the words before any modifiers, and a with or without time
// zone after them. ok is false for a qualified or unknown spelling.
func (src *source) typeSpelling(loc int32) (name, zone string, ok bool) {
	index, found := src.tokenAt[loc]
	if !found {
		return "", "", false
	}
	word := func(index int) string {
		return strings.ToLower(src.orig[src.tokens[index].Start:src.tokens[index].End])
	}
	// with time zone or without time zone at index, or ""
	timeZone := func(index int) (string, int) {
		if index < 0 || src.tokens[index].Token != pg.Token_WITH && src.tokens[index].Token != pg.Token_WITHOUT {
			return "", index
		}
		time := src.nextCode(index)
		if time < 0 || src.tokens[time].Token != pg.Token_TIME {
			return "", index
		}
		zone := src.nextCode(time)
		if zone < 0 || src.tokens[zone].Token != pg.Token_ZONE {
			return "", index
		}
		return word(index) + " time zone", src.nextCode(zone)
	}
	if !typeWords[src.tokens[index].Token] && src.tokens[index].Token != pg.Token_IDENT {
		return "", "", false
	}
	words := []string{word(index)}
	next := src.nextCode(index)
	for next >= 0 && typeWords[src.tokens[next].Token] {
		words = append(words, word(next))
		next = src.nextCode(next)
	}
	if next >= 0 && src.tokens[next].Token == pg.Token_ASCII_46 {
		return "", "", false
	}
	// with time zone follows the words, or the modifiers
	if zone, _ = timeZone(next); zone == "" && next >= 0 && src.tokens[next].Token == pg.Token_ASCII_40 {
		depth := 0
		for ; next >= 0; next = src.nextCode(next) {
			if src.tokens[next].Token == pg.Token_ASCII_40 {
				depth++
			} else if src.tokens[next].Token == pg.Token_ASCII_41 {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if next >= 0 {
			zone, _ = timeZone(src.nextCode(next))
		}
	}
	return strings.Join(words, " "), zone, true
}

// commaBefore finds the comma just before the token at loc, skipping
// comments, and reports whether it starts its line. ok is false when the
// token before is not a comma.
func (src *source) commaBefore(loc int32) (leading, ok bool) {
	index, found := src.tokenAt[loc]
	if !found {
		return false, false
	}
	for index--; index >= 0; index-- {
		token := src.tokens[index]
		if isComment(token) {
			continue
		}
		if token.Token != pg.Token_ASCII_44 {
			return false, false
		}
		return src.ownLine(token.Start), true
	}
	return false, false
}

// joinOn reports how the author wrote a join's on, given the earliest source
// offset inside its condition: whether on starts its own line, and whether
// one pair of parentheses wraps the whole condition
func (src *source) joinOn(condition int32) (ownLine, parens bool) {
	on := -1
	for index, token := range src.tokens {
		if token.Start >= condition {
			break
		}
		if token.Token == pg.Token_ON {
			on = index
		}
	}
	if on < 0 {
		return false, false
	}
	ownLine = src.ownLine(src.tokens[on].Start)
	next := src.nextCode(on)
	if next < 0 || src.tokens[next].Token != pg.Token_ASCII_40 {
		return ownLine, false
	}
	depth := 0
	for index := next; index < len(src.tokens); index++ {
		switch src.tokens[index].Token {
		case pg.Token_ASCII_40:
			depth++
		case pg.Token_ASCII_41:
			depth--
			if depth == 0 {
				after := src.nextCode(index)
				return ownLine, after < 0 || !continuesExpression[src.tokens[after].Token]
			}
		}
	}
	return ownLine, false
}

// nextCode returns the index of the first token after index that is not a
// comment, or -1
func (src *source) nextCode(index int) int {
	for next := index + 1; next < len(src.tokens); next++ {
		if !isComment(src.tokens[next]) {
			return next
		}
	}
	return -1
}

// isWordByte reports whether b can continue a name or number
func isWordByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

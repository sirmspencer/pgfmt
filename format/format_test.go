// learn: files ending in _test.go only compile under `go test`. being in package format, not
// learn: format_test, lets the tests call unexported functions like isComment.
package format

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	pg "github.com/pganalyze/pg_query_go/v6"
)

// learn: t.Helper() marks this as a helper, so a failure reports the caller's line instead of this
// learn: one. t.Fatal stops the current test immediately.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func caseDirs(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob("../testdata/cases/*")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no test cases found: %v", err)
	}
	return dirs
}

func formatOrFail(t *testing.T, src string) *Result {
	t.Helper()
	result, err := FormatResult(src)
	if err != nil {
		t.Fatalf("format failed: %v", err)
	}
	return result
}

func assertOutput(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("output mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// each case's input must format to its expected file
// learn: go test runs every function named TestXxx(t *testing.T). t.Run starts a named subtest, so
// learn: `go test ./format -run TestCases/03-joins` runs just one case. t.Errorf records a failure
// learn: and keeps going; t.Fatalf records it and stops that test.
func TestCases(t *testing.T) {
	for _, dir := range caseDirs(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			result := formatOrFail(t, readFile(t, filepath.Join(dir, "input.sql")))
			for _, skipped := range result.Skipped {
				t.Errorf("line %d left unformatted: %s", skipped.Line, skipped.Reason)
			}
			assertOutput(t, result.Output, readFile(t, filepath.Join(dir, "expected.sql")))
		})
	}
}

// formatting already formatted sql must not change it
func TestCasesAreStable(t *testing.T) {
	for _, dir := range caseDirs(t) {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			expected := readFile(t, filepath.Join(dir, "expected.sql"))
			assertOutput(t, formatOrFail(t, expected).Output, expected)
		})
	}
}

func countComments(t *testing.T, src string) int {
	t.Helper()
	scan, err := pg.Scan(src)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, token := range scan.Tokens {
		// --;; separators are kept on purpose
		if isComment(token) && !isSeparator(src[token.Start:token.End]) {
			count++
		}
	}
	return count
}

// no comment survives formatting
func TestNoCommentsInOutput(t *testing.T) {
	inputs := []string{
		"-- only a comment\n",
		"select 1; -- one\n-- two\nselect 2 /* three */;\n-- four\n",
		"select a, -- first\n  b -- second\nfrom t -- third\n-- fourth\n;\n",
		"select 1 /* multi\n   line */ from t;\n",
	}
	for _, dir := range caseDirs(t) {
		inputs = append(inputs, readFile(t, filepath.Join(dir, "input.sql")))
	}
	for _, input := range inputs {
		output := formatOrFail(t, input).Output
		if got := countComments(t, output); got != 0 {
			t.Errorf("output has %d comments\ninput:\n%s\noutput:\n%s", got, input, output)
		}
	}
}

// learn: a table-driven test: a slice of anonymous structs, one per case, then one loop that checks
// learn: them all. this is the usual style for go tests.
func TestPlaceholders(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"cast after placeholder", "select :id::int", "select :id::integer\n"},
		{"kebab case", "select * from t where a = :user-id", "select *\nfrom t\nwhere a = :user-id\n"},
		{"snake case", "select :example_key, :example_key::int, :example_key_2 from t", "select :example_key, :example_key::integer, :example_key_2\nfrom t\n"},
		{"snake case in a list", "select * from t where id in (:example_keys)", "select *\nfrom t\nwhere id in (:example_keys)\n"},
		{"kebab case with a number", "select :address-2", "select :address-2\n"},
		{"minus needs spaces", "select :limit - 1", "select :limit - 1\n"},
		{"inside a string", "select ':not_a_param'", "select ':not_a_param'\n"},
		{"inside a comment", "-- uses :id\nselect :id", "select :id\n"},
		{"array slice", "select tags[1:2] from t", "select tags[1:2]\nfrom t\n"},
		{"repeated name", "select :a, :a", "select :a, :a\n"},
		{"mixed with numbered params", "select $1, :name", "select $1, :name\n"},
		{"keyword as name", "select * from t limit :limit offset :offset", "select *\nfrom t\nlimit :limit\noffset :offset\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertOutput(t, formatOrFail(t, test.input).Output, test.want)
		})
	}
}

func TestStatementsWithoutSemicolons(t *testing.T) {
	assertOutput(t, formatOrFail(t, "SELECT id FROM users").Output, "select id\nfrom users\n")
}

func TestCommentLinesLeaveNoBlankLines(t *testing.T) {
	input := "-- file header\n\n-- query comment\nselect 1;\n\n\n-- footer\nselect 2;\n-- end\n"
	want := "select 1;\n\nselect 2;\n"
	assertOutput(t, formatOrFail(t, input).Output, want)
}

func TestUnsupportedStatementIsKept(t *testing.T) {
	input := "SELECT a FROM t;\nVACUUM   ANALYZE t;\nselect b from t\n"
	result := formatOrFail(t, input)
	assertOutput(t, result.Output, "select a\nfrom t;\n\nvacuum analyze t;\n\nselect b\nfrom t\n")
	if len(result.Skipped) != 1 || result.Skipped[0].Line != 2 {
		t.Errorf("skipped = %+v, want one statement on line 2", result.Skipped)
	}
}

func TestUnsupportedExpressionIsKept(t *testing.T) {
	input := "select x from t where name similar to 'a%' -- removed\n;"
	result := formatOrFail(t, input)
	assertOutput(t, result.Output, "select x from t where name similar to 'a%';\n")
	if len(result.Skipped) != 1 {
		t.Errorf("skipped = %+v, want one", result.Skipped)
	}
}

func TestSyntaxError(t *testing.T) {
	_, err := Format("select 1;\nselect from where;\n")
	var syntax *SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("error = %v, want a syntax error", err)
	}
	if syntax.Line != 2 {
		t.Errorf("line = %d, want 2", syntax.Line)
	}
}

func TestPrecedenceIsKept(t *testing.T) {
	tests := []struct{ input, want string }{
		{"select a - (b - c)", "select a - (b - c)\n"},
		{"select (a + b) * c", "select (a + b) * c\n"},
		{"select a * b + c", "select a * b + c\n"},
		{"select (-1)::int", "select (-1)::integer\n"},
		{"select - (-x)", "select -(-x)\n"},
		{"select not (a = b)", "select not (a = b)\n"},
		{"select (a or b) and c", "select (a or b) and c\n"},
		{"select a or b and c", "select a or (b and c)\n"},
		{"select (a = b) is true", "select a = b is true\n"},
		{"select a = (b is true)", "select a = (b is true)\n"},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			assertOutput(t, formatOrFail(t, test.input).Output, test.want)
		})
	}
}

func TestQuotedNames(t *testing.T) {
	tests := []struct{ input, want string }{
		{`select "user".id from "user"`, "select \"user\".id\nfrom \"user\"\n"},
		{`select "left"("x"), "left".id from "left"`, "select left(x), \"left\".id\nfrom \"left\"\n"},
		{`select 1 as "order", 2 as "Two"`, "select 1 as order, 2 as \"Two\"\n"},
		{`select "Mixed" from t`, "select \"Mixed\"\nfrom t\n"},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			assertOutput(t, formatOrFail(t, test.input).Output, test.want)
		})
	}
}

func TestStringLiteralsAreUntouched(t *testing.T) {
	input := "select E'a\\nb', $tag$it's\n  raw$tag$, 'multi\n  line' from t"
	output := formatOrFail(t, input).Output
	for _, literal := range []string{`E'a\nb'`, "$tag$it's\n  raw$tag$", "'multi\n  line'"} {
		if !strings.Contains(output, literal) {
			t.Errorf("output lost literal %q:\n%s", literal, output)
		}
	}
}

func TestRestrictedSyntax(t *testing.T) {
	tests := []struct{ input, want string }{
		{"select (comp).a, (t.comp).b from t", "select (comp).a, (t.comp).b\nfrom t\n"},
		{`select "coalesce"(1), "extract"('a', b)`, "select \"coalesce\"(1), \"extract\"('a', b)\n"},
		{"create table t (a timestamp default (now() at time zone 'utc'), b int default -1)",
			"create table t (\n  a timestamp default (now() at time zone 'utc'),\n  b integer   default -1\n)\n"},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			result := formatOrFail(t, test.input)
			if len(result.Skipped) > 0 {
				t.Errorf("skipped: %+v", result.Skipped)
			}
			assertOutput(t, result.Output, test.want)
		})
	}
}

func TestFunctionBodyCase(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"plpgsql is lowercased and indented",
			"create function f() returns trigger language plpgsql as $fn$\nBEGIN\n  RAISE NOTICE 'Keep %', NEW.Id;\n  RETURN \"Quoted\";\nEND;\n$fn$",
			"create function f()\n  returns trigger\n  language plpgsql\nas $fn$\n  begin\n    raise notice 'Keep %', new.id;\n    return \"Quoted\";\n  end;\n$fn$\n"},
		{"shared indentation is replaced, nesting and strings are kept",
			"create function f() returns int as $$\n      BEGIN\n          RAISE NOTICE 'two\n   lines';\n\n          RETURN 1;\n      END;\n$$ language plpgsql",
			"create function f()\n  returns integer\n  language plpgsql\nas $$\n  begin\n      raise notice 'two\n   lines';\n\n      return 1;\n  end;\n$$\n"},
		{"single line sql is lowercased",
			"create function f() returns int language sql as $$ SELECT 1 $$",
			"create function f()\n  returns integer\n  language sql\nas $$ select 1 $$\n"},
		{"other languages are kept",
			"create function f() returns int language plpython3u as $$\nReturn 1\n$$",
			"create function f()\n  returns integer\n  language plpython3u\nas $$\nReturn 1\n$$\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := formatOrFail(t, test.input)
			if len(result.Skipped) > 0 {
				t.Errorf("skipped: %+v", result.Skipped)
			}
			assertOutput(t, result.Output, test.want)
		})
	}
}

func TestUnsupportedStatementCleanup(t *testing.T) {
	input := "COPY   Users (Id , Name)  FROM STDIN   WITH (FORMAT csv)\n   WHERE note = 'Keep  This' AND id = :User-Id ;"
	want := "copy users (id, name) from stdin with (format csv)\n   where note = 'Keep  This' and id = :User-Id;\n"
	result := formatOrFail(t, input)
	if len(result.Skipped) != 1 {
		t.Errorf("skipped = %+v, want one", result.Skipped)
	}
	assertOutput(t, result.Output, want)
}

func TestStrayCommas(t *testing.T) {
	tests := []struct {
		name, input, want string
		fixes             int
	}{
		{"trailing in select", "select a, b, from t", "select a, b\nfrom t\n", 1},
		{"trailing with leading commas", "select\n  a\n  , b\n  ,\nfrom t", "select a, b\nfrom t\n", 1},
		{"trailing in in list", "select a from t where id in (1, 2,)", "select a\nfrom t\nwhere id in (1, 2)\n", 1},
		{"trailing in insert", "insert into t (a, b,) values (1, 2,)", "insert into t (a, b)\nvalues (1, 2)\n", 2},
		{"trailing in function call", "select f(a, b,) from t", "select f(a, b)\nfrom t\n", 1},
		{"trailing in create table", "create table t (a int,)", "create table t (\n  a integer\n)\n", 1},
		{"trailing before order by", "select a from t group by a, order by a", "select a\nfrom t\ngroup by a\norder by a\n", 1},
		{"trailing before semicolon", "select a, b,;", "select a, b;\n", 1},
		{"doubled", "select a,, b from t", "select a, b\nfrom t\n", 1},
		{"leading", "select , a from t", "select a\nfrom t\n", 1},
		{"comma in a string is untouched", "select 'a,', b, from t", "select 'a,', b\nfrom t\n", 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := formatOrFail(t, test.input)
			assertOutput(t, result.Output, test.want)
			if len(result.Fixed) != test.fixes {
				t.Errorf("fixed %d commas, want %d: %+v", len(result.Fixed), test.fixes, result.Fixed)
			}
		})
	}
}

// a missing comma is a real error, and fixes found before it are still reported
func TestUnfixableErrorKeepsFixes(t *testing.T) {
	result, err := FormatResult("select a, from t;\nselect id email name from users;")
	var syntax *SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("error = %v, want a syntax error", err)
	}
	if syntax.Line != 2 || syntax.Column != 17 {
		t.Errorf("error at %d:%d, want 2:17", syntax.Line, syntax.Column)
	}
	if result == nil || len(result.Fixed) != 1 || result.Fixed[0].Line != 1 || result.Fixed[0].Column != 9 {
		t.Errorf("fixes = %+v, want one at 1:9", result)
	}
}

// columns count characters, not bytes
func TestSyntaxErrorColumnCountsCharacters(t *testing.T) {
	_, err := Format("select 'héllo' frm t")
	var syntax *SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("error = %v, want a syntax error", err)
	}
	if syntax.Column != 20 {
		t.Errorf("column = %d, want 20", syntax.Column)
	}
}

func TestPlaceholderReadings(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"value", "select * from t where id = :id", "select *\nfrom t\nwhere id = :id\n"},
		{"fragment on its own line", "select * from t\nwhere a = 1\n:filters\norder by a", "select *\nfrom t\nwhere a = 1\n:filters\norder by a\n"},
		{"fragment after a name", "select * from t where active :more", "select *\nfrom t\nwhere active :more\n"},
		{"fragment at the end", "select * from t :where-clause", "select *\nfrom t :where-clause\n"},
		{"name", "select * from :table-name", "select *\nfrom :table-name\n"},
		{"snake case fragment", "select * from t\nwhere a = :example_key\n:example_filter_clause", "select *\nfrom t\nwhere a = :example_key\n:example_filter_clause\n"},
		{"snake case name", "select * from :example_table", "select *\nfrom :example_table\n"},
		{"typed literal on a built-in type stays a value", "select date :day", "select date :day\n"},
		{"typed literal keeps its form", "select :day::date, interval :age", "select :day::date, interval :age\n"},
		{"row list after values", "insert into t (a, b) values :rows", "insert into t (a, b)\nvalues :rows\n"},
		{"list after in", "select * from t where id in :ids and (a, b) in :pairs", "select *\nfrom t\nwhere\n  id in :ids\n  and (a, b) in :pairs\n"},
		{"assignments", "update t set :assignments where id = 1", "update t\nset :assignments\nwhere id = 1\n"},
		{"more assignments", "update t set a = 1, :more-assignments where id = 1", "update t\nset\n  a = 1,\n  :more-assignments\nwhere id = 1\n"},
		{"array elements", "select * from t where tags @> array[:tag, :other] and x[1:n] = x[:n]", "select *\nfrom t\nwhere\n  tags @> array[:tag, :other]\n  and x[1:n] = x[:n]\n"},
		{"name after a dot", "select t.:column from t", "select t.:column\nfrom t\n"},
		{"fragment stays between its words", "insert into t (a) values (1) on conflict :conflict-target do nothing", "insert into t (a)\nvalues (1)\non conflict :conflict-target do nothing\n"},
		{"fragments stay before union", "select * from t\nwhere a = 1\nand :name-field :operation :names\n\nunion all\n\nselect * from u", "select *\nfrom t\nwhere\n  a = 1\n  and :name-field :operation :names\n\nunion all\n\nselect *\nfrom u\n"},
		{"fragment stays inside its parentheses", "with x as (\nselect * from t\nwhere a = :a\n      :more-filter\n)\nselect * from x", "with x as (\n  select *\n  from t\n  where a = :a\n  :more-filter\n)\nselect *\nfrom x\n"},
		{"fragments at the end without a semicolon", "select * from t where il.job_id :job_operator :job_id", "select *\nfrom t\nwhere il.job_id :job_operator :job_id\n"},
		{"fragment glued to a word", "select g.id, count(*) from t group by g.name, g.id:region_group_by", "select g.id, count(*)\nfrom t\ngroup by g.name, g.id:region_group_by\n"},
		{"fragment before a function call", "select g.name,\n  :region_select\n  count(t.id) as total\nfrom t", "select\n  g.name,\n  :region_select\n  count(t.id) as total\nfrom t\n"},
		{"fragment moved to the matching occurrence", "with x as (select count(t.id) from t group by g.name, g.id:region_group_by) select * from x", "with x as (\n  select count(t.id)\n  from t\n  group by g.name, g.id:region_group_by\n)\nselect *\nfrom x\n"},
		{"fragment inside a list", "select * from t order by a :direction, b", "select *\nfrom t\norder by\n  a :direction,\n  b\n"},
		{"clojure keyword characters", "select * from t where a = :ok? and b = :force!", "select *\nfrom t\nwhere\n  a = :ok?\n  and b = :force!\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := formatOrFail(t, test.input)
			if len(result.Skipped) > 0 {
				t.Errorf("skipped: %+v", result.Skipped)
			}
			assertOutput(t, result.Output, test.want)
		})
	}
}

// error messages name the placeholder, not its stand-in
func TestPlaceholderErrorMessage(t *testing.T) {
	_, err := Format("select * from t where a = 1 :ab")
	var syntax *SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("error = %v, want a syntax error", err)
	}
	if syntax.Message != `syntax error at or near ":ab"` {
		t.Errorf("message = %q", syntax.Message)
	}
}

func TestSelectList(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"three items stay inline", "select id, name, email from users", "select id, name, email\nfrom users\n"},
		{"four items break", "select id, name, email, phone from users", "select\n  id,\n  name,\n  email,\n  phone\nfrom users\n"},
		{"a multi-line item breaks", "select id, case when a then 1 end as b from t", "select\n  id,\n  case\n    when a then 1\n  end as b\nfrom t\n"},
		{"comments between items are removed", "select id, -- key\n name from t", "select id, name\nfrom t\n"},
		{"distinct", "select distinct a, b from t", "select distinct a, b\nfrom t\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertOutput(t, formatOrFail(t, test.input).Output, test.want)
		})
	}
}

func TestOtherListsFollowTheListsRule(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"index columns", "create index i on t (a, b, c, d)", "create index i on t (\n  a,\n  b,\n  c,\n  d\n)\n"},
		{"short index columns", "create index i on t (a, b, c)", "create index i on t (a, b, c)\n"},
		{"join using", "select 1 from a inner join b using (w, x, y, z)", "select 1\nfrom a\ninner join b\n  using (\n    w,\n    x,\n    y,\n    z\n  )\n"},
		{"conflict target", "insert into t (a) values (1) on conflict (a, b, c, d) do nothing", "insert into t (a)\nvalues (1)\non conflict (\n  a,\n  b,\n  c,\n  d\n) do nothing\n"},
		{"drop", "drop table a, b, c, d", "drop table\n  a,\n  b,\n  c,\n  d\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertOutput(t, formatOrFail(t, test.input).Output, test.want)
		})
	}
}

func TestCommentsAreRemoved(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"line and block comments", "-- header\nselect id, -- key\n  email /* contact */ from users; -- trailing\n-- footer\n",
			"select id, email\nfrom users;\n"},
		{"placeholders are kept", "select * from t\nwhere a = :a\n:filters -- note\n", "select *\nfrom t\nwhere a = :a\n:filters\n"},
		{"strings that look like comments are kept", "select '-- not a comment', '/* nor */'", "select '-- not a comment', '/* nor */'\n"},
		{"function bodies", "create function f() returns int language plpgsql as $$\nbegin\n  -- gone\n  return 1; /* gone */\nend;\n$$",
			"create function f()\n  returns integer\n  language plpgsql\nas $$\n  begin\n    return 1;\n  end;\n$$\n"},
		{"unsupported statements", "VACUUM users -- why\n;", "vacuum users;\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertOutput(t, formatOrFail(t, test.input).Output, test.want)
		})
	}
}

// nest builds depth levels of a pattern, where %s marks where the next level goes
func nest(pattern, innermost string, depth int) string {
	text := innermost
	for level := 0; level < depth; level++ {
		text = strings.ReplaceAll(pattern, "%d", strconv.Itoa(level))
		text = strings.Replace(text, "%s", innermost, 1)
		innermost = text
	}
	return text
}

// very deep structures format without being skipped, keep their meaning
// (checked by the formatter itself), and format the same way twice
func TestDeepNesting(t *testing.T) {
	tests := []struct {
		name string
		sql  string
	}{
		{"scalar subqueries", "select " + nest("(select %s from t%d)", "1", 30)},
		{"subqueries in from", "select * from " + nest("(select * from %s) as s%d", "base", 30)},
		{"in subqueries", "select id from t where id in " + nest("(select id from t%d where id in %s)", "(1, 2)", 25)},
		{"boolean groups", "select 1 from t where " + nest("a%d = %d and (b%d = %d or (%s))", "c = 0", 30)},
		{"function calls", "select " + nest("f%d(%s)", "x", 40)},
		{"arithmetic", "select " + nest("((%s + a%d) * 2)", "1", 40)},
		{"case expressions", "select " + nest("case when a%d then %s else %d end", "0", 20)},
		{"ctes in subqueries", "select * from " + nest("(with c%d as (select * from %s) select * from c%d) as s%d", "base", 12)},
		{"long lists inside lists", "select " + nest("coalesce(a%d, b%d, c%d, %s)", "d", 15)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// work that repeats at every level grows exponentially, so a slow run means a regression
			started := time.Now()
			result := formatOrFail(t, test.sql)
			if elapsed := time.Since(started); elapsed > 2*time.Second {
				t.Errorf("formatting took %s", elapsed)
			}
			for _, skipped := range result.Skipped {
				t.Fatalf("left unformatted: %s", skipped.Reason)
			}
			again := formatOrFail(t, result.Output)
			if again.Output != result.Output {
				t.Errorf("formatting twice changed the output")
			}
		})
	}
}

func TestSQLSyntaxFunctions(t *testing.T) {
	input := "select trim(a), trim(both 'x' from a), trim(leading from a), substring(a from 2 for 3), position('b' in a) from t"
	want := "select\n  trim(a),\n  trim(both 'x' from a),\n  trim(leading from a),\n  substring(a from 2 for 3),\n  position('b' in a)\nfrom t\n"
	result := formatOrFail(t, input)
	if len(result.Skipped) > 0 {
		t.Errorf("skipped: %+v", result.Skipped)
	}
	assertOutput(t, result.Output, want)
}

func TestSettings(t *testing.T) {
	with := func(change func(*Options)) Options {
		opts := DefaultOptions()
		change(&opts)
		return opts
	}
	tests := []struct {
		name        string
		opts        Options
		input, want string
	}{
		{"indent", with(func(o *Options) { o.Indent = 4 }), "select a, b, c, d from t", "select\n    a,\n    b,\n    c,\n    d\nfrom t\n"},
		{"clause list limit", with(func(o *Options) { o.ClauseListLimit = 1 }), "select a, b from t order by a, b", "select\n  a,\n  b\nfrom t\norder by\n  a,\n  b\n"},
		{"clause limit leaves parentheses alone", with(func(o *Options) { o.ClauseListLimit = 1 }), "select f(a, b)", "select f(a, b)\n"},
		{"paren list limit", with(func(o *Options) { o.ParenListLimit = 5 }), "select f(a, b, c, d, e) where x in (1, 2, 3, 4, 5, 6)", "select f(a, b, c, d, e)\nwhere x in (\n  1,\n  2,\n  3,\n  4,\n  5,\n  6\n)\n"},
		{"paren limit leaves clauses alone", with(func(o *Options) { o.ParenListLimit = 1 }), "select a, b from t", "select a, b\nfrom t\n"},
		{"keep comments", with(func(o *Options) { o.KeepComments = true }), "-- note\nselect a, -- first\n  b from t", "-- note\nselect\n  a, -- first\n  b\nfrom t\n"},
		{"clause list limit 0 splits a single item", with(func(o *Options) { o.ClauseListLimit = 0 }), "select id from t group by id order by id",
			"select\n  id\nfrom t\ngroup by\n  id\norder by\n  id\n"},
		{"clause list limit 0 splits every column list", with(func(o *Options) { o.ClauseListLimit = 0 }), "insert into t (a) values (1) returning a, b",
			"insert into t (a)\nvalues (1)\nreturning\n  a,\n  b\n"},
		{"paren list limit 0 splits a single argument", with(func(o *Options) { o.ParenListLimit = 0 }), "select f(a), now() from t where x in (1)",
			"select\n  f(\n    a\n  ),\n  now()\nfrom t\nwhere x in (\n  1\n)\n"},
		{"no alignment", with(func(o *Options) { o.Align = false }), "update t set a = 1, longer = 2", "update t\nset\n  a = 1,\n  longer = 2\n"},
		{"join on the same line", with(func(o *Options) { o.SingleJoinOn = "same-line" }), "select * from a join b\n  on b.id = a.id", "select *\nfrom a\ninner join b on b.id = a.id\n"},
		{"join on a new line", with(func(o *Options) { o.SingleJoinOn = "new-line" }), "select * from a join b on (b.id = a.id and b.x)", "select *\nfrom a\ninner join b\n  on (\n    b.id = a.id\n    and b.x\n  )\n"},
		{"join parens added", with(func(o *Options) { o.JoinParens = "parens" }), "select * from a join b on b.id = a.id join c on c.id = b.id and c.x", "select *\nfrom a\ninner join b on (b.id = a.id)\ninner join c on (\n  c.id = b.id\n  and c.x\n)\n"},
		{"leading commas", with(func(o *Options) { o.Commas = "leading" }), "with a as (select 1), b as (select 2) select w, x, y, z from a where q in (1, 2, 3, 4)",
			"with a as (\n  select 1\n)\n, b as (\n  select 2\n)\nselect\n  w\n  , x\n  , y\n  , z\nfrom a\nwhere q in (\n  1\n  , 2\n  , 3\n  , 4\n)\n"},
		{"trailing commas", with(func(o *Options) { o.Commas = "trailing" }), "select w\n, x\n, y\n, z from t", "select\n  w,\n  x,\n  y,\n  z\nfrom t\n"},
		{"leading commas keep alignment", with(func(o *Options) { o.Commas = "leading" }), "create table t (id integer, name text)", "create table t (\n  id   integer\n  , name text\n)\n"},
		{"leading commas keep comments", with(func(o *Options) { o.Commas = "leading"; o.KeepComments = true }), "select w, -- first\n x, y, z from t",
			"select\n  w -- first\n  , x\n  , y\n  , z\nfrom t\n"},
		{"join parens removed", with(func(o *Options) { o.JoinParens = "no-parens" }), "select * from a join b on (b.id = a.id) join c on (c.id = b.id and c.x)", "select *\nfrom a\ninner join b on b.id = a.id\ninner join c\n  on c.id = b.id\n  and c.x\n"},
		{"no blank lines around set operators", with(func(o *Options) { o.BlankLinesAroundSetOperators = false }), "select 1 union select 2", "select 1\nunion\nselect 2\n"},
		{"comments off", with(func(o *Options) { o.Disable = []string{"comments"} }), "-- note\nselect 1", "-- note\nselect 1\n"},
		{"alignment off", with(func(o *Options) { o.Disable = []string{"alignment"} }), "update t set a = 1, longer = 2", "update t\nset\n  a = 1,\n  longer = 2\n"},
		{"set operations off", with(func(o *Options) { o.Disable = []string{"set-operations"} }), "select 1 union select 2", "select 1\nunion\nselect 2\n"},
		{"commas off", with(func(o *Options) { o.Commas = "trailing"; o.Disable = []string{"commas"} }), "select w\n, x\n, y\n, z from t", "select\n  w\n  , x\n  , y\n  , z\nfrom t\n"},
		{"enable nothing", with(func(o *Options) { o.Enable = []string{} }), "-- note\nupdate t set a = 1, longer = 2", "-- note\nupdate t\nset\n  a = 1,\n  longer = 2\n"},
		{"enable only alignment", with(func(o *Options) { o.Enable = []string{"alignment"} }), "-- note\nupdate t set a = 1, longer = 2", "-- note\nupdate t\nset\n  a      = 1,\n  longer = 2\n"},
		{"casts off", with(func(o *Options) { o.Disable = []string{"casts"} }), "select cast(a as int), b::text, date '2020-01-01', '1 day'::interval", "select\n  cast(a as integer),\n  b::text,\n  date '2020-01-01',\n  '1 day'::interval\n"},
		{"operators off", with(func(o *Options) { o.Disable = []string{"operators"} }), "select * from t where a != 1 and b <> 2", "select *\nfrom t\nwhere\n  a != 1\n  and b <> 2\n"},
		{"join keywords off", with(func(o *Options) { o.Disable = []string{"join-keywords"} }), "select * from a join b on b.id = a.id left outer join c on c.id = a.id", "select *\nfrom a\njoin b on b.id = a.id\nleft outer join c on c.id = a.id\n"},
		{"aliases off", with(func(o *Options) { o.Disable = []string{"aliases"} }), "select t.b b, t.c as c from things t join (select 1) as s on true", "select t.b b, t.c as c\nfrom things t\ninner join (\n  select 1\n) as s on true\n"},
		{"type names off", with(func(o *Options) { o.Disable = []string{"type-names"} }), "create table t (a int4, b character varying(20), c timestamp(3) with time zone, d text)", "create table t (\n  a int4,\n  b character varying(20),\n  c timestamp(3) with time zone,\n  d text\n)\n"},
		{"statement separation off", with(func(o *Options) { o.Disable = []string{"statement-separation"} }), "select 1; select 2;\n\n\nselect 3;", "select 1;\nselect 2;\n\n\nselect 3;\n"},
		{"keyword case off", with(func(o *Options) { o.Disable = []string{"keyword-case"} }), "SELECT a FROM t t1 WHERE b IS NULL", "SELECT a\nFROM t AS t1\nWHERE b IS null\n"},
		{"identifier case off", with(func(o *Options) { o.Disable = []string{"identifier-case"} }), "select u.UserId, Name from Users u", "select u.UserId, name\nfrom Users as u\n"},
		{"function and type case off", with(func(o *Options) { o.Disable = []string{"function-and-type-case", "literal-case"} }), "select COALESCE(a, NULL), Now(), x::INTEGER, TRUE", "select\n  COALESCE(a, NULL),\n  Now(),\n  x::INTEGER,\n  TRUE\n"},
		{"quoting off", with(func(o *Options) { o.Disable = []string{"quoting"} }), "select \"plain\", \"Mixed\" from \"users\"", "select \"plain\", \"Mixed\"\nfrom \"users\"\n"},
		{"quoting off quotes qualified names", with(func(o *Options) { o.Disable = []string{"quoting"} }), "select t.\"key\" from t order by t.\"key\" limit 1", "select t.\"key\"\nfrom t\norder by t.\"key\"\nlimit 1\n"},
		{"quoting off keeps quotes on names, not keywords", with(func(o *Options) { o.Disable = []string{"quoting"} }), "create table t (\"plain\" text, \"key\" text, primary key (\"plain\"))",
			"create table t (\n  \"plain\" text,\n  \"key\"   text,\n  primary key (\"plain\")\n)\n"},
		{"indent in function bodies", with(func(o *Options) { o.Indent = 4 }), "create function f() returns int language sql as $$\nselect a, b, c, d from t\n$$",
			"create function f()\n    returns integer\n    language sql\nas $$\n    select\n        a,\n        b,\n        c,\n        d\n    from t\n$$\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := FormatResultWith(test.input, test.opts)
			if err != nil {
				t.Fatal(err)
			}
			assertOutput(t, result.Output, test.want)
			again, err := FormatResultWith(result.Output, test.opts)
			if err != nil || again.Output != result.Output {
				t.Errorf("formatting twice changed the output")
			}
		})
	}
}

func TestParseOptions(t *testing.T) {
	opts, err := ParseOptions([]byte(`{"indent": 4, "keepComments": true}`))
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultOptions()
	want.Indent, want.KeepComments = 4, true
	if !reflect.DeepEqual(opts, want) {
		t.Errorf("options = %+v, want %+v", opts, want)
	}
	if opts, err := ParseOptions([]byte(`{}`)); err != nil || !reflect.DeepEqual(opts, DefaultOptions()) {
		t.Errorf("empty settings = %+v, %v, want the defaults", opts, err)
	}
	for _, bad := range []string{`{"indnet": 4}`, `{"indent": 0}`, `{"indent": 9}`, `{"clauseListLimit": -1}`, `{"parenListLimit": -1}`, `{"singleJoinOn": "inline"}`, `{"joinParens": "always"}`, `{"commas": "both"}`, `{"disable": ["indentation"]}`, `{"enable": ["nope"]}`, `{"enable": [], "disable": []}`, `{"align": "yes"}`, `not json`} {
		if _, err := ParseOptions([]byte(bad)); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func TestRepairsOff(t *testing.T) {
	for rule, input := range map[string]string{
		"stray-commas":       "select a, from t",
		"missing-semicolons": "select 1\nselect 2",
	} {
		opts := DefaultOptions()
		opts.Disable = []string{rule}
		if _, err := FormatResultWith(input, opts); err == nil {
			t.Errorf("%s off: %q was repaired", rule, input)
		}
		if _, err := FormatResultWith(input, DefaultOptions()); err != nil {
			t.Errorf("%s on: %q was not repaired: %v", rule, input, err)
		}
	}
}

func TestRuleSelectionLayers(t *testing.T) {
	base, err := ParseOptions([]byte(`{"disable": ["comments"]}`))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := ParseOptionsOver(base, []byte(`{"indent": 4}`))
	if err != nil || !reflect.DeepEqual(kept.Disable, []string{"comments"}) {
		t.Errorf("a file without enable or disable changed the rules: %v, %v", kept.Disable, err)
	}
	replaced, err := ParseOptionsOver(base, []byte(`{"enable": ["commas"]}`))
	if err != nil || replaced.Disable != nil || !reflect.DeepEqual(replaced.Enable, []string{"commas"}) {
		t.Errorf("enable did not replace disable: %+v, %v", replaced, err)
	}
}

func TestMigrationSeparators(t *testing.T) {
	input := "DROP TABLE a;\n--;;\n\nDROP TABLE b;\n--;;\nDROP TABLE c;\n"
	want := "drop table a;\n--;;\ndrop table b;\n--;;\ndrop table c;\n"
	assertOutput(t, formatOrFail(t, input).Output, want)
	keep := DefaultOptions()
	keep.KeepComments = true
	result, err := FormatResultWith(input, keep)
	if err != nil {
		t.Fatal(err)
	}
	assertOutput(t, result.Output, want)
}

func TestMissingSemicolons(t *testing.T) {
	tests := []struct {
		name, input, want string
		fixes             int
	}{
		{"between two statements", "select a from t\nselect b from u", "select a\nfrom t;\n\nselect b\nfrom u\n", 1},
		{"between several statements", "select 1\n\nselect 2\nupdate t set a = 1;", "select 1;\n\nselect 2;\n\nupdate t\nset a = 1;\n", 2},
		{"a keyword first read as an alias", "select id from orders\ndelete from sessions", "select id\nfrom orders;\n\ndelete from sessions\n", 1},
		{"after a comment", "select 1 -- one\nselect 2", "select 1;\n\nselect 2\n", 1},
		{"a single statement is unchanged", "select a from t", "select a\nfrom t\n", 0},
		{"insert from a select is one statement", "insert into t\nselect * from s", "insert into t\nselect *\nfrom s\n", 0},
		{"a view's query is one statement", "create view v as\nselect 1", "create view v as\nselect 1\n", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := formatOrFail(t, test.input)
			assertOutput(t, result.Output, test.want)
			if len(result.Fixed) != test.fixes {
				t.Errorf("fixed %d, want %d: %+v", len(result.Fixed), test.fixes, result.Fixed)
			}
		})
	}
	// a statement keyword that is not at the start of a line, or inside
	// parentheses, is not a missing semicolon
	for _, input := range []string{"select 1 select 2", "select a from (select 1\nselect 2) s", "select a from t\nwhere"} {
		if _, err := Format(input); err == nil {
			t.Errorf("%q: no error", input)
		}
	}
}

func TestMigrations(t *testing.T) {
	opts := DefaultOptions().ForPath("/repo/db/migrations/001-init.up.sql")
	input := "DROP TABLE a\nDROP TABLE b;\n--;;\nCREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ select 1; select 2 $$"
	want := "drop table a;\n--;;\ndrop table b;\n--;;\ncreate function f()\n  returns integer\n  language sql\nas $$\n  select 1;\n\n  select 2\n$$;\n"
	result, err := FormatResultWith(input, opts)
	if err != nil {
		t.Fatal(err)
	}
	assertOutput(t, result.Output, want)

	paths := []struct {
		path  string
		match bool
	}{
		{"/repo/db/migrations/001.sql", true},
		{"/repo/Migrations/001.sql", true},
		{"/repo/sql/add_migration_table.sql", true},
		{"/repo/sql/queries/users.sql", false},
	}
	for _, test := range paths {
		if got := DefaultOptions().ForPath(test.path).migration; got != test.match {
			t.Errorf("%s: migration %v, want %v", test.path, got, test.match)
		}
	}
	custom := DefaultOptions()
	custom.MigrationPaths = []string{"repo/migrations/sql"}
	if !custom.ForPath("/home/me/repo/migrations/sql/001.sql").migration || custom.ForPath("/home/me/db/migrations/001.sql").migration {
		t.Errorf("custom migration paths did not match as expected")
	}
	off := DefaultOptions()
	off.MigrationPaths = nil
	if off.ForPath("/repo/migrations/001.sql").migration {
		t.Errorf("an empty list still matched")
	}
}

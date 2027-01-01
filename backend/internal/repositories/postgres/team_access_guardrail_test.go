package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// This file guards the two repository-wide invariants that are enforced by
// convention rather than by the type system:
//
//  1. The team access-control predicates — the row-level tenant-isolation
//     boundaries — are hand-copied as raw static SQL across many repositories.
//     TestTeamAccessPredicatesAreCanonical extracts every
//     `EXISTS (SELECT 1 FROM teams|team_members|team_shares ...)` subexpression
//     from the package sources and asserts each one matches either the
//     canonical member form or the canonical share-reader form (see the helpers
//     in sql.go), AND asserts that the share-reader form never appears in a
//     mutating statement (INSERT, UPDATE, DELETE, or SELECT ... FOR UPDATE) or
//     a mutating squirrel builder.
//  2. Postgres error mapping goes through the sql.go helpers:
//     no inline "23505"/"23503" SQLSTATE literals and no direct
//     `== sql.ErrNoRows` comparisons outside sql.go.
//
// NON-GOALS — this guardrail is a lexical shape gate, not a semantic one:
//   - It cannot verify the correlation target is the RIGHT outer column; any
//     qualified column reference (outside the subquery's own tables) normalizes
//     to `:team` and passes.
//   - `%s` template slots normalize like bound placeholders, so it cannot
//     detect string-interpolated values inside a predicate.
//   - Predicates assembled by concatenating non-constant parts are invisible
//     to extraction; the predicate-count floors are the only backstop.

// Canonical normalized forms of the tenant-isolation predicates. `:p` stands
// for any bound parameter and `:team` for the team-ID comparand (a bound
// parameter or a row-correlated column reference of the outer query).
const (
	canonicalMemberExists = "exists (select 1 from team_members where team_id = :team and user_id = :p)"

	canonicalShareReaderExists = "exists (select 1 from team_shares ts " +
		"join teams st on st.id = ts.source_team_id and not st.is_personal " +
		"join organizations so on so.id = ts.organization_id and so.status <> 'suspended' " +
		"join team_members stm on stm.organization_id = ts.organization_id " +
		"and (ts.target_team_id is null or stm.team_id = ts.target_team_id) " +
		"where ts.source_team_id = :team and stm.user_id = :p)"
)

// teamAccessAllowlist lists normalized predicates, keyed by file name, that
// are intentionally allowed to diverge from the canonical forms. Every entry
// must carry a justification. Keep this list empty unless a predicate is
// genuinely not a tenant-isolation check (or is a documented finding awaiting
// its own fix).
var teamAccessAllowlist = map[string][]string{
	// Not an access check: the account purge (#1748) waits until the
	// workspace purge has deleted the user's private workspace.
	"account_purge.go": {"exists (select 1 from teams where owner_id = u.id and is_personal)"},
	// Not an access check: MoveTeam (#1705) refuses to move a team that still
	// participates in any active share as source or target.
	"team_move.go": {"exists (select 1 from team_shares where source_team_id = :p or target_team_id = :p)"},
}

// extractedPredicate is one EXISTS-on-teams/team_members/team_shares
// subexpression found in a SQL string literal of a non-test package source file.
type extractedPredicate struct {
	file         string
	line         int // approximate: line of the enclosing string literal
	table        string
	raw          string
	enclosingSQL string
}

func TestTeamAccessPredicatesAreCanonical(t *testing.T) {
	preds := extractTeamAccessPredicates(t)

	// The predicate is copied dozens of times; a COLLAPSE of this count means the
	// extraction broke, not that the copies disappeared. It is a health check on
	// the extractor (a broken one returns ~0), never a freeze on the count.
	//
	// The floor moves down as epic #220 lands: decision D3 deliberately removes
	// role/ownership predicates from write queries, and where a whole
	// authorization pre-check disappears its EXISTS subexpressions go with it.
	// #235/#236/#237 took it from ~102 to just over 90, and dropping the ownership
	// half of every predicate (#1746) to 48. Lower it again when a slice
	// legitimately removes more; do NOT raise it to pin a number.
	require.GreaterOrEqual(t, len(preds), 40,
		"team-access predicate extraction found suspiciously few predicates; extraction is likely broken")

	allowed := map[string]map[string]bool{}
	for file, entries := range teamAccessAllowlist {
		allowed[file] = map[string]bool{}
		for _, e := range entries {
			allowed[file][e] = true
		}
	}

	memberChecked := 0
	shareChecked := 0
	for _, p := range preds {
		normalized := normalizeTeamAccessPredicate(p.raw)

		if allowed[p.file][normalized] {
			continue
		}

		// An EXISTS on teams is never canonical: ownership gives no access (#1746).
		switch {
		case p.table == "team_members" && normalized == canonicalMemberExists:
			memberChecked++
		case p.table == "team_shares" && normalized == canonicalShareReaderExists:
			if isMutatingSQL(p.enclosingSQL) {
				t.Errorf(
					"%s:%d: share-reader predicate used in a mutating SQL statement; "+
						"INSERT/UPDATE/DELETE queries must use the canonical members-only predicate",
					p.file, p.line,
				)
				continue
			}
			shareChecked++
		default:
			expected := canonicalMemberExists
			if p.table == "team_shares" {
				expected = canonicalShareReaderExists
			}
			t.Errorf(
				"%s:%d: non-canonical team-access predicate on %s:\n  normalized: %s\n"+
					"  canonical: %s",
				p.file, p.line, p.table, normalized, expected,
			)
		}
	}

	require.GreaterOrEqual(t, shareChecked, 15,
		"share-reader predicate extraction found suspiciously few predicates; extraction is likely broken")

	forEachPackageFile(t, func(name string, fset *token.FileSet, file *ast.File) {
		if name == "sql.go" {
			return
		}
		for _, v := range shareHelperMutationViolations(fset, file) {
			t.Errorf(
				"%s:%d: share-reader helper %s used inside a mutating function; "+
					"INSERT/UPDATE/DELETE queries must use the canonical members-only helper",
				name, v.line, v.value,
			)
		}
	})

	t.Logf("validated %d member and %d share-reader EXISTS predicates across the package",
		memberChecked, shareChecked)
}

// extractTeamAccessPredicates parses every non-test .go file in the package
// directory and returns each EXISTS subexpression whose subquery selects from
// teams, team_members, or team_shares.
func extractTeamAccessPredicates(t *testing.T) []extractedPredicate {
	t.Helper()

	var preds []extractedPredicate
	forEachPackageFile(t, func(name string, fset *token.FileSet, file *ast.File) {
		preds = append(preds, extractTeamAccessPredicatesFromFile(name, fset, file)...)
	})
	return preds
}

func extractTeamAccessPredicatesFromFile(name string, fset *token.FileSet, file *ast.File) []extractedPredicate {
	var preds []extractedPredicate
	for _, group := range sqlConcatGroups(fset, file) {
		for _, lit := range group.fragments {
			for _, raw := range existsSubexpressions(lit.value) {
				table := existsTableRe.FindStringSubmatch(normalizeSQLText(raw))
				if table == nil {
					continue
				}
				preds = append(preds, extractedPredicate{
					file:         name,
					line:         lit.line,
					table:        table[1],
					raw:          raw,
					enclosingSQL: group.enclosingSQL,
				})
			}
		}
	}
	return preds
}

// sqlConcatGroup represents one outermost string-bearing `+` concatenation
// chain (or a standalone string literal). fragments holds every contiguous run
// of constant string literals in the chain, while enclosingSQL joins all of
// those fragments with spaces across non-literal gaps so SQL verbs like
// DELETE/UPDATE remain visible even when a const or helper call sits between
// the verb and the WHERE clause.
type sqlConcatGroup struct {
	fragments    []stringLiteral
	enclosingSQL string
}

// sqlConcatGroups collects every outermost string-bearing `+` chain and
// standalone string literal in root.
func sqlConcatGroups(fset *token.FileSet, root ast.Node) []sqlConcatGroup {
	var groups []sqlConcatGroup
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		expr, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if group, nonLits, ok := extractSQLConcatGroup(fset, expr); ok {
			groups = append(groups, group)
			// Still inspect non-literal operands (e.g. function-call arguments)
			// so nested SQL literals inside them are not skipped.
			for _, sub := range nonLits {
				groups = append(groups, sqlConcatGroups(fset, sub)...)
			}
			return false
		}
		return true
	})
	return groups
}

// extractSQLConcatGroup recognizes a standalone string literal or an outermost
// `+` concatenation chain that contains at least one direct string literal.
func extractSQLConcatGroup(fset *token.FileSet, expr ast.Expr) (sqlConcatGroup, []ast.Expr, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return sqlConcatGroup{}, nil, false
		}
		value, err := strconv.Unquote(e.Value)
		if err != nil {
			return sqlConcatGroup{}, nil, false
		}
		lit := stringLiteral{value: value, line: fset.Position(e.Pos()).Line}
		return sqlConcatGroup{fragments: []stringLiteral{lit}, enclosingSQL: value}, nil, true
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return sqlConcatGroup{}, nil, false
		}
		parts := flattenAddOperands(e)
		fragments, nonLits := splitConcatOperands(fset, parts)
		if len(fragments) == 0 {
			return sqlConcatGroup{}, nil, false
		}
		vals := make([]string, len(fragments))
		for i, f := range fragments {
			vals[i] = f.value
		}
		return sqlConcatGroup{
			fragments:    fragments,
			enclosingSQL: strings.Join(vals, " "),
		}, nonLits, true
	}
	return sqlConcatGroup{}, nil, false
}

// flattenAddOperands flattens nested `+` expressions (unwrapping parentheses)
// in left-to-right evaluation order.
func flattenAddOperands(expr ast.Expr) []ast.Expr {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return flattenAddOperands(e.X)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return append(flattenAddOperands(e.X), flattenAddOperands(e.Y)...)
		}
	}
	return []ast.Expr{expr}
}

// splitConcatOperands joins adjacent string literals into contiguous constant
// fragments and collects the remaining non-literal operands.
func splitConcatOperands(fset *token.FileSet, parts []ast.Expr) ([]stringLiteral, []ast.Expr) {
	var (
		fragments []stringLiteral
		nonLits   []ast.Expr
		cur       strings.Builder
		curLine   int
		inRun     bool
	)
	flush := func() {
		if !inRun {
			return
		}
		fragments = append(fragments, stringLiteral{value: cur.String(), line: curLine})
		cur.Reset()
		inRun = false
	}
	for _, p := range parts {
		if lit, ok := p.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if value, err := strconv.Unquote(lit.Value); err == nil {
				if !inRun {
					curLine = fset.Position(lit.Pos()).Line
					inRun = true
				}
				cur.WriteString(value)
				continue
			}
		}
		flush()
		nonLits = append(nonLits, p)
	}
	flush()
	return fragments, nonLits
}

// forEachPackageFile parses every non-test .go file in the current directory
// (the package directory at test runtime) and invokes fn with its AST.
func forEachPackageFile(t *testing.T, fn func(name string, fset *token.FileSet, file *ast.File)) {
	t.Helper()

	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err, "parsing %s", name)
		fn(name, fset, file)
	}
}

type stringLiteral struct {
	value string
	line  int
}

// sqlStringLiterals returns every string constant in the file, joining `+`
// concatenations of literals (squirrel templates are split across lines) into
// a single value so EXISTS expressions are never seen half.
func sqlStringLiterals(fset *token.FileSet, file *ast.File) []stringLiteral {
	var lits []stringLiteral
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		expr, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if value, ok := stringConstValue(expr); ok {
			lits = append(lits, stringLiteral{value: value, line: fset.Position(expr.Pos()).Line})
			return false // don't descend into the parts of a concatenation
		}
		return true
	})
	return lits
}

// stringConstValue resolves an expression that is entirely composed of string
// literals (possibly concatenated with +) to its constant value.
func stringConstValue(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(e.Value)
		if err != nil {
			return "", false
		}
		return value, true
	case *ast.ParenExpr:
		return stringConstValue(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, lok := stringConstValue(e.X)
		right, rok := stringConstValue(e.Y)
		if !lok || !rok {
			return "", false
		}
		return left + right, true
	}
	return "", false
}

var existsKeywordRe = regexp.MustCompile(`(?i)\bEXISTS\s*\(`)

// existsTableRe matches only the subqueries this guardrail cares about; other
// EXISTS subqueries (feed_items, prompt_shares, ...) are out of scope.
var existsTableRe = regexp.MustCompile(`^exists \(select 1 from (teams|team_members|team_shares)\b`)

// existsSubexpressions returns every `EXISTS (...)` subexpression in s,
// including nested ones, with balanced parentheses.
func existsSubexpressions(s string) []string {
	var out []string
	for _, loc := range existsKeywordRe.FindAllStringIndex(s, -1) {
		open := loc[1] - 1 // index of the '(' matched by the regex
		depth := 0
		for i := open; i < len(s); i++ {
			switch s[i] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				out = append(out, s[loc[0]:i+1])
				break
			}
		}
	}
	return out
}

var (
	whitespaceRe     = regexp.MustCompile(`\s+`)
	placeholderRe    = regexp.MustCompile(`\$\d+|\?|%s`)
	commaSpacingRe   = regexp.MustCompile(`\s*,\s*`)
	openParenSpaceRe = regexp.MustCompile(`\(\s+`)
	closeParenRe     = regexp.MustCompile(`\s+\)`)
	subqueryAliasRe  = regexp.MustCompile(`from (teams|team_members) ([a-z][a-z0-9_]*) where`)

	// Team-ID comparands: a bound parameter, a column reference correlated to
	// the outer query (qualified, e.g. p.team_id or t.id), or — in the teams
	// subquery only — an unqualified team_id (teams has no team_id column, so
	// it can only resolve to the outer row). Self-comparisons (the always-true
	// bug class, issue #1718) are rejected in both spellings: an unqualified
	// team_id inside the team_members subquery (it resolves to
	// team_members.team_id itself) is not matched by memberComparandRe, and a
	// comparand explicitly qualified with the subquery's OWN table — e.g.
	// `team_id = team_members.team_id` inside the team_members EXISTS, or
	// `id = teams.<col>` inside the teams EXISTS — is filtered out by
	// replaceComparand in normalizeTeamAccessPredicate.
	ownerComparandRe  = regexp.MustCompile(`\bid = (:p|[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*|team_id)\b`)
	memberComparandRe = regexp.MustCompile(`\bteam_id = (:p|[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*)\b`)
	shareComparandRe  = regexp.MustCompile(`\bwhere ts\.source_team_id = (:p|[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*)\b`)

	// Self-table qualifiers inside the canonical share-reader subquery: none of
	// these may appear on the RHS of `WHERE ts.source_team_id = <comparand>`
	// because that would self-compare inside the subquery instead of binding to
	// the requested or outer-row team (#1718 bug class).
	shareSubqueryOwnPrefixes = []string{
		"ts.", "team_shares.", "st.", "teams.", "so.", "organizations.", "stm.", "team_members.",
	}

	sqlLineCommentRe  = regexp.MustCompile(`--[^\n]*`)
	sqlBlockCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	mutatingSQLRe     = regexp.MustCompile(`(?i)\b(insert\s+into|update\s+[a-z_][a-z0-9_.]*|delete\s+from|for\s+(no\s+key\s+)?update)\b`)
)

// isMutatingSQL reports whether sqlText contains a mutating SQL statement
// (INSERT, UPDATE, DELETE) or a write-lock acquisition (FOR UPDATE / FOR NO KEY
// UPDATE), ignoring SQL comments.
func isMutatingSQL(sqlText string) bool {
	stripped := sqlBlockCommentRe.ReplaceAllString(sqlText, " ")
	stripped = sqlLineCommentRe.ReplaceAllString(stripped, " ")
	return mutatingSQLRe.FindStringIndex(stripped) != nil
}

// shareHelperNames are the squirrel helpers that admit share readers. None of
// them may be called from a function that builds or runs a mutating statement.
var shareHelperNames = map[string]bool{
	"teamShareReadAccess":    true,
	"teamRowShareReadAccess": true,
}

// squirrelMutatingBuilders are the squirrel StatementBuilder methods that
// construct INSERT, UPDATE, or DELETE statements.
var squirrelMutatingBuilders = map[string]bool{
	"Insert": true,
	"Update": true,
	"Delete": true,
}

// shareHelperMutationViolations checks every function body in file for calls to
// a share-reader squirrel helper paired with either a squirrel mutating builder
// or a mutating SQL string literal.
func shareHelperMutationViolations(fset *token.FileSet, file *ast.File) []stringLiteral {
	var violations []stringLiteral
	checkBody := func(body *ast.BlockStmt) {
		if body == nil {
			return
		}
		var shareCalls []stringLiteral
		hasMutation := false
		ast.Inspect(body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if ident, ok := call.Fun.(*ast.Ident); ok && shareHelperNames[ident.Name] {
				shareCalls = append(shareCalls, stringLiteral{
					value: ident.Name,
					line:  fset.Position(call.Pos()).Line,
				})
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && squirrelMutatingBuilders[sel.Sel.Name] {
				hasMutation = true
			}
			return true
		})
		if !hasMutation {
			for _, group := range sqlConcatGroups(fset, body) {
				if isMutatingSQL(group.enclosingSQL) {
					hasMutation = true
					break
				}
			}
		}
		if hasMutation {
			violations = append(violations, shareCalls...)
		}
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			checkBody(fn.Body)
		}
	}
	return violations
}

// normalizeSQLText canonicalizes only the lexical shape of a SQL fragment:
// lowercase, single spaces, and no spaces inside parentheses or before commas.
func normalizeSQLText(raw string) string {
	s := strings.ToLower(raw)
	s = whitespaceRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "exists(", "exists (")
	s = openParenSpaceRe.ReplaceAllString(s, "(")
	s = closeParenRe.ReplaceAllString(s, ")")
	s = commaSpacingRe.ReplaceAllString(s, ", ")
	return s
}

// normalizeTeamAccessPredicate maps one extracted EXISTS subexpression to its
// normalized form: lexical shape via normalizeSQLText, `:p` for every bound
// parameter (or %s template slot), subquery table alias stripped, and the
// team-ID comparand replaced by `:team`.
func normalizeTeamAccessPredicate(raw string) string {
	s := normalizeSQLText(raw)
	s = placeholderRe.ReplaceAllString(s, ":p")

	if m := subqueryAliasRe.FindStringSubmatch(s); m != nil {
		s = strings.Replace(s, m[0], "from "+m[1]+" where", 1)
		s = strings.ReplaceAll(s, m[2]+".", "")
	}

	switch {
	case strings.HasPrefix(s, "exists (select 1 from team_shares"):
		s = replaceComparand(s, shareComparandRe, shareSubqueryOwnPrefixes, "where ts.source_team_id = :team")
	case strings.Contains(s, "from team_members"):
		s = replaceComparand(s, memberComparandRe, []string{"team_members."}, "team_id = :team")
	default:
		s = replaceComparand(s, ownerComparandRe, []string{"teams."}, "id = :team")
	}
	return s
}

// replaceComparand rewrites every comparand match to canon, except when the
// comparand column is qualified with any of the subquery's own tables/aliases
// (ownPrefixes, each with a trailing dot): that is a self-comparison — always
// true — and must stay verbatim so it fails canonicalization.
func replaceComparand(s string, re *regexp.Regexp, ownPrefixes []string, canon string) string {
	return re.ReplaceAllStringFunc(s, func(match string) string {
		comparand := re.FindStringSubmatch(match)[1]
		for _, own := range ownPrefixes {
			if strings.HasPrefix(comparand, own) {
				return match
			}
		}
		return canon
	})
}

// TestNormalizeTeamAccessPredicateSelfComparisons pins the normalizer
// hardening for the always-true self-comparison bug class (issue #1718): a
// comparand qualified with the subquery's own table must NOT normalize to the
// canonical forms, while genuinely correlated comparands still must.
func TestNormalizeTeamAccessPredicateSelfComparisons(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		canonical string
		wantMatch bool
	}{
		{
			name:      "member self-comparison via own-table qualifier is rejected",
			raw:       "EXISTS (SELECT 1 FROM team_members WHERE team_id = team_members.team_id AND user_id = $1)",
			canonical: canonicalMemberExists,
			wantMatch: false,
		},
		{
			name:      "member comparand correlated to the outer query is accepted",
			raw:       "EXISTS (SELECT 1 FROM team_members WHERE team_id = p.team_id AND user_id = $1)",
			canonical: canonicalMemberExists,
			wantMatch: true,
		},
		{
			name:      "member comparand bound to a parameter is accepted",
			raw:       "EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)",
			canonical: canonicalMemberExists,
			wantMatch: true,
		},
		{
			name:      "owning the team is not access",
			raw:       "EXISTS (SELECT 1 FROM teams WHERE id = p.team_id AND owner_id = $1)",
			canonical: canonicalMemberExists,
			wantMatch: false,
		},
		{
			name: "share-reader comparand bound to a parameter is accepted",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = $2 AND stm.user_id = $3)",
			canonical: canonicalShareReaderExists,
			wantMatch: true,
		},
		{
			name: "share-reader comparand correlated to outer query is accepted",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = p.team_id AND stm.user_id = $1)",
			canonical: canonicalShareReaderExists,
			wantMatch: true,
		},
		{
			name: "share-reader self-comparison via ts alias is rejected",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = ts.source_team_id AND stm.user_id = $1)",
			canonical: canonicalShareReaderExists,
			wantMatch: false,
		},
		{
			name: "share-reader self-comparison via st alias is rejected",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = st.id AND stm.user_id = $1)",
			canonical: canonicalShareReaderExists,
			wantMatch: false,
		},
		{
			name: "share-reader unqualified comparand is rejected",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = team_id AND stm.user_id = $1)",
			canonical: canonicalShareReaderExists,
			wantMatch: false,
		},
		{
			name: "share-reader omitting personal-team guard is rejected",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id " +
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = $2 AND stm.user_id = $3)",
			canonical: canonicalShareReaderExists,
			wantMatch: false,
		},
		{
			name: "share-reader omitting suspended-org guard is rejected",
			raw: "EXISTS (SELECT 1 FROM team_shares ts " +
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
				"JOIN organizations so ON so.id = ts.organization_id " +
				"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
				"WHERE ts.source_team_id = $2 AND stm.user_id = $3)",
			canonical: canonicalShareReaderExists,
			wantMatch: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			normalized := normalizeTeamAccessPredicate(tt.raw)
			if tt.wantMatch {
				require.Equal(t, tt.canonical, normalized)
			} else {
				require.NotEqual(t, tt.canonical, normalized)
			}
		})
	}
}

// TestShareReaderPredicateRejectedInMutatingStatements proves the guardrail
// catches a share-reader predicate placed in an INSERT, UPDATE, DELETE,
// SELECT ... FOR UPDATE, or mutating squirrel builder (#1707).
func TestShareReaderPredicateRejectedInMutatingStatements(t *testing.T) {
	const shareExists = `EXISTS (
		SELECT 1 FROM team_shares ts
		JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
		JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
		JOIN team_members stm ON stm.organization_id = ts.organization_id
			AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
		WHERE ts.source_team_id = $2 AND stm.user_id = $3
	)`

	sqlCases := []struct {
		name     string
		query    string
		wantFail bool
	}{
		{
			name:     "SELECT read query is allowed",
			query:    "SELECT id FROM prompts WHERE id = $1 AND team_id = $2 AND (" + shareExists + ")",
			wantFail: false,
		},
		{
			name:     "SELECT with update word only in comment is allowed",
			query:    "-- update path read\nSELECT id, updated_at FROM prompts WHERE id = $1 AND team_id = $2 AND (" + shareExists + ")",
			wantFail: false,
		},
		{
			name:     "INSERT INTO ... SELECT with share-reader predicate is rejected",
			query:    "INSERT INTO prompts (id, team_id) SELECT $1, $2 WHERE " + shareExists,
			wantFail: true,
		},
		{
			name:     "UPDATE with share-reader predicate is rejected",
			query:    "UPDATE prompts SET name = 'x' WHERE id = $1 AND team_id = $2 AND " + shareExists,
			wantFail: true,
		},
		{
			name:     "DELETE with share-reader predicate is rejected",
			query:    "DELETE FROM prompts WHERE id = $1 AND team_id = $2 AND " + shareExists,
			wantFail: true,
		},
		{
			name:     "CTE feeding UPDATE with share-reader predicate is rejected",
			query:    "WITH target AS (SELECT id FROM prompts WHERE id = $1 AND team_id = $2 AND " + shareExists + ") UPDATE prompts SET name = 'x' WHERE id IN (SELECT id FROM target)",
			wantFail: true,
		},
		{
			name:     "SELECT FOR UPDATE with share-reader predicate is rejected",
			query:    "SELECT id FROM projects WHERE slug = $1 AND team_id = $2 AND " + shareExists + " FOR UPDATE",
			wantFail: true,
		},
	}

	for _, tc := range sqlCases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package postgres\nconst q = `" + tc.query + "`\n"
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "sample.go", src, 0)
			require.NoError(t, err)

			preds := extractTeamAccessPredicatesFromFile("sample.go", fset, file)
			require.Len(t, preds, 1)
			require.Equal(t, canonicalShareReaderExists, normalizeTeamAccessPredicate(preds[0].raw))
			require.Equal(t, tc.wantFail, isMutatingSQL(preds[0].enclosingSQL))
		})
	}

	concatCases := []struct {
		name     string
		stmt     string
		wantFail bool
	}{
		{
			name: "DELETE concatenated across non-literal operand is rejected",
			stmt: "func f(inList string) string { return `DELETE FROM prompts WHERE id IN (` + inList + `) AND (` + `" +
				shareExists + "` + `)` }",
			wantFail: true,
		},
		{
			name: "UPDATE concatenated across non-literal operand is rejected",
			stmt: "func f(cols string) string { return `UPDATE prompts SET ` + cols + ` WHERE id = $1 AND (` + `" +
				shareExists + "` + `)` }",
			wantFail: true,
		},
		{
			name: "SELECT concatenated across non-literal projection is allowed",
			stmt: "func f(cols string) string { return `SELECT ` + cols + ` FROM prompts WHERE id = $1 AND (` + `" +
				shareExists + "` + `)` }",
			wantFail: false,
		},
	}

	for _, tc := range concatCases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package postgres\n" + tc.stmt + "\n"
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "sample.go", src, 0)
			require.NoError(t, err)

			preds := extractTeamAccessPredicatesFromFile("sample.go", fset, file)
			require.Len(t, preds, 1)
			require.Equal(t, canonicalShareReaderExists, normalizeTeamAccessPredicate(preds[0].raw))
			require.Equal(t, tc.wantFail, isMutatingSQL(preds[0].enclosingSQL))
		})
	}

	squirrelCases := []struct {
		name     string
		body     string
		wantFail bool
	}{
		{
			name:     "squirrel Select with teamShareReadAccess is allowed",
			body:     `func f(teamID, userID string) { _ = psql.Select("id").From("prompts").Where(teamShareReadAccess(teamID, userID)) }`,
			wantFail: false,
		},
		{
			name:     "squirrel Insert with teamShareReadAccess is rejected",
			body:     `func f(teamID, userID string) { _ = psql.Insert("prompts").Select(psql.Select("id").Where(teamShareReadAccess(teamID, userID))) }`,
			wantFail: true,
		},
		{
			name:     "squirrel Update with teamShareReadAccess is rejected",
			body:     `func f(teamID, userID string) { _ = psql.Update("prompts").Set("name", "x").Where(teamShareReadAccess(teamID, userID)) }`,
			wantFail: true,
		},
		{
			name:     "squirrel Delete with teamRowShareReadAccess is rejected",
			body:     `func f(userID string) { _ = psql.Delete("prompts").Where(teamRowShareReadAccess("team_id", userID)) }`,
			wantFail: true,
		},
		{
			name:     "split DELETE string literal paired with teamShareReadAccess is rejected",
			body:     `func f(teamID, userID string) { _ = "DELETE " + "FROM prompts WHERE "; _ = teamShareReadAccess(teamID, userID) }`,
			wantFail: true,
		},
	}

	for _, tc := range squirrelCases {
		t.Run(tc.name, func(t *testing.T) {
			src := "package postgres\n" + tc.body + "\n"
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "sample.go", src, 0)
			require.NoError(t, err)

			violations := shareHelperMutationViolations(fset, file)
			if tc.wantFail {
				require.Len(t, violations, 1)
			} else {
				require.Empty(t, violations)
			}
		})
	}
}

// TestPostgresErrorHandlingGoesThroughHelpers asserts that the package never
// reintroduces inline Postgres error handling outside sql.go: no
// "23505"/"23503" SQLSTATE string literals (use uniqueViolation /
// isFKViolation) and no direct == / != comparisons against sql.ErrNoRows
// (use mapNoRows). Comments are ignored — only code counts.
func TestPostgresErrorHandlingGoesThroughHelpers(t *testing.T) {
	forEachPackageFile(t, func(name string, fset *token.FileSet, file *ast.File) {
		if name == "sql.go" {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			reportInlineErrorHandling(t, name, fset, n)
			return true
		})
	})
}

// reportInlineErrorHandling fails the test when n is an inline SQLSTATE
// string literal or a direct comparison against sql.ErrNoRows.
func reportInlineErrorHandling(t *testing.T, name string, fset *token.FileSet, n ast.Node) {
	t.Helper()
	switch e := n.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return
		}
		if value, err := strconv.Unquote(e.Value); err == nil &&
			(strings.Contains(value, "23505") || strings.Contains(value, "23503")) {
			t.Errorf("%s:%d: inline SQLSTATE literal %q; use the sql.go helpers",
				name, fset.Position(e.Pos()).Line, value)
		}
	case *ast.BinaryExpr:
		if (e.Op == token.EQL || e.Op == token.NEQ) &&
			(isSQLErrNoRows(e.X) || isSQLErrNoRows(e.Y)) {
			t.Errorf("%s:%d: direct comparison against sql.ErrNoRows; use mapNoRows",
				name, fset.Position(e.Pos()).Line)
		}
	}
}

func isSQLErrNoRows(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "sql" && sel.Sel.Name == "ErrNoRows"
}

// rolePredicateRe matches a SQL filter on the team_members role column —
// `role IN (...)`, `role = 'owner'`, `tm.role in (...)`, etc.
var rolePredicateRe = regexp.MustCompile(`(?i)(^|[\s(.])role\s*(in\s*\(|=|<>|!=)`)

// roleColumnCRUDFiles legitimately read and write team_members.role as DATA
// rather than as an authorization predicate: team_member.go is that column's own
// CRUD, and team.go's ownership transfer rewrites both role rows. The rule below
// targets authorization filters, not the role column's existence.
var roleColumnCRUDFiles = map[string]bool{
	"team_member.go": true,
	"team.go":        true,
}

// TestNoRolePredicatesInRepositorySQL is the closing guarantee of epic #220
// decision D3: role/ownership logic lives in the service layer (internal/authz),
// and repository SQL enforces TENANCY ONLY.
//
// Every slice of the epic removed these predicates one domain at a time
// (#235 projects, #236 prompts/agents, #237 memories/artifacts/blueprints, #238
// feeds); this rule is what stops them coming back. A query that filters on
// `role` is a second enforcement point, and two of those inevitably drift — which
// is exactly the bug the epic exists to end (the old predicates were inconsistent
// per query, and several compared the resource owner against itself, so they
// never enforced anything at all).
//
// If you are here because this test failed: do not add an exemption. Put the role
// decision in the service via AuthorizationService.Can / CanActOnResource and
// leave the SQL scoping by team membership.
func TestNoRolePredicatesInRepositorySQL(t *testing.T) {
	forEachPackageFile(t, func(name string, fset *token.FileSet, file *ast.File) {
		if roleColumnCRUDFiles[name] || roleAsDataFiles[name] {
			return
		}
		for _, v := range rolePredicateViolations(fset, file) {
			t.Errorf(
				"%s:%d: role predicate in repository SQL (%q).\n"+
					"Repository SQL enforces tenancy only (epic #220 D3); the role decision "+
					"belongs in the service layer via AuthorizationService.",
				name, v.line, v.value,
			)
		}
	})
}

// rolePredicateViolations returns every SQL string constant in file that filters
// on the role column, with the matched fragment as its value.
func rolePredicateViolations(fset *token.FileSet, file *ast.File) []stringLiteral {
	var out []stringLiteral
	for _, lit := range sqlStringLiterals(fset, file) {
		if !strings.Contains(strings.ToLower(lit.value), "role") {
			continue
		}
		if loc := rolePredicateRe.FindString(lit.value); loc != "" {
			out = append(out, stringLiteral{value: strings.TrimSpace(loc), line: lit.line})
		}
	}
	return out
}

// roleAsDataFiles are files whose SQL reads the role column as data, for
// reporting, and never authorizes anything. The exemption is file-scoped and
// TestRoleAsDataFilesStayNarrow pins each file to exactly one SQL constant, so it
// cannot grow into a home for authorization predicates.
//
// It is empty: its one file counted owners and admins per team for the
// instance-wide team list (#1138, approved by the maintainer on 2026-09-25),
// which is gone (#1783). Do not add a file here to silence the rule.
var roleAsDataFiles = map[string]bool{}

// TestRoleAsDataFilesStayNarrow keeps the roleAsDataFiles exemption from growing:
// each exempt file must exist and declare exactly one string constant (its one
// role-count aggregate). Anything else belongs in a file the role rule covers.
func TestRoleAsDataFilesStayNarrow(t *testing.T) {
	seen := map[string]bool{}
	forEachPackageFile(t, func(name string, fset *token.FileSet, file *ast.File) {
		if !roleAsDataFiles[name] {
			return
		}
		seen[name] = true
		lits := sqlStringLiterals(fset, file)
		require.Lenf(t, lits, 1,
			"%s is exempt from TestNoRolePredicatesInRepositorySQL and must hold exactly one SQL constant", name)
	})
	for name := range roleAsDataFiles {
		require.Truef(t, seen[name], "roleAsDataFiles lists %s, which no longer exists", name)
	}
}

// TestNoRolePredicatesInRepositorySQL_StillFiresOutsideExemptions proves the
// role-as-data exemption is file-scoped: the same role-count aggregate placed in
// admin.go (or any other non-exempt file) is still reported.
func TestNoRolePredicatesInRepositorySQL_StillFiresOutsideExemptions(t *testing.T) {
	const src = `package postgres

const q = "SELECT team_id, COUNT(*) FILTER (WHERE role = 'admin') FROM team_members GROUP BY team_id"
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "admin.go", src, 0)
	require.NoError(t, err)

	require.False(t, roleColumnCRUDFiles["admin.go"] || roleAsDataFiles["admin.go"])
	violations := rolePredicateViolations(fset, file)
	require.Len(t, violations, 1)
	require.Equal(t, "role =", violations[0].value)
}

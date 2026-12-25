package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An activity recorded without its team has no organization and is missing from
// every organization view, silently (#1774). So every ...ActivityParams and
// every request to the activity service built in this package names its team,
// except in the functions listed here.
func TestEveryResourceActivityNamesItsTeam(t *testing.T) {
	// API keys belong to a user, not to a team.
	teamless := map[string]bool{"RecordAPIKeyUsage": true, "recordAPIKeyActivity": true}

	fset := token.NewFileSet()
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)

	checked := 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, err)
		checked += checkActivityLiterals(t, fset, file, teamless)
	}
	assert.Greater(t, checked, 25, "the scan no longer finds the activity call sites")
}

// checkActivityLiterals asserts that every activity literal in file's functions,
// other than the teamless ones, names its team, and returns how many it checked.
func checkActivityLiterals(t *testing.T, fset *token.FileSet, file *ast.File, teamless map[string]bool) int {
	t.Helper()
	checked := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || teamless[fn.Name.Name] {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			field := activityTeamField(lit.Type)
			if field == "" {
				return true
			}
			checked++
			assert.True(t, setsField(lit, field), "%s: activity without teamID", fset.Position(lit.Pos()))
			return true
		})
	}
	return checked
}

// activityTeamField is the field that names the team in a literal describing an
// activity, or "" for any other literal.
func activityTeamField(expr ast.Expr) string {
	switch typ := expr.(type) {
	case *ast.Ident:
		if strings.HasSuffix(typ.Name, "ActivityParams") {
			return "teamID"
		}
	case *ast.SelectorExpr:
		if typ.Sel.Name == "CreateActivityRequest" {
			return "TeamID"
		}
	}
	return ""
}

func setsField(lit *ast.CompositeLit, name string) bool {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == name {
				return true
			}
		}
	}
	return false
}

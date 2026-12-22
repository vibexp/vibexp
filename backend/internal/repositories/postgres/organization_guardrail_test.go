package postgres

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var insertColumnsRE = regexp.MustCompile(`(?is)INSERT\s+INTO\s+(?:public\.)?(teams|team_members)\s*(\([^)]*\))?`)

// insertsWithoutOrganization returns the INSERTs into teams or team_members in
// src that do not name organization_id in their column list.
func insertsWithoutOrganization(src string) []string {
	var found []string
	for _, m := range insertColumnsRE.FindAllStringSubmatch(src, -1) {
		if !strings.Contains(m[2], "organization_id") {
			found = append(found, strings.Join(strings.Fields(m[0]), " "))
		}
	}
	return found
}

// TestTeamInsertsNameTheOrganization keeps every production insert into teams
// and team_members explicit about the organization, and keeps user creation —
// the only insert into users — creating the organization membership with it.
func TestTeamInsertsNameTheOrganization(t *testing.T) {
	const backendRoot = "../../.."
	usersInsertRE := regexp.MustCompile(`(?i)INSERT\s+INTO\s+(?:public\.)?users\s*\(`)
	teamInserts := 0

	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.WalkDir(filepath.Join(backendRoot, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			content, err := os.ReadFile(path) // #nosec G304,G122 -- walking this repository's own source
			if err != nil {
				return err
			}
			src := string(content)
			teamInserts += len(insertColumnsRE.FindAllString(src, -1))
			assert.Empty(t, insertsWithoutOrganization(src),
				"%s: every insert into teams or team_members must set organization_id", path)
			if usersInsertRE.MatchString(src) {
				assert.Contains(t, src, "INSERT INTO organization_members",
					"%s: creating a user must create its organization membership in the same statement", path)
			}
			return nil
		})
		require.NoError(t, err)
	}
	assert.NotZero(t, teamInserts, "the scan found no insert at all, so it is not looking at the source")
}

func TestInsertsWithoutOrganizationCatchesAnOmission(t *testing.T) {
	assert.Len(t, insertsWithoutOrganization("INSERT INTO teams (owner_id, name) VALUES ($1, $2)"), 1)
	assert.Len(t, insertsWithoutOrganization("INSERT INTO team_members\n(team_id, user_id) SELECT 1, 2"), 1)
	assert.Len(t, insertsWithoutOrganization("INSERT INTO teams VALUES ($1)"), 1)
	assert.Empty(t, insertsWithoutOrganization("INSERT INTO teams (id, organization_id) VALUES ($1, $2)"))
	assert.Empty(t, insertsWithoutOrganization("INSERT INTO team_member_notes (id) VALUES ($1)"))
}

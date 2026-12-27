//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// Impact preview of a candidate access allowlist (#1235) against real Postgres.
// The SQL has to reach the same verdict as the resolver's in-memory matcher
// (services.compiledAllowlist), so the fixtures are that matcher's own edge
// cases: case and padding, sub/lookalike/superstring domains, and emails with
// no "@" or several.

func seedAllowlistImpactUser(t *testing.T, email, status string) {
	t.Helper()
	_, err := integrationDB.ExecContext(context.Background(),
		`WITH u AS (INSERT INTO users (id, email, name, status) VALUES ($1, $2, $3, $4) RETURNING id)
		 INSERT INTO organization_members (organization_id, user_id)
		 SELECT o.id, u.id FROM u CROSS JOIN organizations o WHERE o.is_default`,
		uuid.New().String(), email, "Impact Fixture", status)
	require.NoError(t, err)
}

func TestIntegrationInstanceAuthAllowlist_CountUsersOutside(t *testing.T) {
	resetInstanceAuthSettings(t)
	ctx := context.Background()
	repo := NewInstanceAuthAllowlistRepository(integrationDB)

	// Stored addresses are always lower case since migration 022_consolidated
	// (users_email_lowercase), so the fixtures are too; padding is still
	// representable and still has to be trimmed by the query.
	for _, email := range []string{
		// Admitted by domain example.com.
		"dev@example.com", "dev2@example.com", " padded@example.com ", `"x@y"@example.com`,
		// Admitted by exact email.
		"guest@other.com",
		// Exempt root admins.
		"root@corp.example", "root2@corp.example",
		// Not admitted.
		"a@sub.example.com", "a@evil-example.com", "a@example.com.attacker.com",
		"not-an-email", "example.com", "outsider@elsewhere.test",
	} {
		seedAllowlistImpactUser(t, email, models.UserStatusActive)
	}
	// Suspended users cannot authenticate, so tightening the list costs them nothing.
	seedAllowlistImpactUser(t, "suspended@elsewhere.test", models.UserStatusSuspended)

	domains := []string{"example.com"}
	emails := []string{"guest@other.com"}
	exempt := []string{"root@corp.example", "root2@corp.example"}
	outside := []string{
		"a@evil-example.com", "a@example.com.attacker.com", "a@sub.example.com",
		"example.com", "not-an-email", "outsider@elsewhere.test",
	}

	t.Run("counts the active users matching neither list", func(t *testing.T) {
		count, sample, err := repo.CountUsersOutside(ctx, domains, emails, exempt, 20)
		require.NoError(t, err)
		assert.Equal(t, len(outside), count)
		assert.Equal(t, outside, sample, "alphabetical")
	})

	t.Run("caps the sample but not the count", func(t *testing.T) {
		count, sample, err := repo.CountUsersOutside(ctx, domains, emails, exempt, 3)
		require.NoError(t, err)
		assert.Equal(t, len(outside), count)
		assert.Equal(t, outside[:3], sample)
	})

	t.Run("without exemptions the root admins are counted", func(t *testing.T) {
		count, _, err := repo.CountUsersOutside(ctx, domains, emails, nil, 20)
		require.NoError(t, err)
		assert.Equal(t, len(outside)+2, count)
	})

	t.Run("an email-only candidate matches no domain", func(t *testing.T) {
		count, sample, err := repo.CountUsersOutside(ctx, nil, []string{"dev@example.com"}, nil, 1)
		require.NoError(t, err)
		assert.Equal(t, 12, count, "13 active users, one listed")
		assert.Len(t, sample, 1)
	})

	t.Run("nobody outside yields zero and an empty sample", func(t *testing.T) {
		count, sample, err := repo.CountUsersOutside(ctx,
			[]string{"example.com", "sub.example.com", "evil-example.com", "example.com.attacker.com",
				"elsewhere.test", "other.com", "corp.example"},
			[]string{"not-an-email", "example.com"}, nil, 20)
		require.NoError(t, err)
		assert.Zero(t, count)
		assert.Equal(t, []string{}, sample)
	})

	t.Run("it stores nothing", func(t *testing.T) {
		assert.Empty(t, authAuditEntries(t, models.InstanceSettingAuthAllowlist))
		_, err := repo.Get(ctx)
		assert.Error(t, err, "no allowlist row was written")
	})
}

func TestIntegrationInstanceAuthAllowlist_CountUsersOutsideByOrganization(t *testing.T) {
	resetInstanceAuthSettings(t)
	ctx := context.Background()
	repo := NewInstanceAuthAllowlistRepository(integrationDB)

	var defaultOrgID, defaultOrgName string
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`SELECT id, name FROM organizations WHERE is_default`,
	).Scan(&defaultOrgID, &defaultOrgName))

	secondOrgID := uuid.New().String()
	_, err := integrationDB.ExecContext(ctx,
		`INSERT INTO organizations (id, name, slug, is_default) VALUES ($1, $2, $3, false)`,
		secondOrgID, "Beta Corp", "beta-"+secondOrgID[:8])
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(),
			`DELETE FROM organizations WHERE id = $1`, secondOrgID)
	})

	insertUser := func(email, status string, orgIDs ...string) string {
		uid := uuid.New().String()
		_, uErr := integrationDB.ExecContext(ctx,
			`INSERT INTO users (id, email, name, status) VALUES ($1, $2, $3, $4)`,
			uid, email, "Impact Org Fixture", status)
		require.NoError(t, uErr)
		for _, oid := range orgIDs {
			_, mErr := integrationDB.ExecContext(ctx,
				`INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)`,
				oid, uid)
			require.NoError(t, mErr)
		}
		return uid
	}

	// Admitted by example.com.
	insertUser("ok@example.com", models.UserStatusActive, defaultOrgID, secondOrgID)
	// Outside in default org only.
	insertUser("out1@other.test", models.UserStatusActive, defaultOrgID)
	// Outside in both orgs (counted once in total, once in each org).
	insertUser("out2@other.test", models.UserStatusActive, defaultOrgID, secondOrgID)
	// Outside in no org (counted in total, not in any org).
	insertUser("noorg@other.test", models.UserStatusActive)
	// Suspended user outside (not counted).
	insertUser("susp@other.test", models.UserStatusSuspended, secondOrgID)
	// Removed membership in second org (not counted for second org).
	removedUID := insertUser("removed@other.test", models.UserStatusActive, defaultOrgID)
	_, err = integrationDB.ExecContext(ctx,
		`INSERT INTO organization_members (organization_id, user_id, removed_at) VALUES ($1, $2, NOW())`,
		secondOrgID, removedUID)
	require.NoError(t, err)

	total, byOrg, err := repo.CountUsersOutsideByOrganization(ctx, []string{"example.com"}, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, total)
	assert.Equal(t, []models.AllowlistOrganizationImpact{
		{OrganizationID: defaultOrgID, OrganizationName: defaultOrgName, Count: 3},
		{OrganizationID: secondOrgID, OrganizationName: "Beta Corp", Count: 1},
	}, byOrg)
}

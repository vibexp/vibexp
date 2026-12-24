package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOrganizationFreshnessRuleProjectionsMatch(t *testing.T) {
	assert.Contains(t, getOrganizationFreshnessRuleSQL, "SELECT "+organizationFreshnessRuleColumns+"\n")
	for _, statement := range []string{
		insertOrganizationFreshnessRuleSQL, updateOrganizationFreshnessRuleSQL, deleteOrganizationFreshnessRuleSQL,
	} {
		assert.Contains(t, statement+"\n", "RETURNING "+organizationFreshnessRuleColumns+"\n")
	}
}

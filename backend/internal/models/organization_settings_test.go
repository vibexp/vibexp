package models

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOrganizationSettingGroups(t *testing.T) {
	// Published API values and stored JSON keys: a change here is a breaking
	// change and needs a migration.
	want := []OrganizationSettingGroup{"model_providers", "search", "ai_summary", "email", "github", "freshness"}
	assert.Equal(t, want, AllOrganizationSettingGroups())

	groups := AllOrganizationSettingGroups()
	groups[0] = "changed"
	assert.Equal(t, want, AllOrganizationSettingGroups(), "the result is a copy")

	for _, group := range want {
		assert.True(t, group.IsValid(), group)
	}
	// Embedding is organization-only and never overridable.
	assert.False(t, OrganizationSettingGroup("embedding").IsValid())
	assert.False(t, OrganizationSettingGroup("").IsValid())
}

func TestParseTeamOverridePolicy(t *testing.T) {
	nothing := TeamOverridePolicy{}.Normalized()
	onlySearch := TeamOverridePolicy{OrganizationSettingGroupSearch: true}.Normalized()

	tests := []struct {
		name string
		raw  string
		want TeamOverridePolicy
	}{
		{name: "empty value", raw: "", want: nothing},
		{name: "whitespace", raw: "  ", want: nothing},
		{name: "empty object", raw: `{}`, want: nothing},
		{name: "one group on", raw: `{"search": true}`, want: onlySearch},
		{name: "an explicit false", raw: `{"search": true, "email": false}`, want: onlySearch},
		{name: "an unknown group is dropped", raw: `{"search": true, "embedding": true}`, want: onlySearch},
		{name: "only the boolean true allows", raw: `{"search": true, "email": "true", "github": 1, "freshness": null}`,
			want: onlySearch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseTeamOverridePolicy(json.RawMessage(tt.raw))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Len(t, got, len(AllOrganizationSettingGroups()), "every group is present")
		})
	}

	for _, raw := range []string{`[]`, `"search"`, `true`, `null`, `{`} {
		t.Run("not an object: "+raw, func(t *testing.T) {
			got, err := ParseTeamOverridePolicy(json.RawMessage(raw))
			require.Error(t, err)
			assert.Equal(t, nothing, got, "nothing is overridable when the value cannot be read")
		})
	}
}

func TestTeamOverridePolicy(t *testing.T) {
	var none TeamOverridePolicy
	assert.False(t, none.Allows(OrganizationSettingGroupSearch), "a nil policy allows nothing")

	policy := TeamOverridePolicy{OrganizationSettingGroupSearch: true, "embedding": true}
	assert.True(t, policy.Allows(OrganizationSettingGroupSearch))
	assert.False(t, policy.Allows(OrganizationSettingGroupEmail))

	normalized := policy.Normalized()
	assert.Len(t, normalized, len(AllOrganizationSettingGroups()))
	assert.False(t, normalized.Allows("embedding"), "a group outside the vocabulary is not stored")
	assert.NotContains(t, normalized, OrganizationSettingGroup("embedding"))

	// Stored with every group named, so the JSON says what is off as well.
	stored, err := json.Marshal(normalized)
	require.NoError(t, err)
	assert.JSONEq(t, `{"model_providers":false,"search":true,"ai_summary":false,"email":false,"github":false,"freshness":false}`,
		string(stored))

	next := TeamOverridePolicy{OrganizationSettingGroupEmail: true, OrganizationSettingGroupFreshness: true}
	assert.Equal(t, []OrganizationSettingGroup{
		OrganizationSettingGroupSearch, OrganizationSettingGroupEmail, OrganizationSettingGroupFreshness,
	}, policy.ChangedGroups(next), "in the published order")
	assert.Equal(t, []OrganizationSettingGroup{}, policy.ChangedGroups(policy.Normalized()), "never nil")

	assert.Equal(t, []OrganizationSettingGroup{
		OrganizationSettingGroupEmail, OrganizationSettingGroupFreshness,
	}, policy.ReenabledGroups(next), "groups turning from false to true, in published order")
	assert.Equal(t, []OrganizationSettingGroup{},
		policy.ReenabledGroups(TeamOverridePolicy{}), "turning groups off is allowed (never nil)")
	assert.Equal(t, []OrganizationSettingGroup{},
		policy.ReenabledGroups(policy.Normalized()), "keeping a group on is not re-enabling")
}

// Every combination of the three tiers, with the override on and off.
func TestResolveSettingSource(t *testing.T) {
	group := OrganizationSettingGroupModelProviders
	allowed := TeamOverridePolicy{group: true}
	refused := TeamOverridePolicy{OrganizationSettingGroupSearch: true}

	tests := []struct {
		tiers             SettingTiers
		whenOn, whenOff   SettingSource
		teamValueExplains string
	}{
		{SettingTiers{}, SettingSourceBuiltIn, SettingSourceBuiltIn, ""},
		{SettingTiers{Instance: true}, SettingSourceInstance, SettingSourceInstance, ""},
		{SettingTiers{Organization: true}, SettingSourceOrganization, SettingSourceOrganization, ""},
		{SettingTiers{Organization: true, Instance: true}, SettingSourceOrganization, SettingSourceOrganization, ""},
		{SettingTiers{Team: true}, SettingSourceTeam, SettingSourceBuiltIn, "ignored, nothing else is set"},
		{SettingTiers{Team: true, Instance: true}, SettingSourceTeam, SettingSourceInstance, "ignored"},
		{SettingTiers{Team: true, Organization: true}, SettingSourceTeam, SettingSourceOrganization, "ignored"},
		{SettingTiers{Team: true, Organization: true, Instance: true}, SettingSourceTeam, SettingSourceOrganization,
			"ignored"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.whenOn, ResolveSettingSource(allowed, group, tt.tiers), "override on: %+v", tt.tiers)
		assert.Equal(t, tt.whenOff, ResolveSettingSource(refused, group, tt.tiers),
			"override off: %+v %s", tt.tiers, tt.teamValueExplains)
		assert.Equal(t, tt.whenOff, ResolveSettingSource(nil, group, tt.tiers), "no policy: %+v", tt.tiers)
	}
	assert.Len(t, tests, 8, "all combinations of three tiers")
}

package notifications_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vibexp/vibexp/internal/services/notifications"
)

func TestAppendOrganizationParam(t *testing.T) {
	tests := []struct {
		name           string
		rawURL         string
		organizationID string
		want           string
	}{
		{
			name:           "appends query param to clean absolute URL",
			rawURL:         "https://app.example.com/feed-items/item-1",
			organizationID: "org-123",
			want:           "https://app.example.com/feed-items/item-1?organization=org-123",
		},
		{
			name:           "preserves existing query params and fragment",
			rawURL:         "https://app.example.com/teams/t-1?tab=members#top",
			organizationID: "org-123",
			want:           "https://app.example.com/teams/t-1?organization=org-123&tab=members#top",
		},
		{
			name:           "replaces stale organization param with authoritative organization",
			rawURL:         "https://app.example.com/feed-items/item-1?organization=org-stale",
			organizationID: "org-current",
			want:           "https://app.example.com/feed-items/item-1?organization=org-current",
		},
		{
			name:           "empty organizationID leaves URL unchanged",
			rawURL:         "https://app.example.com/feed-items/item-1",
			organizationID: "",
			want:           "https://app.example.com/feed-items/item-1",
		},
		{
			name:           "empty URL returns empty",
			rawURL:         "",
			organizationID: "org-123",
			want:           "",
		},
		{
			name:           "relative path gets organization param",
			rawURL:         "/teams/t-1",
			organizationID: "org-123",
			want:           "/teams/t-1?organization=org-123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, notifications.AppendOrganizationParam(tt.rawURL, tt.organizationID))
		})
	}
}

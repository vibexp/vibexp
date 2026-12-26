package notifications

import (
	"net/url"
	"strings"
)

// OrganizationQueryParam is the query parameter carried on notification links so
// the web app opens the target inside the right organization and switches to it
// if the user is currently viewing another one.
const OrganizationQueryParam = "organization"

// AppendOrganizationParam sets ?organization=<organizationID> on rawURL when
// both are non-empty, replacing any existing organization parameter so links
// always point to the current owning organization. Unparseable URLs are
// returned unchanged.
func AppendOrganizationParam(rawURL, organizationID string) string {
	rawURL = strings.TrimSpace(rawURL)
	organizationID = strings.TrimSpace(organizationID)
	if rawURL == "" || organizationID == "" {
		return rawURL
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	q := parsed.Query()
	q.Set(OrganizationQueryParam, organizationID)
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

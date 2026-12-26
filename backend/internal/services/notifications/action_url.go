package notifications

import (
	"net/url"
	"strings"
)

// OrganizationQueryParam is the query parameter carried on notification links so
// the web app opens the target inside the right organization and switches to it
// if the user is currently viewing another one.
const OrganizationQueryParam = "organization"

// AppendOrganizationParam attaches ?organization=<organizationID> to rawURL
// when both are non-empty and the URL does not already specify an organization.
// Unparseable URLs are returned unchanged.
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
	if q.Get(OrganizationQueryParam) != "" {
		return rawURL
	}
	q.Set(OrganizationQueryParam, organizationID)
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

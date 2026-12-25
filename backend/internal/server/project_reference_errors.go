package server

import (
	"errors"
	"net/http"

	"github.com/vibexp/vibexp/internal/services"
)

const projectNotInTeamDetail = "Invalid or inaccessible project"

// writeProjectNotInTeam answers a write whose project_id the team may not use,
// and reports whether it did. Every resource type gives this one answer, for
// another team's project and for one that does not exist (#1881). Call it before
// any matching on the error's text.
func writeProjectNotInTeam(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, services.ErrProjectNotInTeam) {
		return false
	}
	writeErrorResponse(w, nil, "validation_error", projectNotInTeamDetail, http.StatusBadRequest)
	return true
}

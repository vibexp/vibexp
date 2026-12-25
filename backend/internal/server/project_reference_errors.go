package server

import (
	"errors"
	"net/http"

	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

const projectNotInTeamDetail = "Invalid or inaccessible project"

// writeProjectNotInTeam answers a write whose project_id the team may not use,
// and reports whether it did. Every resource type gives this one answer, for
// another team's project and for one that does not exist. Call it before
// any matching on the error's text.
func writeProjectNotInTeam(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, services.ErrProjectNotInTeam) {
		return false
	}
	writeErrorResponse(w, nil, "validation_error", projectNotInTeamDetail, http.StatusBadRequest)
	return true
}

// writeForeignRecords answers a delete that was refused because a project it
// would remove holds records of another team, and reports whether it did. The
// text does not say whose records they are. The server log names them by ID, so
// an instance admin can find their team; a member of that team can move them.
func writeForeignRecords(w http.ResponseWriter, r *http.Request, err error, status int) bool {
	var foreign *repositories.ForeignRecordsError
	if !errors.As(err, &foreign) {
		return false
	}
	writeErrorResponse(w, r, "HAS_UNDELETABLE_RECORDS",
		"This contains records that can't be deleted with it. Ask an instance admin.", status)
	return true
}

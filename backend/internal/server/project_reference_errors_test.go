package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vibexp/vibexp/internal/services"
)

// The blueprint handlers answer a project the team may not use with the 400
// every other type gives, on create and update (#1881).
func TestBlueprintErrors_ProjectNotInTeam(t *testing.T) {
	srv := &Server{logger: slog.New(slog.DiscardHandler)}
	err := fmt.Errorf("wrapped: %w", services.ErrProjectNotInTeam)

	for name, handle := range map[string]func(http.ResponseWriter){
		"create": func(w http.ResponseWriter) { srv.handleCreateBlueprintError(w, "user-1", err) },
		"update": func(w http.ResponseWriter) { srv.handleUpdateBlueprintError(w, "user-1", "project-1", "slug", err) },
	} {
		t.Run(name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			handle(rr)
			assert.Equal(t, http.StatusBadRequest, rr.Code)
			assert.Contains(t, rr.Body.String(), projectNotInTeamDetail)
		})
	}
}

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	apierrors "github.com/vibexp/vibexp/internal/errors"
)

// Complete-replacement request bodies.
//
// A PUT that replaces a whole settings object declares `additionalProperties:
// false` and marks every field required, but oapi-codegen enforces NEITHER: the
// generated binder decodes with plain encoding/json, which ignores an unknown
// key and zero-fills a missing one. On a complete replacement that turns a
// typo, or a client that predates a new field, into a silent settings change.
// requireCompleteBody is what actually enforces the contract.

// completeBodyMsgRequired answers a body that could not be read.
const completeBodyMsgRequired = "request body is required"

// completeBodyFields returns the field set a request's body must carry in
// full, and whether the request is subject to the check at all.
type completeBodyFields func(r *http.Request) ([]string, bool)

// requireCompleteBody rejects, with a 400, a body that omits one of the fields
// fieldsFor names or carries a field it does not name. A request fieldsFor does
// not claim passes through untouched.
func requireCompleteBody(fieldsFor completeBodyFields) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			required, ok := fieldsFor(r)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}

			raw, err := io.ReadAll(r.Body)
			if err != nil {
				apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(completeBodyMsgRequired))
				return
			}
			// Restore the body for the generated binder, which reads it again.
			r.Body = io.NopCloser(bytes.NewReader(raw))

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				// Malformed JSON is the binder's error to report, with its wording.
				next.ServeHTTP(w, r)
				return
			}
			if problem := completeBodyProblem(fields, required); problem != "" {
				apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(problem))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// completeBodyProblem reports why a complete-replacement body is unacceptable:
// unknown fields first, then missing ones. Pure, so it is directly testable.
func completeBodyProblem(fields map[string]json.RawMessage, required []string) string {
	unknown := make([]string, 0)
	for name := range fields {
		if !slices.Contains(required, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return "unknown field(s): " + strings.Join(unknown, ", ")
	}

	missing := make([]string, 0)
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return "missing required field(s): " + strings.Join(missing, ", ")
	}
	return ""
}

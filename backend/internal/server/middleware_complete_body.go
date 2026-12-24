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

// completeBody describes the body of one complete-replacement request.
type completeBody struct {
	// required are the fields the body must name. Besides the optional ones they
	// are the only fields it may name.
	required []string
	// optional are the fields the body may leave out because leaving them out has
	// a documented meaning of its own, such as keeping a stored secret.
	optional []string
	// nullable are the required fields for which null is accepted: the spec
	// lets them be null, or null has always meant their empty value. For any
	// other field null is not a value: the binder would zero-fill it like a
	// missing one, so it counts as missing.
	nullable []string
}

// completeBodyFor returns the body a request must carry in full, and whether
// the request is subject to the check at all.
type completeBodyFor func(r *http.Request) (completeBody, bool)

// completeBodyPath is the path to match a complete-replacement operation on.
// The router resolves `/x/` to the route of `/x` (stripAPITrailingSlash, #800)
// without rewriting r.URL.Path, so a selector that compared the raw path would
// leave the trailing-slash form of an operation unguarded.
func completeBodyPath(r *http.Request) string {
	return strings.TrimSuffix(r.URL.Path, "/")
}

// requireCompleteBody rejects, with a 400, a body that omits one of the fields
// bodyFor names, sends null for one that is not nullable, or carries a field it
// does not name. A request bodyFor does not claim passes through untouched.
func requireCompleteBody(bodyFor completeBodyFor) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, ok := bodyFor(r)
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
			if problem := completeBodyProblem(fields, body); problem != "" {
				apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(problem))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// completeBodyProblem reports why a complete-replacement body is unacceptable:
// unknown fields first, then missing ones, a null where none is allowed
// included. Pure, so it is directly testable.
func completeBodyProblem(fields map[string]json.RawMessage, body completeBody) string {
	unknown := make([]string, 0)
	for name := range fields {
		if !slices.Contains(body.required, name) && !slices.Contains(body.optional, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return "unknown field(s): " + strings.Join(unknown, ", ")
	}

	missing := make([]string, 0)
	for _, name := range body.required {
		value, ok := fields[name]
		isNull := string(bytes.TrimSpace(value)) == "null"
		if !ok || (isNull && !slices.Contains(body.nullable, name)) {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return "missing required field(s): " + strings.Join(missing, ", ")
	}
	return ""
}

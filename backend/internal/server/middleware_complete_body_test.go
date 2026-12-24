package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// completeBodyProblem is a pure function; exercise its ordering directly.
func TestCompleteBodyProblem(t *testing.T) {
	body := completeBody{required: []string{"a", "b"}}

	t.Run("unknown fields are reported before missing ones", func(t *testing.T) {
		fields := map[string]json.RawMessage{"a": []byte(`1`), "z": []byte(`1`)}
		assert.Equal(t, "unknown field(s): z", completeBodyProblem(fields, body))
	})

	t.Run("unknown fields are sorted for a stable message", func(t *testing.T) {
		fields := map[string]json.RawMessage{"a": []byte(`1`), "b": []byte(`1`), "z": []byte(`1`), "y": []byte(`1`)}
		assert.Equal(t, "unknown field(s): y, z", completeBodyProblem(fields, body))
	})

	t.Run("missing fields keep the declared order", func(t *testing.T) {
		assert.Equal(t, "missing required field(s): a, b",
			completeBodyProblem(map[string]json.RawMessage{}, body))
	})

	t.Run("a complete body has no problem", func(t *testing.T) {
		fields := map[string]json.RawMessage{"a": []byte(`1`), "b": []byte(`false`)}
		assert.Empty(t, completeBodyProblem(fields, body))
	})

	// The binder leaves a field alone on null, exactly as when it is absent.
	t.Run("null is not a value", func(t *testing.T) {
		fields := map[string]json.RawMessage{"a": []byte(`1`), "b": []byte(" null\n")}
		assert.Equal(t, "missing required field(s): b", completeBodyProblem(fields, body))
	})

	t.Run("null is a value for a field that accepts it", func(t *testing.T) {
		nullable := completeBody{required: []string{"a", "b"}, nullable: []string{"b"}}
		fields := map[string]json.RawMessage{"a": []byte(`null`), "b": []byte(`null`)}
		assert.Equal(t, "missing required field(s): a", completeBodyProblem(fields, nullable))
	})

	t.Run("an optional field may be left out or named", func(t *testing.T) {
		optional := completeBody{required: []string{"a"}, optional: []string{"key"}}
		fields := map[string]json.RawMessage{"a": []byte(`1`)}
		assert.Empty(t, completeBodyProblem(fields, optional))
		fields["key"] = []byte(`"x"`)
		assert.Empty(t, completeBodyProblem(fields, optional))
		fields["other"] = []byte(`1`)
		assert.Equal(t, "unknown field(s): other", completeBodyProblem(fields, optional))
	})

	t.Run("a nullable field must still be named", func(t *testing.T) {
		nullable := completeBody{required: []string{"a", "b"}, nullable: []string{"b"}}
		fields := map[string]json.RawMessage{"a": []byte(`1`)}
		assert.Equal(t, "missing required field(s): b", completeBodyProblem(fields, nullable))
	})
}

func TestCompleteBodyPath(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/x/settings/overrides":  "/api/v1/x/settings/overrides",
		"/api/v1/x/settings/overrides/": "/api/v1/x/settings/overrides",
		"/":                             "",
	} {
		assert.Equal(t, want, completeBodyPath(httptest.NewRequest(http.MethodPut, path, nil)), path)
	}
}

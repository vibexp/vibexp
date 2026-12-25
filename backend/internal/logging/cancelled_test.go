package logging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCancelledErrorsAreWarnings(t *testing.T) {
	wrapped := fmt.Errorf("query: %w", context.Canceled)
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"the error", wrapped, "WARN"},
		{"its text", fmt.Sprintf("%+v", wrapped), "WARN"},
		{"a deadline", context.DeadlineExceeded, "ERROR"},
		{"another error", errors.New("boom"), "ERROR"},
		{"no error at all", 5, "ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := New(Config{Output: &out})
			logger.Error("failed", "error", tc.value)
			logger.With("error", tc.value).With("handler", "x").Error("failed")
			logger.With("error", tc.value).WithGroup("g").Error("failed")
			assert.Equal(t, 3, bytes.Count(out.Bytes(), []byte(`"level":"`+tc.want+`"`)), out.String())
		})
	}
}

func TestCancelledErrors_OnlyThatEntryIsLowered(t *testing.T) {
	var out bytes.Buffer
	logger := New(Config{Output: &out})
	logger.Info("ok", "error", context.Canceled)
	logger.Error("failed", "reason", context.Canceled.Error())
	assert.Contains(t, out.String(), `"level":"INFO"`)
	assert.Contains(t, out.String(), `"level":"ERROR"`)
}

func TestCancelledErrors_RespectTheConfiguredLevel(t *testing.T) {
	var out bytes.Buffer
	New(Config{Output: &out, Level: "error"}).Error("failed", "error", context.Canceled)
	assert.Empty(t, out.String())
}

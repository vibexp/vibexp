package services

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readExportCSV runs an export's WriteCSV and parses the result back with a
// strict reader (every record must have the header's field count).
func readExportCSV(t *testing.T, exp AdminExport) (records [][]string, rows int, raw string) {
	t.Helper()
	var buf bytes.Buffer
	rows, err := exp.WriteCSV(context.Background(), &buf)
	require.NoError(t, err)
	records, err = csv.NewReader(strings.NewReader(buf.String())).ReadAll()
	require.NoError(t, err)
	return records, rows, buf.String()
}

// exportRow is a row of the export these tests build: an id, a free-text cell
// and a time. The audit export is the one built on real rows
// (admin_audit_test.go).
type exportRow struct {
	id, text string
	at       *time.Time
}

// exportOf prepares an export of rows, counted as total, capped at rowCap.
func exportOf(total, rowCap int, rows []exportRow, streamErr error) AdminExport {
	cols := []adminCSVColumn[exportRow]{
		adminCSVID("id", func(r exportRow) string { return r.id }),
		adminCSVText("text", func(r exportRow) string { return r.text }),
		adminCSVTime("at", func(r exportRow) *time.Time { return r.at }),
	}
	return newAdminExport(total, rowCap, cols,
		func(_ context.Context, limit int, fn func(exportRow) error) error {
			for i, row := range rows {
				if i == limit {
					break
				}
				if err := fn(row); err != nil {
					return err
				}
			}
			return streamErr
		})
}

// TestAdminExport_FormulaGuard pins the CSV-injection guard: every trigger
// character is defused on a free-text cell, and an id is written as it is.
func TestAdminExport_FormulaGuard(t *testing.T) {
	for _, trigger := range []string{"=", "+", "-", "@", "\t", "\r"} {
		t.Run(strings.ReplaceAll(strings.ReplaceAll(trigger, "\t", `\t`), "\r", `\r`), func(t *testing.T) {
			exp := exportOf(1, 10, []exportRow{{id: "-id", text: trigger + `HYPERLINK("http://x")`}}, nil)

			records, _, _ := readExportCSV(t, exp)

			// encoding/csv with UseCRLF drops a bare \r inside a field, so the
			// quote prefix is what remains in front of that trigger.
			want := "'" + strings.TrimPrefix(trigger, "\r")
			assert.Equal(t, []string{"-id", want + `HYPERLINK("http://x")`, ""}, records[1])
		})
	}
}

func TestCSVSafe(t *testing.T) {
	assert.Empty(t, csvSafe(""))
	assert.Equal(t, "plain", csvSafe("plain"))
	assert.Equal(t, "a=b", csvSafe("a=b"), "only a LEADING trigger is defused")
	assert.Equal(t, "'-1", csvSafe("-1"))
}

// TestAdminExport_QuotingAndTimes proves embedded quotes, commas and newlines
// survive encoding/csv's quoting, and that a time is written in UTC.
func TestAdminExport_QuotingAndTimes(t *testing.T) {
	text := "Ada \"The Countess\", of\nLovelace"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("CEST", 2*3600))

	records, _, _ := readExportCSV(t, exportOf(1, 10, []exportRow{{id: "1", text: text, at: &at}}, nil))

	assert.Equal(t, []string{"id", "text", "at"}, records[0])
	assert.Equal(t, []string{"1", text, "2026-01-02T01:04:05Z"}, records[1])
}

func TestAdminExport_Cap(t *testing.T) {
	rows := []exportRow{{id: "1"}, {id: "2"}, {id: "3"}, {id: "4"}}

	t.Run("total above cap appends the marker row", func(t *testing.T) {
		exp := exportOf(4, 3, rows, nil)
		assert.True(t, exp.Truncated)
		assert.Equal(t, 4, exp.TotalCount)

		records, written, _ := readExportCSV(t, exp)
		assert.Equal(t, 3, written)
		require.Len(t, records, 1+3+1)
		marker := records[4]
		assert.Equal(t, "# TRUNCATED: exported 3 of 4 rows; narrow the filters", marker[0])
		for _, cell := range marker[1:] {
			assert.Empty(t, cell)
		}
	})

	t.Run("total equal to cap has no marker", func(t *testing.T) {
		exp := exportOf(3, 3, rows[:3], nil)
		assert.False(t, exp.Truncated)

		records, written, _ := readExportCSV(t, exp)
		assert.Equal(t, 3, written)
		assert.Len(t, records, 1+3)
	})

	t.Run("rows deleted after the count get no marker", func(t *testing.T) {
		records, written, _ := readExportCSV(t, exportOf(4, 3, rows[:2], nil))
		assert.Equal(t, 2, written)
		assert.Len(t, records, 1+2)
	})
}

func TestAdminExport_Errors(t *testing.T) {
	t.Run("stream error propagates", func(t *testing.T) {
		exp := exportOf(5, 10, nil, errors.New("connection reset"))
		_, err := exp.WriteCSV(context.Background(), &bytes.Buffer{})
		require.EqualError(t, err, "connection reset")
	})

	t.Run("writer error stops the stream", func(t *testing.T) {
		exp := exportOf(1, 10, []exportRow{{id: "1"}}, nil)
		_, err := exp.WriteCSV(context.Background(), failingWriter{})
		require.Error(t, err)
	})
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

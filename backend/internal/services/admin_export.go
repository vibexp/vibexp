package services

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"
)

// adminExportRowCap bounds one admin CSV export (#1149). The filtered set's
// total is counted first, so a truncated export is signalled up front (response
// headers) and by a trailing marker row.
const adminExportRowCap = 50000

// adminCSVFormulaTriggers are the leading characters a spreadsheet may evaluate
// as a formula (OWASP "CSV injection").
const adminCSVFormulaTriggers = "=+-@\t\r"

// AdminExport is a prepared admin CSV export: the filtered set has been
// counted, and WriteCSV streams it.
type AdminExport struct {
	// TotalCount is the size of the filtered set before the cap.
	TotalCount int
	// Truncated reports TotalCount > the row cap.
	Truncated bool
	// WriteCSV writes the header row, every row up to the cap and, when
	// truncated, the marker row, returning the number of data rows written. It
	// does not buffer the set: rows are written as the repository yields them.
	WriteCSV func(ctx context.Context, w io.Writer) (rows int, err error)
}

// adminCSVColumn is one export column: its header and how a row renders it.
// Declaring both together keeps headers and values from misaligning.
type adminCSVColumn[T any] struct {
	header string
	value  func(T) string
}

// adminCSVText is a free-text column: its cells go through csvSafe.
func adminCSVText[T any](header string, value func(T) string) adminCSVColumn[T] {
	return adminCSVColumn[T]{header: header, value: func(item T) string { return csvSafe(value(item)) }}
}

// adminCSVTime is a timestamp column rendered as RFC 3339 UTC; nil is empty.
func adminCSVTime[T any](header string, value func(T) *time.Time) adminCSVColumn[T] {
	return adminCSVColumn[T]{header: header, value: func(item T) string { return formatCSVTime(value(item)) }}
}

// adminCSVID is a server-generated identifier or enum column, written verbatim.
func adminCSVID[T any](header string, value func(T) string) adminCSVColumn[T] {
	return adminCSVColumn[T]{header: header, value: value}
}

// csvSafe defuses spreadsheet formula injection: a cell starting with one of
// adminCSVFormulaTriggers is prefixed with a single quote so it is shown as text.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune(adminCSVFormulaTriggers, rune(s[0])) {
		return "'" + s
	}
	return s
}

// formatCSVTime renders t as RFC 3339 in UTC, or "" for nil.
func formatCSVTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// newAdminExport builds the export for one listing: total is the filtered
// set's size, and stream yields its rows (up to limit) in the listing's order.
func newAdminExport[T any](
	total, rowCap int, cols []adminCSVColumn[T],
	stream func(ctx context.Context, limit int, fn func(T) error) error,
) AdminExport {
	truncated := total > rowCap
	return AdminExport{
		TotalCount: total,
		Truncated:  truncated,
		WriteCSV: func(ctx context.Context, w io.Writer) (int, error) {
			cw := csv.NewWriter(w)
			cw.UseCRLF = true

			record := make([]string, len(cols))
			for i, c := range cols {
				record[i] = c.header
			}
			if err := cw.Write(record); err != nil {
				return 0, err
			}

			rows := 0
			err := stream(ctx, rowCap, func(item T) error {
				for i, c := range cols {
					record[i] = c.value(item)
				}
				rows++
				return cw.Write(record)
			})
			if err != nil {
				return rows, err
			}

			// Rows inserted after the count can shift the streamed total; only a
			// stream that actually hit the cap gets the marker.
			if truncated && rows == rowCap {
				clear(record)
				record[0] = fmt.Sprintf("# TRUNCATED: exported %d of %d rows; narrow the filters", rows, total)
				if err := cw.Write(record); err != nil {
					return rows, err
				}
			}

			cw.Flush()
			return rows, cw.Error()
		},
	}
}

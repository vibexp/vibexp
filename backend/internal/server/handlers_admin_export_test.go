package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/server/openapispec"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
)

// fakeAdminExport returns an export whose WriteCSV writes body and reports
// rows, or fails with streamErr after writing body.
func fakeAdminExport(total int, truncated bool, body string, rows int, streamErr error) services.AdminExport {
	return services.AdminExport{
		TotalCount: total,
		Truncated:  truncated,
		WriteCSV: func(_ context.Context, w io.Writer) (int, error) {
			if _, err := io.WriteString(w, body); err != nil {
				return 0, err
			}
			return rows, streamErr
		},
	}
}

// assertOneExport asserts the capture holds exactly one audit.export event for
// list, carrying the export's numbers and its filter summary.
func assertOneExport(t *testing.T, c *auditCapture, list string, rows, total int, truncated bool) {
	t.Helper()
	e := c.only(t).event
	assert.Equal(t, models.AuditOpAuditExport, e.Operation)
	assert.Equal(t, list, e.Metadata["list"])
	assert.Equal(t, rows, e.Metadata["row_count"])
	assert.Equal(t, total, e.Metadata["total_count"])
	assert.Equal(t, truncated, e.Metadata["truncated"])
	assert.NotEmpty(t, e.Metadata["filters"], "the filter the export applied is recorded")
}

// TestExportAdmin_MidStreamFailureAbortsConnection proves a failure after the
// 200 went out never reaches the client as a clean (silently short) body, and
// that no activity is recorded for it.
func TestExportAdmin_MidStreamFailureAbortsConnection(t *testing.T) {
	// Larger than net/http's write buffer, so the 200 and part of the body are
	// on the wire before the failure.
	partial := strings.Repeat("row,data\r\n", 2000)
	svc := servicesmocks.NewMockAdminAuditServiceInterface(t)
	svc.EXPECT().Export(mock.Anything, mock.Anything).
		Return(fakeAdminExport(10, false, partial, 5, errors.New("db connection lost")), nil).Once()
	activitySvc := &MockActivityService{}
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{
		adminAuditService: svc, activityService: activitySvc,
	})

	ts := httptest.NewServer(panicLoggerMiddleware(srv.logger)(mountAdminStrictRouter(srv)))
	defer ts.Close()

	resp, err := http.Get(ts.URL + adminAuditExportPath)
	if err == nil {
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_, err = io.ReadAll(resp.Body)
		assert.NoError(t, resp.Body.Close())
	}
	require.Error(t, err, "the client must see a broken transfer, not a clean EOF")
	activitySvc.AssertNotCalled(t, "RecordResourceActivity")
}

// TestStartAdminExport_ReaderClosedStopsWriter covers a client going away: the
// response visitor closes the pipe reader, the writer's next write fails, and
// the stream ends without recording an activity.
func TestStartAdminExport_ReaderClosedStopsWriter(t *testing.T) {
	activitySvc := &MockActivityService{}
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{activityService: activitySvc})
	a := &adminStrictServer{s: srv}

	writeErr := make(chan error, 1)
	exp := services.AdminExport{WriteCSV: func(_ context.Context, w io.Writer) (int, error) {
		_, err := io.WriteString(w, "id\r\n")
		writeErr <- err
		return 0, err
	}}

	body := a.startAdminExport(context.Background(), adminExportRequest{list: auditExportList}, exp)
	require.NoError(t, body.Close())

	select {
	case err := <-writeErr:
		require.ErrorIs(t, err, io.ErrClosedPipe)
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not stop after the reader closed")
	}
	activitySvc.AssertNotCalled(t, "RecordResourceActivity")
}

func TestAdminResponseErrorHandler_StreamErrorAborts(t *testing.T) {
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{})
	req := httptest.NewRequest("GET", adminAuditExportPath, nil)
	err := fmt.Errorf("copy: %w", &adminExportStreamError{err: errors.New("boom")})

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		srv.adminResponseErrorHandler(httptest.NewRecorder(), req, err)
	})
	assert.Equal(t, "admin export stream failed: boom", (&adminExportStreamError{err: errors.New("boom")}).Error())
}

// failingWriteRecorder accepts headers but fails every body write, like a
// client that disconnected (or a passed write deadline) mid-download.
type failingWriteRecorder struct {
	*httptest.ResponseRecorder
}

func (failingWriteRecorder) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// TestExportAdmin_ClientGoneAbortsInsteadOfWriting500 covers the consumer side:
// a write failure after the CSV response started must abort the connection,
// never append a problem document to the half-sent CSV. An export the client
// never fully received is not recorded as done either: the activity and the
// audit event are written on the body's clean EOF, which io.Copy only reaches
// after every write succeeded.
func TestExportAdmin_ClientGoneAbortsInsteadOfWriting500(t *testing.T) {
	svc := servicesmocks.NewMockAdminAuditServiceInterface(t)
	svc.EXPECT().Export(mock.Anything, mock.Anything).
		Return(fakeAdminExport(1, false, "created_at\r\n2026-10-01T00:00:00Z\r\n", 1, nil), nil).Once()
	activitySvc := &MockActivityService{}
	spy := &auditCapture{}
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{
		adminAuditService: svc, activityService: activitySvc, auditRecorder: spy,
	})

	req := httptest.NewRequest("GET", adminAuditExportPath, nil)
	rec := failingWriteRecorder{httptest.NewRecorder()}
	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		mountAdminStrictRouter(srv).ServeHTTP(rec, req)
	})
	assert.Equal(t, "text/csv", rec.Header().Get("Content-Type"), "no problem document replaced the CSV")
	activitySvc.AssertNotCalled(t, "RecordResourceActivity")
	assert.Empty(t, spy.events(), "an export the client never received is not audited")
}

// A params field the list has no counterpart for is an error, not a filter
// dropped in silence. TestAdminExportParamsToList_AuditCopiesEveryField covers
// the fields that have one.
func TestAdminExportParamsToList_UnknownFieldIsAnError(t *testing.T) {
	type exportOnly struct{ Unknown *string }
	_, err := adminExportParamsToList[exportOnly, admingen.ListAdminAuditEventsParams](exportOnly{})
	require.Error(t, err)
}

func TestAdminExportFilterSummary_OnlySetParams(t *testing.T) {
	from := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	summary := adminExportFilterSummary(admingen.ExportAdminAuditEventsParams{Q: strPtr("ada"), From: &from})
	assert.Equal(t, map[string]interface{}{"q": "ada", "from": "2026-01-02T03:04:05Z"}, summary)
	sorted := struct {
		Search *string `json:"search,omitempty"`
		SortBy *string `json:"sort_by,omitempty"`
		Order  *string `json:"sort_order,omitempty"`
	}{strPtr("ada"), strPtr("email"), strPtr("asc")}
	assert.Equal(t, map[string]interface{}{"search": "ada"}, adminExportFilterSummary(sorted),
		"the sort is recorded beside the filters, not among them")
	assert.Empty(t, adminExportFilterSummary(func() {}), "an unmarshalable value yields no filters")
}

// setEveryField fills every field of a generated params struct with a non-zero
// value, so a converter that drops a field is caught.
func setEveryField(t *testing.T, v reflect.Value) {
	t.Helper()
	for i := range v.NumField() {
		field := v.Field(i)
		require.Equal(t, reflect.Pointer, field.Kind(), "%s is optional, so a pointer", v.Type().Field(i).Name)
		elem := reflect.New(field.Type().Elem())
		switch e := elem.Elem(); e.Kind() {
		case reflect.String:
			e.SetString("x")
		case reflect.Int64, reflect.Int:
			e.SetInt(1)
		case reflect.Bool:
			e.SetBool(true)
		case reflect.Struct: // time.Time
			e.Set(reflect.ValueOf(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
		case reflect.Array: // uuid.UUID
			e.Set(reflect.ValueOf(uuid.New()))
		case reflect.Slice: // a repeatable enum param
			e.Set(reflect.MakeSlice(e.Type(), 1, 1))
			e.Index(0).SetString("x")
		default:
			t.Fatalf("unhandled field kind %s on %s", e.Kind(), v.Type().Field(i).Name)
		}
		field.Set(elem)
	}
}

// assertEveryListFieldSet asserts every list param except page/limit/cursor
// came through the converter.
func assertEveryListFieldSet(t *testing.T, v reflect.Value) {
	t.Helper()
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if name == "Page" || name == "Limit" || name == "Cursor" {
			assert.True(t, v.Field(i).IsNil(), "%s must not be set by an export", name)
			continue
		}
		assert.False(t, v.Field(i).IsNil(), "list param %s was not set from the export params", name)
	}
}

// TestAdminExportSpecParity pins each export op's parameters to its list op's,
// minus page/limit: same names, locations, requiredness and schemas.
func TestAdminExportSpecParity(t *testing.T) {
	var spec struct {
		Paths map[string]struct {
			Get *struct {
				Parameters []json.RawMessage `json:"parameters"`
			} `json:"get"`
		} `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(openapispec.JSON, &spec))

	params := func(path string) map[string]string {
		op := spec.Paths[path].Get
		require.NotNil(t, op, "GET %s is documented", path)
		out := map[string]string{}
		for _, raw := range op.Parameters {
			var p struct {
				Name     string          `json:"name"`
				In       string          `json:"in"`
				Required bool            `json:"required"`
				Schema   json.RawMessage `json:"schema"`
			}
			require.NoError(t, json.Unmarshal(raw, &p))
			if p.Name == "page" || p.Name == "limit" || p.Name == "cursor" {
				continue
			}
			out[p.Name] = fmt.Sprintf("%s|%t|%s", p.In, p.Required, p.Schema)
		}
		return out
	}

	for _, list := range []string{
		"/api/v1/admin/audit-events", "/api/v1/organizations/{organization_id}/audit-events",
	} {
		t.Run(list, func(t *testing.T) {
			listParams := params(list)
			exportParams := params(list + "/export")
			assert.NotEmpty(t, exportParams)
			assert.Equal(t, listParams, exportParams)
			for _, raw := range spec.Paths[list+"/export"].Get.Parameters {
				assert.NotContains(t, string(raw), `"name":"page"`)
				assert.NotContains(t, string(raw), `"name":"limit"`)
				assert.NotContains(t, string(raw), `"name":"cursor"`)
			}
		})
	}
}

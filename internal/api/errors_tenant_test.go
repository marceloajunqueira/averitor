package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/wshosts"
)

func errorOf(t *testing.T, err error, mapped func(error) error) (int, string, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	if mapped != nil {
		err = mapped(err)
	} else {
		err = domainErr(err)
	}
	apierr.Write(w, err)
	var b struct {
		Error struct {
			Code   string         `json:"code"`
			Params map[string]any `json:"params"`
		} `json:"error"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &b); e != nil {
		t.Fatal(e)
	}
	return w.Code, b.Error.Code, b.Error.Params
}

func TestTenantErrorsMapToTheirAPICodes(t *testing.T) {
	status, code, params := errorOf(t, &tenantlimits.LimitError{Limit: "running", Current: 2, Max: 2, Needs: 3}, nil)
	if status != http.StatusConflict || code != "tenant.limit.running" || params["current"] != float64(2) || params["max"] != float64(2) || params["limit"] != "running" {
		t.Fatalf("LimitError = %d %s %v", status, code, params)
	}
	if status, code, _ := errorOf(t, &wshosts.MovingError{}, nil); status != http.StatusConflict || code != "tenant.moving" {
		t.Fatalf("MovingError = %d %s", status, code)
	}
	if status, code, _ := errorOf(t, platform.ErrTenantMoving, tenantErr); status != http.StatusConflict || code != "tenant.moving" {
		t.Fatalf("ErrTenantMoving = %d %s", status, code)
	}
	if status, code, _ := errorOf(t, platform.ErrHostInvalid, tenantErr); status != http.StatusBadRequest || code != "tenant.host_invalid" {
		t.Fatalf("ErrHostInvalid = %d %s", status, code)
	}
	if status, code, _ := errorOf(t, tenantlimits.ErrInvalid, tenantErr); status != http.StatusBadRequest || code != "tenant.limit_invalid" {
		t.Fatalf("ErrInvalid = %d %s", status, code)
	}
}

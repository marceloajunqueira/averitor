package pubbackup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/averitor/averitor/internal/api/apierr"
)

func TestVolumeLimitErrorIsTheSentinelAndMapsTo422WithParams(t *testing.T) {
	err := error(&VolumeLimitError{UsedBytes: 6 << 30, LimitBytes: 5 << 30, Contact: "ti@empresa.com"})
	if !errors.Is(err, ErrVolumeLimit) {
		t.Fatal("deveria casar com ErrVolumeLimit")
	}
	var coded apierr.Coded
	if !errors.As(err, &coded) {
		t.Fatal("deveria implementar apierr.Coded")
	}
	rec := httptest.NewRecorder()
	apierr.Write(rec, err)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		Error struct {
			Code   string         `json:"code"`
			Params map[string]any `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "volume_limit_exceeded" || body.Error.Params["usedBytes"] != float64(6<<30) ||
		body.Error.Params["limitBytes"] != float64(5<<30) || body.Error.Params["contact"] != "ti@empresa.com" {
		t.Fatalf("corpo = %+v", body)
	}
}

func TestNopGateAlwaysAllows(t *testing.T) {
	var g Gate = NopGate{}
	if err := g.Check(context.Background(), "app1"); err != nil {
		t.Fatal(err)
	}
}

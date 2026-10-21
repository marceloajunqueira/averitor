package platform

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestJobRecorderKeepsTheLastOKTimeWhenARunFails(t *testing.T) {
	rt, err := Boot(context.Background(), testConfig(t.TempDir()), quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	rec := JobRecorder{DB: rt.Plat}
	ctx := context.Background()
	start := time.Now()
	rec.Record(ctx, "t1", "backup", start, time.Second, nil)
	rec.Record(ctx, "t1", "backup", start.Add(time.Minute), time.Second, errors.New("disco cheio"))
	var ok *string
	var msg string
	if err := rt.Plat.Read.QueryRow(`SELECT last_ok_at, last_error FROM job_runs WHERE tenant_id = 't1' AND job = 'backup'`).Scan(&ok, &msg); err != nil {
		t.Fatal(err)
	}
	if ok == nil || msg != "disco cheio" {
		t.Errorf("last_ok_at = %v, last_error = %q", ok, msg)
	}
	rec.Record(ctx, "t1", "backup", start.Add(2*time.Minute), time.Second, nil)
	_ = rt.Plat.Read.QueryRow(`SELECT last_error FROM job_runs WHERE tenant_id = 't1'`).Scan(&msg)
	if msg != "" {
		t.Errorf("depois de um sucesso o erro deve limpar: %q", msg)
	}
}

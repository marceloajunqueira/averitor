package recipes

import "testing"

func TestAppLimitsOverrideOnlyWhatTheyDefine(t *testing.T) {
	base := Resources{MemoryMB: 2048, CPUs: 2, DiskMB: 4096}
	if got := base.WithOverride(0, 0); got != base {
		t.Errorf("sem limites próprios nada muda: %+v", got)
	}
	if got := base.WithOverride(8192, 0); got != (Resources{MemoryMB: 8192, CPUs: 2, DiskMB: 4096}) {
		t.Errorf("só a memória: %+v", got)
	}
	if got := base.WithOverride(0, 10240); got != (Resources{MemoryMB: 2048, CPUs: 2, DiskMB: 10240}) {
		t.Errorf("só o disco: %+v", got)
	}
	if got := base.WithOverride(1024, 1024); got != (Resources{MemoryMB: 1024, CPUs: 2, DiskMB: 1024}) {
		t.Errorf("o app pode também ter limite menor que o da Receita: %+v", got)
	}
}

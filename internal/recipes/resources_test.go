package recipes

import "testing"

func TestParseResourcesWithUsesTheGivenDefaults(t *testing.T) {
	def := Resources{MemoryMB: 4096, CPUs: 2, DiskMB: 8192}
	got, err := ParseResourcesWith(`{"memoryMB": 512}`, def)
	if err != nil {
		t.Fatal(err)
	}
	if got.MemoryMB != 512 || got.CPUs != 2 || got.DiskMB != 8192 {
		t.Fatalf("recursos = %+v", got)
	}
}

func TestParseResourcesWithEmptyDefaultsFallBack(t *testing.T) {
	got, err := ParseResourcesWith("", Resources{})
	if err != nil || got != DefaultResources {
		t.Fatalf("recursos = %+v, err = %v", got, err)
	}
	if got, _ := ParseResources(""); got != DefaultResources {
		t.Fatalf("ParseResources = %+v", got)
	}
}

func TestParseResourcesBelowMinimum(t *testing.T) {
	if _, err := ParseResourcesWith(`{"memoryMB": 100}`, DefaultResources); err == nil {
		t.Fatal("memória abaixo do mínimo deveria ser recusada")
	}
}

package workspaces

import "testing"

func TestLocalEnvRoundTrip(t *testing.T) {
	in := []LocalVar{
		{"API_KEY", "sk-abc123"},
		{"EMPTY", ""},
		{"PASS", `a$b"c\d'e` + "`x"},
		{"URL", "https://x.test/?a=1&b=2 # não é comentário"},
	}
	raw := ""
	for _, v := range in {
		raw += v.Name + "=" + quoteLocalValue(v.Value) + "\n"
	}
	got := parseLocalEnv(raw)
	if len(got) != len(in) {
		t.Fatalf("got %v", got)
	}
	for i := range in {
		if got[i] != in[i] {
			t.Errorf("%d: %q, esperava %q", i, got[i], in[i])
		}
	}
}

func TestParseLocalEnvAcceptsHandWrittenFiles(t *testing.T) {
	got := parseLocalEnv("# c\n\nexport A=1\nB = x # nota\nC=\"y z\"\nA=2\n1RUIM=x\nsem igual\n")
	want := []LocalVar{{"A", "2"}, {"B", "x"}, {"C", "y z"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %v", i, got[i])
		}
	}
}

func TestValidateLocalEnv(t *testing.T) {
	for name, vars := range map[string][]LocalVar{
		"nome":     {{"1x", "a"}},
		"quebra":   {{"A", "a\nb"}},
		"repetida": {{"A", "1"}, {"A", "2"}},
	} {
		if validateLocalEnv(vars) == nil {
			t.Errorf("%s: esperava erro", name)
		}
	}
	if err := validateLocalEnv([]LocalVar{{"A", "1"}, {"B_2", ""}}); err != nil {
		t.Errorf("válida: %v", err)
	}
}

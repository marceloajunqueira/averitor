package docker

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

func makeTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o755})
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	return buf.Bytes()
}

func TestCounterCountsRegularFilesBytesAndTheStreamHash(t *testing.T) {
	data := makeTar(t, map[string]string{"a.txt": "12345", "dir/b.txt": "xyz", "c": ""})
	c := NewCounter()
	var seen int64
	c.OnBytes = func(n int64) { seen = n }
	// o fluxo chega em pedaços, como na cópia
	for off := 0; off < len(data); off += 100 {
		if _, err := c.Write(data[off:min(off+100, len(data))]); err != nil {
			t.Fatal(err)
		}
	}
	m, err := c.Finish(nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if m.Files != 3 || m.Bytes != 8 || m.SHA256 != hex.EncodeToString(sum[:]) || seen != int64(len(data)) {
		t.Fatalf("manifesto = %+v (progresso %d de %d)", m, seen, len(data))
	}
}

func TestCounterCountsAFileWithHardLinksOnce(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "a", Typeflag: tar.TypeReg, Size: 5, Mode: 0o644})
	_, _ = tw.Write([]byte("12345"))
	_ = tw.WriteHeader(&tar.Header{Name: "b", Typeflag: tar.TypeLink, Linkname: "a"})
	_ = tw.WriteHeader(&tar.Header{Name: "c", Typeflag: tar.TypeSymlink, Linkname: "a"})
	_ = tw.Close()
	c := NewCounter()
	_, _ = c.Write(buf.Bytes())
	m, err := c.Finish(nil)
	if err != nil || m.Files != 1 || m.Bytes != 5 {
		t.Fatalf("manifesto = %+v, %v (o destino conta o inode uma vez)", m, err)
	}
}

func TestCounterReportsABrokenOrInterruptedStream(t *testing.T) {
	c := NewCounter()
	_, _ = c.Write([]byte("isto não é um tar, mas tem mais de 512 bytes................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................................"))
	if _, err := c.Finish(nil); err == nil {
		t.Fatal("um fluxo que não é tar deveria ser erro")
	}
	boom := errors.New("conexão cortada")
	c2 := NewCounter()
	_, _ = c2.Write(makeTar(t, map[string]string{"a": "1"})[:10])
	if _, err := c2.Finish(boom); !errors.Is(err, boom) {
		t.Fatalf("o erro do fluxo precisa chegar: %v", err)
	}
}

func TestParseKindAcceptsDataBackupsAndEmptyOnly(t *testing.T) {
	for in, want := range map[string]Kind{"": KindData, "data": KindData, "backups": KindBackups} {
		if got, err := ParseKind(in); err != nil || got != want {
			t.Errorf("ParseKind(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"all", "Data", "../workspaces", "backup"} {
		if _, err := ParseKind(bad); err == nil {
			t.Errorf("ParseKind(%q) deveria falhar", bad)
		}
	}
	if KindData.base() != "/w" || KindBackups.base() != "/b" {
		t.Fatalf("pastas-base: %s %s", KindData.base(), KindBackups.base())
	}
}

// Um app sem backups exporta um tar vazio (o que `tar -c -T /dev/null` escreve): a conferência conta zero arquivos, sem erro.
func TestCounterAcceptsTheEmptyArchiveOfAnAppWithoutBackups(t *testing.T) {
	c := NewCounter()
	_, _ = c.Write(make([]byte, 10240)) // um tar vazio é só blocos de zeros
	m, err := c.Finish(nil)
	if err != nil || m.Files != 0 || m.Bytes != 0 {
		t.Fatalf("manifesto = %+v, %v", m, err)
	}
}

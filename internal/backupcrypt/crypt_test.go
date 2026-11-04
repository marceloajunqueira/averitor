package backupcrypt

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

var testKey = bytes.Repeat([]byte{7}, 32)

func open(b, key []byte, f Format) ([]byte, error) {
	r, err := NewDecryptReader(bytes.NewReader(b), key, f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestEncryptionRoundTripAndTamperDetection(t *testing.T) {
	for _, f := range []Format{Instance, Published} {
		for _, size := range []int{0, 1, ChunkSize - 1, ChunkSize, ChunkSize + 1, 3 * ChunkSize, 3*ChunkSize + 17} {
			plain := make([]byte, size)
			_, _ = rand.Read(plain)
			var buf bytes.Buffer
			w, err := NewEncryptWriter(&buf, testKey, f)
			if err != nil {
				t.Fatal(err)
			}
			for p := plain; len(p) > 0; { // pedaços irregulares
				n := min(len(p), 10_000)
				if _, err := w.Write(p[:n]); err != nil {
					t.Fatal(err)
				}
				p = p[n:]
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			enc := buf.Bytes()
			if size >= 16 && bytes.Contains(enc, plain[:16]) {
				t.Fatalf("size %d: o texto claro apareceu no arquivo", size)
			}
			got, err := open(enc, testKey, f)
			if err != nil || !bytes.Equal(got, plain) {
				t.Fatalf("size %d: ida e volta falhou: %v", size, err)
			}
			if _, err := open(enc, bytes.Repeat([]byte{8}, 32), f); !errors.Is(err, ErrBadBackup) {
				t.Fatalf("size %d: chave errada = %v", size, err)
			}
			if size >= ChunkSize+1 {
				// cortar no limite de um bloco: o penúltimo bloco foi marcado como não final, então a abertura falha
				firstChunk := len(f.Magic) + SaltLen + PrefixLen + 4 + ChunkSize + 16
				if _, err := open(enc[:firstChunk], testKey, f); !errors.Is(err, ErrBadBackup) {
					t.Fatalf("size %d: arquivo cortado = %v", size, err)
				}
			}
			flipped := append([]byte(nil), enc...)
			flipped[len(flipped)-1] ^= 1
			if _, err := open(flipped, testKey, f); !errors.Is(err, ErrBadBackup) {
				t.Fatalf("size %d: adulterado = %v", size, err)
			}
		}
	}
	if _, err := NewDecryptReader(strings.NewReader("não é um backup"), testKey, Instance); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("lixo = %v", err)
	}
}

// Um backup de app publicado não abre como backup do Averitor (nem o contrário), mesmo com a mesma chave.
func TestFormatsAreNotInterchangeable(t *testing.T) {
	var buf bytes.Buffer
	w, _ := NewEncryptWriter(&buf, testKey, Published)
	_, _ = w.Write([]byte("segredo"))
	_ = w.Close()
	if _, err := open(buf.Bytes(), testKey, Instance); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("app publicado aberto como instância = %v", err)
	}
}

// O arquivo foi gerado pelo código de instancebackup anterior à extração: o formato em disco não pode mudar.
func TestInstanceFormatIsByteCompatibleWithTheOriginal(t *testing.T) {
	b, err := os.ReadFile("testdata/instance-v1.enc")
	if err != nil {
		t.Fatal(err)
	}
	got, err := open(b, testKey, Instance)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, ChunkSize+1234)
	for i := range want {
		want[i] = byte(i * 31)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("conteúdo diferente do esperado")
	}
}

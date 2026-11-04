package pubbackup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/backupcrypt"
	"github.com/averitor/averitor/internal/providers"
)

var testKey = bytes.Repeat([]byte{3}, 32)

func tmpVolume(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "v.tar")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func testEnv() []providers.EnvVar {
	return []providers.EnvVar{
		{Name: "DATABASE_URL", Value: "postgres://u:SENHA-SECRETA-123@h/db", IsSecret: true},
		{Name: "MULTI", Value: "linha1\nlinha2\r\n  indentada\t\"aspas\" 'simples' \\ barra $VAR ç ✓"},
		{Name: "VAZIA", Value: ""},
		{Name: "TOKEN", Value: "tok_ABCDEF0123456789", IsSecret: true},
	}
}

func writeArchive(t *testing.T, key []byte, env []providers.EnvVar, vols ...VolumeFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	m := Manifest{AppID: "app1", CreatedAt: "2026-11-04T03:00:00Z", Kind: KindAuto, Publisher: "coolify"}
	if err := WriteArchive(&buf, key, m, env, vols); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArchiveRoundTripWithVolumesAndAwkwardVariables(t *testing.T) {
	big := strings.Repeat("0123456789abcdef", 20_000) // 320 KB: vários blocos cifrados
	vols := []VolumeFile{
		{Mount: providers.Mount{Type: providers.MountVolume, Name: "vol_dados", Destination: "/app/data"}, Path: tmpVolume(t, big)},
		{Mount: providers.Mount{Type: providers.MountBind, Source: "/srv/x", Destination: "/app/uploads"}, Path: tmpVolume(t, "pequeno")},
	}
	enc := writeArchive(t, testKey, testEnv(), vols...)

	// SC-003: nada em texto claro no arquivo (segredos, nomes de variáveis, caminhos nem conteúdo dos volumes)
	for _, secret := range []string{"SENHA-SECRETA-123", "tok_ABCDEF", "DATABASE_URL", "/app/data", "0123456789abcdef", "linha1"} {
		if bytes.Contains(enc, []byte(secret)) {
			t.Fatalf("%q apareceu em texto claro no arquivo", secret)
		}
	}
	a, err := OpenArchive(bytes.NewReader(enc), testKey)
	if err != nil {
		t.Fatal(err)
	}
	m := a.Manifest
	if m.Version != 1 || m.AppID != "app1" || m.Kind != KindAuto || m.Publisher != "coolify" || m.EnvCount != 4 || len(m.Volumes) != 2 {
		t.Fatalf("manifesto = %+v", m)
	}
	if m.Volumes[0].Mount != "/app/data" || m.Volumes[0].Type != "volume" || m.Volumes[0].Name != "vol_dados" || m.Volumes[0].Bytes != int64(len(big)) || m.Volumes[0].File != "volumes/0.tar" {
		t.Fatalf("volume 0 = %+v", m.Volumes[0])
	}
	sum := sha256.Sum256([]byte("pequeno"))
	if m.Volumes[1].SHA256 != hex.EncodeToString(sum[:]) || m.Volumes[1].Mount != "/app/uploads" {
		t.Fatalf("volume 1 = %+v", m.Volumes[1])
	}
	want := testEnv()
	if len(a.Env) != len(want) {
		t.Fatalf("env = %+v", a.Env)
	}
	for i, e := range want {
		if a.Env[i].Name != e.Name || a.Env[i].Value != e.Value || a.Env[i].IsSecret != e.IsSecret {
			t.Errorf("env[%d] = %+v, esperado %+v", i, a.Env[i], e)
		}
	}
	var got [][]byte
	for {
		var b bytes.Buffer
		if _, err := a.NextVolume(&b); err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			break
		}
		got = append(got, b.Bytes())
	}
	if len(got) != 2 || string(got[0]) != big || string(got[1]) != "pequeno" {
		t.Fatalf("volumes lidos: %d", len(got))
	}
}

func TestArchiveWithoutVolumesAndWithoutVariables(t *testing.T) {
	a, err := OpenArchive(bytes.NewReader(writeArchive(t, testKey, nil)), testKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Manifest.Volumes) != 0 || a.Manifest.EnvCount != 0 || len(a.Env) != 0 {
		t.Fatalf("vazio = %+v %+v", a.Manifest, a.Env)
	}
	if err := a.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyAcceptsAGoodArchive(t *testing.T) {
	enc := writeArchive(t, testKey, testEnv(), VolumeFile{Mount: providers.Mount{Type: providers.MountVolume, Name: "v", Destination: "/d"}, Path: tmpVolume(t, "dados")})
	a, err := OpenArchive(bytes.NewReader(enc), testKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestOtherTenantKeyTamperingAndTruncationAreCorrupt(t *testing.T) {
	enc := writeArchive(t, testKey, testEnv(), VolumeFile{Mount: providers.Mount{Type: providers.MountVolume, Name: "v", Destination: "/d"}, Path: tmpVolume(t, strings.Repeat("x", 200_000))})
	// chave de outro tenant
	if _, err := OpenArchive(bytes.NewReader(enc), bytes.Repeat([]byte{4}, 32)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("outra chave = %v", err)
	}
	// um backup do Averitor (outro formato) não abre como backup de app publicado
	var inst bytes.Buffer
	w, _ := backupcrypt.NewEncryptWriter(&inst, testKey, backupcrypt.Instance)
	_, _ = w.Write(enc)
	_ = w.Close()
	if _, err := OpenArchive(bytes.NewReader(inst.Bytes()), testKey); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("formato do Averitor = %v", err)
	}
	// lixo
	if _, err := OpenArchive(strings.NewReader("não é um backup"), testKey); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("lixo = %v", err)
	}
	// byte alterado no meio dos dados: o Verify acusa
	flipped := append([]byte(nil), enc...)
	flipped[len(flipped)/2] ^= 0xff
	a, err := OpenArchive(bytes.NewReader(flipped), testKey)
	if err == nil {
		err = a.Verify()
	}
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("adulterado = %v", err)
	}
	// cortado no fim
	a, err = OpenArchive(bytes.NewReader(enc[:len(enc)-100]), testKey)
	if err == nil {
		err = a.Verify()
	}
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("cortado = %v", err)
	}
}

// buildRaw monta um arquivo cifrado com o tar que a pessoa quiser, para provar que a leitura não confia no conteúdo.
func buildRaw(t *testing.T, entries ...[2]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc, _ := backupcrypt.NewEncryptWriter(&buf, testKey, backupcrypt.Published)
	tw := tar.NewWriter(enc)
	for _, e := range entries {
		var body []byte
		switch v := e[1].(type) {
		case string:
			body = []byte(v)
		default:
			body, _ = json.Marshal(v)
		}
		_ = tw.WriteHeader(&tar.Header{Name: e[0].(string), Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	_ = enc.Close()
	return buf.Bytes()
}

func goodManifest(vols ...VolumeEntry) Manifest {
	return Manifest{Version: 1, AppID: "a", CreatedAt: "x", Kind: "auto", Publisher: "coolify", Volumes: vols}
}

func TestOpenArchiveDoesNotTrustTheManifest(t *testing.T) {
	sha := strings.Repeat("a", 64)
	ok := VolumeEntry{Mount: "/d", Type: "volume", Name: "v", Bytes: 1, SHA256: sha, File: "volumes/0.tar"}
	mod := func(f func(*VolumeEntry)) VolumeEntry { v := ok; f(&v); return v }
	bad := map[string]Manifest{
		"versão":                {Version: 2},
		"caminho relativo":      goodManifest(mod(func(v *VolumeEntry) { v.Mount = "d" })),
		"caminho com ..":        goodManifest(mod(func(v *VolumeEntry) { v.Mount = "/a/../etc" })),
		"tipo":                  goodManifest(mod(func(v *VolumeEntry) { v.Type = "tmpfs" })),
		"nome do volume":        goodManifest(mod(func(v *VolumeEntry) { v.Name = "a b;rm" })),
		"sha":                   goodManifest(mod(func(v *VolumeEntry) { v.SHA256 = "xyz" })),
		"arquivo":               goodManifest(mod(func(v *VolumeEntry) { v.File = "../../etc/passwd" })),
		"arquivo fora de ordem": goodManifest(mod(func(v *VolumeEntry) { v.File = "volumes/3.tar" })),
		"tamanho negativo":      goodManifest(mod(func(v *VolumeEntry) { v.Bytes = -1 })),
		"montagem repetida":     goodManifest(ok, VolumeEntry{Mount: "/d", Type: "volume", Bytes: 1, SHA256: sha, File: "volumes/1.tar"}),
	}
	for name, m := range bad {
		raw := buildRaw(t, [2]any{manifestName, m}, [2]any{envName, []EnvEntry{}})
		if _, err := OpenArchive(bytes.NewReader(raw), testKey); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: deveria ser recusado, err=%v", name, err)
		}
	}
	// ordem das entradas, nome das variáveis e contagem
	m := goodManifest()
	cases := map[string][]byte{
		"env antes do manifesto":    buildRaw(t, [2]any{envName, []EnvEntry{}}, [2]any{manifestName, m}),
		"sem env":                   buildRaw(t, [2]any{manifestName, m}),
		"nome de variável inválido": buildRaw(t, [2]any{manifestName, func() Manifest { x := m; x.EnvCount = 1; return x }()}, [2]any{envName, []EnvEntry{{Name: "A=B"}}}),
		"contagem de variáveis":     buildRaw(t, [2]any{manifestName, m}, [2]any{envName, []EnvEntry{{Name: "A"}}}),
		"json inválido":             buildRaw(t, [2]any{manifestName, "{não é json"}),
	}
	for name, raw := range cases {
		if _, err := OpenArchive(bytes.NewReader(raw), testKey); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: deveria ser recusado, err=%v", name, err)
		}
	}
}

func TestNextVolumeChecksShaAndTrailingEntries(t *testing.T) {
	data := "conteudo-do-volume"
	sum := sha256.Sum256([]byte(data))
	e := VolumeEntry{Mount: "/d", Type: "volume", Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), File: "volumes/0.tar"}
	m := goodManifest(e)
	// sha errado
	badSum := e
	badSum.SHA256 = strings.Repeat("0", 64)
	raw := buildRaw(t, [2]any{manifestName, goodManifest(badSum)}, [2]any{envName, []EnvEntry{}}, [2]any{"volumes/0.tar", data})
	a, err := OpenArchive(bytes.NewReader(raw), testKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.NextVolume(io.Discard); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("sha errado = %v", err)
	}
	// entrada sobrando depois dos volumes
	raw = buildRaw(t, [2]any{manifestName, m}, [2]any{envName, []EnvEntry{}}, [2]any{"volumes/0.tar", data}, [2]any{"../../etc/cron.d/x", "malicioso"})
	a, _ = OpenArchive(bytes.NewReader(raw), testKey)
	if _, err := a.NextVolume(io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := a.NextVolume(io.Discard); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("entrada sobrando = %v", err)
	}
	// o caso bom termina em EOF
	raw = buildRaw(t, [2]any{manifestName, m}, [2]any{envName, []EnvEntry{}}, [2]any{"volumes/0.tar", data})
	a, _ = OpenArchive(bytes.NewReader(raw), testKey)
	if err := a.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestWriteArchiveRejectsInvalidMounts(t *testing.T) {
	var buf bytes.Buffer
	err := WriteArchive(&buf, testKey, Manifest{AppID: "a"}, nil, []VolumeFile{{Mount: providers.Mount{Type: providers.MountVolume, Name: "v", Destination: "relativo"}, Path: tmpVolume(t, "x")}})
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("montagem inválida = %v", err)
	}
	// um volume que some do disco falha a escrita
	err = WriteArchive(&buf, testKey, Manifest{AppID: "a"}, nil, []VolumeFile{{Mount: providers.Mount{Type: providers.MountVolume, Name: "v", Destination: "/d"}, Path: filepath.Join(t.TempDir(), "nao-existe")}})
	if err == nil {
		t.Fatal("arquivo inexistente deveria falhar")
	}
}

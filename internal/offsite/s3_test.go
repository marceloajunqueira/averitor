package offsite

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Exemplo "GET Object" da documentação da AWS (Signature Version 4, cabeçalho Authorization).
func TestSignV4MatchesTheAWSDocumentationExample(t *testing.T) {
	got := signV4("GET", "/test.txt", "", map[string]string{
		"host": "examplebucket.s3.amazonaws.com", "range": "bytes=0-9",
		"x-amz-content-sha256": s3EmptyHash, "x-amz-date": "20130524T000000Z",
	}, s3EmptyHash, "20130524T000000Z", "us-east-1", "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got != want {
		t.Fatalf("assinatura =\n%s\nesperado =\n%s", got, want)
	}
}

func TestSignV4WithQueryMatchesTheAWSDocumentationExample(t *testing.T) {
	// "GET Bucket (List Objects)" do mesmo guia
	got := signV4("GET", "/", canonicalQuery(url.Values{"max-keys": {"2"}, "prefix": {"J"}}), map[string]string{
		"host": "examplebucket.s3.amazonaws.com", "x-amz-content-sha256": s3EmptyHash, "x-amz-date": "20130524T000000Z",
	}, s3EmptyHash, "20130524T000000Z", "us-east-1", "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	if !strings.HasSuffix(got, "Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7") {
		t.Fatalf("assinatura = %s", got)
	}
}

func TestURIEncode(t *testing.T) {
	if got := uriEncode("a b/ç+~._-", true); got != "a%20b/%C3%A7%2B~._-" {
		t.Fatalf("caminho = %q", got)
	}
	if got := uriEncode("a/b", false); got != "a%2Fb" {
		t.Fatalf("consulta = %q", got)
	}
}

type fakeS3 struct {
	mu      sync.Mutex
	srv     *httptest.Server
	objects map[string][]byte // caminho (bucket/chave) -> conteúdo
	secret  string
	region  string
	puts    int
	copies  int
	// envio em partes
	uploads  map[string]map[int][]byte
	aborts   int
	failPart int // número da parte que o servidor recusa (0 = nenhuma)
}

func newFakeS3(t *testing.T) *fakeS3 {
	f := &fakeS3{objects: map[string][]byte{}, secret: "segredo", region: "us-west-004"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeS3) xmlErr(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = w.Write([]byte("<Error><Code>" + code + "</Code><Message>falhou</Message></Error>"))
}

// serve confere a assinatura de verdade: recalcula com signV4 e compara com a recebida.
func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	auth := r.Header.Get("Authorization")
	amz := r.Header.Get("x-amz-date")
	if !strings.Contains(auth, "Credential=CHAVE123/") {
		f.xmlErr(w, http.StatusForbidden, "InvalidAccessKeyId")
		return
	}
	hash := r.Header.Get("x-amz-content-sha256")
	signed := map[string]string{"host": r.Host, "x-amz-content-sha256": hash, "x-amz-date": amz}
	if cs := r.Header.Get("x-amz-copy-source"); cs != "" {
		signed["x-amz-copy-source"] = cs
	}
	want := signV4(r.Method, r.URL.EscapedPath(), r.URL.RawQuery, signed, hash, amz, f.region, "CHAVE123", f.secret)
	if auth != want {
		f.xmlErr(w, http.StatusForbidden, "SignatureDoesNotMatch")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, _ := strings.Cut(path, "/")
	if bucket != "meu-bucket" {
		f.xmlErr(w, http.StatusNotFound, "NoSuchBucket")
		return
	}
	q := r.URL.Query()
	_, hasUploads := q["uploads"]
	uploadID := q.Get("uploadId")
	switch {
	case r.Method == http.MethodPost && hasUploads:
		if f.uploads == nil {
			f.uploads = map[string]map[int][]byte{}
		}
		f.uploads["up1"] = map[int][]byte{}
		_, _ = w.Write([]byte("<InitiateMultipartUploadResult><UploadId>up1</UploadId></InitiateMultipartUploadResult>"))
	case r.Method == http.MethodPut && uploadID != "":
		n, _ := strconv.Atoi(q.Get("partNumber"))
		if f.uploads[uploadID] == nil || n == 0 || n == f.failPart {
			f.xmlErr(w, http.StatusInternalServerError, "InternalError")
			return
		}
		b, _ := io.ReadAll(r.Body)
		if int64(len(b)) != r.ContentLength {
			f.xmlErr(w, http.StatusBadRequest, "IncompleteBody")
			return
		}
		f.uploads[uploadID][n] = b
		w.Header().Set("ETag", fmt.Sprintf("\"etag-%d\"", n))
	case r.Method == http.MethodPost && uploadID != "":
		var in struct {
			Parts []struct {
				PartNumber int
				ETag       string
			} `xml:"Part"`
		}
		raw, _ := io.ReadAll(r.Body)
		if err := xml.Unmarshal(raw, &in); err != nil || f.uploads[uploadID] == nil {
			f.xmlErr(w, http.StatusBadRequest, "MalformedXML")
			return
		}
		var all []byte
		for i, p := range in.Parts {
			if p.PartNumber != i+1 || p.ETag != fmt.Sprintf("\"etag-%d\"", p.PartNumber) {
				f.xmlErr(w, http.StatusBadRequest, "InvalidPart")
				return
			}
			all = append(all, f.uploads[uploadID][p.PartNumber]...)
		}
		f.objects[key] = all
		delete(f.uploads, uploadID)
		f.puts++
		_, _ = w.Write([]byte("<CompleteMultipartUploadResult><ETag>x</ETag></CompleteMultipartUploadResult>"))
	case r.Method == http.MethodDelete && uploadID != "":
		delete(f.uploads, uploadID)
		f.aborts++
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && r.Header.Get("x-amz-copy-source") != "":
		src, _ := url.PathUnescape(strings.TrimPrefix(r.Header.Get("x-amz-copy-source"), "/"))
		_, srcKey, _ := strings.Cut(src, "/")
		b, ok := f.objects[srcKey]
		if !ok {
			f.xmlErr(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		f.objects[key] = append([]byte(nil), b...)
		f.copies++
		_, _ = w.Write([]byte("<CopyObjectResult><ETag>x</ETag></CopyObjectResult>"))
	case r.Method == http.MethodPut:
		if r.ContentLength < 0 || hash != s3Unsigned {
			f.xmlErr(w, http.StatusBadRequest, "InvalidRequest")
			return
		}
		b, _ := io.ReadAll(r.Body)
		if int64(len(b)) != r.ContentLength {
			f.xmlErr(w, http.StatusBadRequest, "IncompleteBody")
			return
		}
		f.objects[key] = b
		f.puts++
	case r.Method == http.MethodGet && key == "":
		prefix := r.URL.Query().Get("prefix")
		var keys []string
		for k := range f.objects {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		// duas páginas, para exercitar a continuação
		start := 0
		if tok := r.URL.Query().Get("continuation-token"); tok == "p2" {
			start = 1
		}
		type content struct {
			Key  string
			Size int
		}
		var out struct {
			XMLName   xml.Name `xml:"ListBucketResult"`
			Truncated bool     `xml:"IsTruncated"`
			Next      string   `xml:"NextContinuationToken,omitempty"`
			Contents  []content
		}
		if start == 0 && len(keys) > 1 {
			out.Truncated, out.Next = true, "p2"
			keys = keys[:1]
		} else if start == 1 {
			keys = keys[1:]
		}
		for _, k := range keys {
			out.Contents = append(out.Contents, content{Key: k, Size: len(f.objects[k])})
		}
		_ = xml.NewEncoder(w).Encode(out)
	case r.Method == http.MethodGet:
		b, ok := f.objects[key]
		if !ok {
			f.xmlErr(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		_, _ = w.Write(b)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeS3) store(t *testing.T, prefix string) *S3 {
	s, err := NewS3(f.srv.URL, "", "meu-bucket", prefix, "CHAVE123", "segredo")
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC) }
	return s
}

func TestS3RoundTrip(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1" // sem região no endereço (http://127.0.0.1:porta), vale o padrão
	s := f.store(t, "/backups/averitor/")

	if err := s.Test(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.objects) != 0 || f.puts != 1 {
		t.Fatalf("o teste envia e apaga o arquivo de prova: %v", f.objects)
	}
	for _, n := range []string{"20260701T030000Z-auto.tar.gz", "20260702T030000Z-manual.tar.gz"} {
		if err := s.Put(ctx, "app12345", n, int64(len("zip-"+n)), strings.NewReader("zip-"+n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Put(ctx, "outroapp1", "20260702T030000Z-manual.tar.gz", 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.objects["backups/averitor/app12345/20260701T030000Z-auto.tar.gz"]; !ok {
		t.Fatalf("chaves = %v", f.objects)
	}
	if l, err := s.List(ctx, "app12345"); err != nil || len(l) != 2 || l[0].Size == 0 {
		t.Fatalf("lista do app = %+v %v", l, err)
	}
	if l, err := s.List(ctx, ""); err != nil || len(l) != 3 {
		t.Fatalf("lista de todos (duas páginas) = %+v %v", l, err)
	}
	rc, err := s.Open(ctx, "app12345", "20260701T030000Z-auto.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "zip-20260701T030000Z-auto.tar.gz" {
		t.Fatalf("conteúdo = %q", b)
	}
	if _, err := s.Open(ctx, "app12345", "20260709T030000Z-auto.tar.gz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inexistente = %v", err)
	}
	if err := s.Delete(ctx, "app12345", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "app12345", "20260701T030000Z-auto.tar.gz"); err != nil {
		t.Fatalf("apagar o que não existe não é erro: %v", err)
	}
	if l, _ := s.List(ctx, "app12345"); len(l) != 1 {
		t.Fatalf("depois de apagar: %+v", l)
	}
	for _, bad := range [][2]string{{"", "x"}, {"app", ""}, {"a/b", "x"}, {"app", "../x"}, {"app", ".."}} {
		if err := s.Put(ctx, bad[0], bad[1], 1, strings.NewReader("x")); err == nil {
			t.Fatalf("nome %v deveria ser recusado", bad)
		}
	}
}

func TestS3ErrorsAreClassified(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1"

	wrongKey, _ := NewS3(f.srv.URL, "", "meu-bucket", "", "OUTRA", "segredo")
	if err := wrongKey.Test(ctx); !errors.Is(err, ErrCredentials) {
		t.Fatalf("chave errada = %v", err)
	}
	wrongSecret, _ := NewS3(f.srv.URL, "", "meu-bucket", "", "CHAVE123", "errado")
	if err := wrongSecret.Test(ctx); !errors.Is(err, ErrCredentials) {
		t.Fatalf("segredo errado = %v", err)
	}
	noBucket, _ := NewS3(f.srv.URL, "", "outro-bucket", "", "CHAVE123", "segredo")
	if err := noBucket.Test(ctx); !errors.Is(err, ErrBucket) {
		t.Fatalf("bucket inexistente = %v", err)
	}
	if err := f.store(t, "").Put(ctx, "app12345", "x.tar.gz", s3PartSize*s3MaxParts+1, strings.NewReader("x")); err == nil || !strings.Contains(err.Error(), "partes") {
		t.Fatalf("acima do que o envio em partes aceita = %v", err)
	}
	for _, c := range [][4]string{{"", "", "", "k"}, {"", "", "b", ""}, {"ftp://x", "", "b", "k"}} {
		if _, err := NewS3(c[0], "", c[2], "", c[3], "s"); err == nil {
			t.Fatalf("%v deveria ser recusado", c)
		}
	}
}

func TestS3AddressingAndRegion(t *testing.T) {
	aws, err := NewS3("", "sa-east-1", "meu-bucket", "", "K", "S")
	if err != nil || aws.Endpoint != nil || aws.Region != "sa-east-1" {
		t.Fatalf("AWS = %+v %v", aws, err)
	}
	b2, _ := NewS3("https://s3.us-west-004.backblazeb2.com/", "", "b", "", "K", "S")
	if b2.Region != "us-west-004" || b2.Endpoint.Host != "s3.us-west-004.backblazeb2.com" {
		t.Fatalf("B2 = %+v", b2)
	}
	r2, _ := NewS3("https://abc123.r2.cloudflarestorage.com", "auto", "b", "x/y/", "K", "S")
	if r2.Region != "auto" || r2.Prefix != "x/y/" {
		t.Fatalf("R2 = %+v", r2)
	}
	if got := regionFrom(nil); got != "us-east-1" {
		t.Fatalf("padrão = %q", got)
	}
}

// Acima do limite do PUT simples o envio vai em partes lidas do fluxo e o arquivo chega inteiro (spec 007: o backup de um app de 5 GB
// passa do PUT simples de vários provedores).
func TestS3MultipartUploadAssemblesTheParts(t *testing.T) {
	oldAbove, oldPart := s3MultipartAbove, s3PartSize
	s3MultipartAbove, s3PartSize = 100, 40
	t.Cleanup(func() { s3MultipartAbove, s3PartSize = oldAbove, oldPart })
	f := newFakeS3(t)
	f.region = "us-east-1"
	ctx := context.Background()
	st := f.store(t, "")
	data := make([]byte, 250) // 6 partes de 40 e uma de 10
	for i := range data {
		data[i] = byte(i)
	}
	if err := st.Put(ctx, "app12345", "grande.avpub", int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.objects["app12345/grande.avpub"], data) || f.aborts != 0 || len(f.uploads) != 0 {
		t.Fatalf("o arquivo remontado difere (%d bytes, %d cancelamentos)", len(f.objects["app12345/grande.avpub"]), f.aborts)
	}
	exact := bytes.Repeat([]byte("z"), 120) // múltiplo exato da parte
	if err := st.Put(ctx, "app12345", "exato.avpub", 120, bytes.NewReader(exact)); err != nil || !bytes.Equal(f.objects["app12345/exato.avpub"], exact) {
		t.Fatalf("múltiplo da parte = %v", err)
	}
	small := []byte("pequeno") // abaixo do limite: PUT simples
	if err := st.Put(ctx, "app12345", "pequeno.avpub", int64(len(small)), bytes.NewReader(small)); err != nil || !bytes.Equal(f.objects["app12345/pequeno.avpub"], small) {
		t.Fatalf("envio simples = %v", err)
	}
}

func TestS3MultipartUploadIsCanceledWhenAPartFails(t *testing.T) {
	oldAbove, oldPart := s3MultipartAbove, s3PartSize
	s3MultipartAbove, s3PartSize = 100, 40
	t.Cleanup(func() { s3MultipartAbove, s3PartSize = oldAbove, oldPart })
	f := newFakeS3(t)
	f.region = "us-east-1"
	f.failPart = 3
	data := bytes.Repeat([]byte("d"), 250)
	if err := f.store(t, "").Put(context.Background(), "app12345", "grande.avpub", int64(len(data)), bytes.NewReader(data)); err == nil {
		t.Fatal("a falha de uma parte deve falhar o envio")
	}
	if f.aborts != 1 || len(f.uploads) != 0 {
		t.Fatalf("o envio em partes deveria ser cancelado no S3 (cancelamentos %d, abertos %d)", f.aborts, len(f.uploads))
	}
	if _, ok := f.objects["app12345/grande.avpub"]; ok {
		t.Fatal("nada pode ficar gravado depois da falha")
	}
}

package instancebackup

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/hkdf"
)

// Formato do arquivo cifrado: "AVBK1\0" | sal (16) | prefixo do nonce (4) | blocos. Cada bloco é [tamanho do texto cifrado (4, big-endian)]
// [AES-256-GCM do trecho de até chunkSize bytes]. O nonce do bloco é o prefixo mais o contador (8 bytes) e o dado autenticado marca o
// último bloco, então cortar, reordenar ou trocar blocos faz a abertura falhar. A chave do arquivo vem do HKDF da chave da plataforma
// (derivada da SECRET_KEY) com o sal do arquivo.
const (
	chunkSize = 64 << 10
	saltLen   = 16
	prefixLen = 4
	hkdfInfo  = "averitor/instance-backup/v1"
)

var magic = []byte("AVBK1\x00")

// ErrBadBackup indica arquivo que não é um backup do Averitor, está cortado ou adulterado, ou foi cifrado com outra SECRET_KEY.
var ErrBadBackup = errors.New("o arquivo não é um backup do Averitor deste SECRET_KEY, ou está corrompido")

func fileAEAD(key, salt []byte) (cipher.AEAD, error) {
	dk := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, key, salt, []byte(hkdfInfo)), dk); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(dk)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonceFor(prefix []byte, n uint64) []byte {
	nonce := make([]byte, 12)
	copy(nonce, prefix)
	binary.BigEndian.PutUint64(nonce[prefixLen:], n)
	return nonce
}

type encWriter struct {
	w      io.Writer
	aead   cipher.AEAD
	prefix []byte
	buf    []byte
	n      uint64
	closed bool
}

// NewEncryptWriter devolve um WriteCloser que cifra o que recebe em w; Close grava o último bloco e é obrigatório.
func NewEncryptWriter(w io.Writer, key []byte) (io.WriteCloser, error) {
	salt := make([]byte, saltLen)
	prefix := make([]byte, prefixLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rand.Reader, prefix); err != nil {
		return nil, err
	}
	aead, err := fileAEAD(key, salt)
	if err != nil {
		return nil, err
	}
	head := append(append(append([]byte{}, magic...), salt...), prefix...)
	if _, err := w.Write(head); err != nil {
		return nil, err
	}
	return &encWriter{w: w, aead: aead, prefix: prefix, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encWriter) flush(final bool) error {
	flag := byte(0)
	if final {
		flag = 1
	}
	sealed := e.aead.Seal(nil, nonceFor(e.prefix, e.n), e.buf, []byte{flag})
	e.n++
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(sealed)))
	if _, err := e.w.Write(l[:]); err != nil {
		return err
	}
	_, err := e.w.Write(sealed)
	e.buf = e.buf[:0]
	return err
}

func (e *encWriter) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		// o bloco cheio só sai quando chegam mais dados: o último precisa ser marcado como final no Close
		if len(e.buf) == chunkSize {
			if err := e.flush(false); err != nil {
				return 0, err
			}
		}
		n := min(chunkSize-len(e.buf), len(p))
		e.buf = append(e.buf, p[:n]...)
		p = p[n:]
	}
	return total, nil
}

func (e *encWriter) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	return e.flush(true)
}

type decReader struct {
	r      *bufio.Reader
	aead   cipher.AEAD
	prefix []byte
	n      uint64
	out    []byte
	done   bool
}

// NewDecryptReader abre um arquivo cifrado por NewEncryptWriter; erros de chave, corte ou adulteração viram ErrBadBackup.
func NewDecryptReader(r io.Reader, key []byte) (io.Reader, error) {
	br := bufio.NewReader(r)
	head := make([]byte, len(magic)+saltLen+prefixLen)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:len(magic)]) != string(magic) {
		return nil, ErrBadBackup
	}
	aead, err := fileAEAD(key, head[len(magic):len(magic)+saltLen])
	if err != nil {
		return nil, err
	}
	return &decReader{r: br, aead: aead, prefix: head[len(magic)+saltLen:]}, nil
}

func (d *decReader) Read(p []byte) (int, error) {
	for len(d.out) == 0 {
		if d.done {
			return 0, io.EOF
		}
		var l [4]byte
		if _, err := io.ReadFull(d.r, l[:]); err != nil {
			return 0, ErrBadBackup
		}
		size := binary.BigEndian.Uint32(l[:])
		if size < uint32(d.aead.Overhead()) || size > chunkSize+uint32(d.aead.Overhead()) {
			return 0, ErrBadBackup
		}
		sealed := make([]byte, size)
		if _, err := io.ReadFull(d.r, sealed); err != nil {
			return 0, ErrBadBackup
		}
		_, peekErr := d.r.Peek(1)
		last := errors.Is(peekErr, io.EOF)
		flag := byte(0)
		if last {
			flag = 1
		}
		plain, err := d.aead.Open(nil, nonceFor(d.prefix, d.n), sealed, []byte{flag})
		if err != nil {
			return 0, ErrBadBackup
		}
		d.n++
		d.out, d.done = plain, last
	}
	n := copy(p, d.out)
	d.out = d.out[n:]
	return n, nil
}

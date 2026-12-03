package recordings

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
)

// File format: "CCR1" | 8-byte random nonce prefix | chunks. Each chunk is up to 64 KiB of audio sealed with AES-256-GCM;
// its nonce is the prefix and the chunk number, and its additional data binds the recording id, the chunk number and
// whether it is the last chunk, so chunks cannot be reordered, swapped between recordings, or cut off unnoticed.

const (
	magic = "CCR1"
	chunk = 64 << 10
)

var ErrCorrupt = errors.New("recordings: file damaged or key wrong")

func gcm(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

type sealer struct {
	g      cipher.AEAD
	prefix [8]byte
	id     []byte
	n      uint32
}

func (s *sealer) nonce() []byte {
	nonce := make([]byte, 12)
	copy(nonce, s.prefix[:])
	binary.BigEndian.PutUint32(nonce[8:], s.n)
	return nonce
}

func (s *sealer) aad(last bool) []byte {
	a := make([]byte, 0, len(s.id)+5)
	a = append(a, s.id...)
	a = binary.BigEndian.AppendUint32(a, s.n)
	if last {
		return append(a, 1)
	}
	return append(a, 0)
}

type Writer struct {
	w   io.Writer
	s   sealer
	buf []byte
}

// NewWriter encrypts what is written to w for the recording id; Close writes the last chunk.
func NewWriter(w io.Writer, key, id []byte) (*Writer, error) {
	g, err := gcm(key)
	if err != nil {
		return nil, err
	}
	out := &Writer{w: w, s: sealer{g: g, id: id}, buf: make([]byte, 0, chunk)}
	if _, err := rand.Read(out.s.prefix[:]); err != nil {
		return nil, err
	}
	if _, err := w.Write(append([]byte(magic), out.s.prefix[:]...)); err != nil {
		return nil, err
	}
	return out, nil
}

func (w *Writer) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if len(w.buf) == chunk { // a full chunk is sealed only once more audio follows: the last one is sealed by Close
			if err := w.flush(false); err != nil {
				return 0, err
			}
		}
		n := min(chunk-len(w.buf), len(p))
		w.buf, p = append(w.buf, p[:n]...), p[n:]
	}
	return total, nil
}

func (w *Writer) flush(last bool) error {
	sealed := w.s.g.Seal(nil, w.s.nonce(), w.buf, w.s.aad(last))
	w.s.n++
	w.buf = w.buf[:0]
	_, err := w.w.Write(sealed)
	return err
}

func (w *Writer) Close() error { return w.flush(true) }

type Reader struct {
	r    *bufio.Reader
	s    sealer
	out  []byte
	done bool
}

func NewReader(r io.Reader, key, id []byte) (*Reader, error) {
	g, err := gcm(key)
	if err != nil {
		return nil, err
	}
	out := &Reader{r: bufio.NewReaderSize(r, chunk+64), s: sealer{g: g, id: id}}
	head := make([]byte, len(magic)+8)
	if _, err := io.ReadFull(out.r, head); err != nil || string(head[:4]) != magic {
		return nil, ErrCorrupt
	}
	copy(out.s.prefix[:], head[4:])
	return out, nil
}

func (r *Reader) Read(p []byte) (int, error) {
	for len(r.out) == 0 {
		if r.done {
			return 0, io.EOF
		}
		if err := r.next(); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.out)
	r.out = r.out[n:]
	return n, nil
}

func (r *Reader) next() error {
	sealed := make([]byte, chunk+r.s.g.Overhead())
	n, err := io.ReadFull(r.r, sealed)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrCorrupt
	}
	_, peek := r.r.Peek(1)
	last := n < len(sealed) || errors.Is(peek, io.EOF)
	plain, err := r.s.g.Open(nil, r.s.nonce(), sealed[:n], r.s.aad(last))
	if err != nil {
		return ErrCorrupt
	}
	r.s.n++
	r.out, r.done = plain, last
	return nil
}

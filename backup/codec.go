package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"filippo.io/age"
)

// Extension is the file extension of a backup
const Extension = ".db.gz"

// EncryptedExtension is appended to the name of an encrypted backup
const EncryptedExtension = ".age"

// scrypt cost 2^16 allocates 64 MiB, the next step is too tight for 512 MB devices
const encryptWorkFactor = 16

// maxDecodedSize protects against decompression bombs when restoring
const maxDecodedSize = 4 << 30

// ErrInvalidBackup is returned when the file is not an evcc backup
var ErrInvalidBackup = errors.New("not a valid backup file")

var (
	magicSqlite = []byte("SQLite format 3\x00")
	magicGzip   = []byte{0x1f, 0x8b}
)

// Encode compresses the plain database read from r into w
func Encode(w io.Writer, r io.Reader) error {
	zw := gzip.NewWriter(w)
	if _, err := io.Copy(zw, r); err != nil {
		return err
	}
	return zw.Close()
}

// Encrypt copies src to w as password protected age file
func Encrypt(w io.Writer, src io.Reader, password string) error {
	return encrypted(w, password, func(w io.Writer) error {
		_, err := io.Copy(w, src)
		return err
	})
}

// encrypted passes a writer to write, its content reaches w as password protected age file
func encrypted(w io.Writer, password string, write func(io.Writer) error) error {
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	recipient.SetWorkFactor(encryptWorkFactor)

	enc, err := age.Encrypt(w, recipient)
	// key derivation memory is not needed anymore, small devices can't wait for the gc
	debug.FreeOSMemory()
	if err != nil {
		return err
	}

	if err := write(enc); err != nil {
		return err
	}

	// writes the final chunk, without it restore rejects the file as truncated
	return enc.Close()
}

// Decode writes the plain database contained in the backup r to the new temporary file
// dst, which must not exist yet. Plain and compressed backups are detected automatically.
func Decode(r io.Reader, dst string) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	if err := decode(out, r); err != nil {
		out.Close()
		return err
	}

	return out.Close()
}

func decode(w io.Writer, r io.Reader) error {
	br := bufio.NewReader(r)
	head, _ := br.Peek(len(magicSqlite))

	if bytes.HasPrefix(head, magicGzip) {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidBackup, err)
		}
		// corrupt or truncated compressed data is an invalid backup, not a server error
		br = bufio.NewReader(invalidOnError{zr})
		head, _ = br.Peek(len(magicSqlite))
	}

	if !bytes.HasPrefix(head, magicSqlite) {
		return ErrInvalidBackup
	}

	n, err := io.Copy(w, io.LimitReader(br, maxDecodedSize+1))
	if err == nil && n > maxDecodedSize {
		err = fmt.Errorf("%w: database exceeds %d GB", ErrInvalidBackup, maxDecodedSize>>30)
	}
	return err
}

// invalidOnError marks read errors of compressed data as invalid backup
type invalidOnError struct {
	r io.Reader
}

func (r invalidOnError) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %w", ErrInvalidBackup, err)
	}
	return n, err
}

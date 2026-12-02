package nodehost

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
)

type UploadRequest struct {
	Digest string `json:"sha256"`
	Size   int64  `json:"size"`
}

// The only writable executable is agent.next; host and host.json are immutable
// to this protocol. The DynamicUser unit, not root, executes uploaded agents.
func upload(c Config, input io.Reader, output io.Writer) error {
	r := bufio.NewReaderSize(input, 4096)
	header, err := r.ReadSlice('\n')
	if err != nil {
		return err
	}
	var request UploadRequest
	if err := decode(bytes.NewReader(header), &request); err != nil {
		return err
	}
	if !digestPattern.MatchString(request.Digest) || request.Size <= 0 || request.Size > 512<<20 {
		return errScope
	}
	folder := "/opt/s-ui-nodes/" + c.Slot()
	if err := securePath(folder, true); err != nil {
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := "agent.upload-" + hex.EncodeToString(nonce[:])
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	defer root.Remove(name)
	compressed, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer compressed.Close()
	compressed.Multistream(false)
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(compressed, request.Size+1))
	if err != nil || n != request.Size || hex.EncodeToString(hash.Sum(nil)) != request.Digest {
		return errors.New("agent checksum mismatch")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := root.Rename(name, "agent.next"); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(map[string]bool{"verified": true})
}

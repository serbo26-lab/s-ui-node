package nodes

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"
	"time"
)

func TestLiveProvisionCompressedArtifactAndInterruptedReceiver(t *testing.T) {
	body := bytes.Repeat([]byte("verified-node-artifact\n"), 100000)
	if err := compressedAgentStream(bytes.NewReader(body), func(input io.Reader) error {
		source, err := gzip.NewReader(input)
		if err != nil {
			return err
		}
		defer source.Close()
		actual, err := io.ReadAll(source)
		if err == nil && !bytes.Equal(actual, body) {
			t.Error("artifact changed in transport")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("receiver interrupted")
	done := make(chan error, 1)
	go func() { done <- compressedAgentStream(bytes.NewReader(body), func(io.Reader) error { return failure }) }()
	select {
	case err := <-done:
		if !errors.Is(err, failure) {
			t.Fatal("lost receiver error", err)
		}
	case <-time.After(time.Second):
		t.Fatal("compression worker leaked after SSH failure")
	}
}

func TestCompressedAgentStreamCoalescesSSHChunks(t *testing.T) {
	var body []byte
	for i := 0; i < 65536; i++ {
		body = fmt.Appendf(body, "section-%d of the fixture archive\n", i)
	}
	var want bytes.Buffer
	gzipWriter, err := gzip.NewWriterLevel(&want, gzip.BestSpeed)
	requireNodeTestSuccess(t, err)
	_, err = gzipWriter.Write(body)
	requireNodeTestSuccess(t, err)
	requireNodeTestSuccess(t, gzipWriter.Close())
	var got bytes.Buffer
	chunks := 0
	err = compressedAgentStream(bytes.NewReader(body), func(r io.Reader) error {
		packet := make([]byte, 32<<10)
		for {
			n, readErr := r.Read(packet)
			if n > 0 {
				chunks++
				got.Write(packet[:n])
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	})
	requireNodeTestSuccess(t, err)
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatal("wire format changed")
	}
	// Leave room for short reads while catching the previous hundreds of
	// tiny writes. The wire bytes must remain identical.
	t.Logf("read %d compressed bytes in %d chunks", got.Len(), chunks)
	if chunks > got.Len()/(8<<10)+1 {
		t.Fatalf("%d SSH chunks for %d compressed bytes", chunks, got.Len())
	}
}

func TestCompressedAgentStreamPreservesSourceFailure(t *testing.T) {
	failure := errors.New("source interrupted")
	body := io.MultiReader(bytes.NewReader([]byte("partial")), iotest.ErrReader(failure))
	err := compressedAgentStream(body, func(r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	})
	if !errors.Is(err, failure) {
		t.Fatalf("missing source error: %v", err)
	}
}

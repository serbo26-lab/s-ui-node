package core

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestBoundedLogFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	writer := &boundedLogFile{file: f, limit: 16}
	for _, entry := range []string{"old diagnostic\n", "new entry\n", "this single entry exceeds the budget\n"} {
		if n, err := writer.Write([]byte(entry)); err != nil || n != len(entry) {
			t.Fatal(n, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "new entry\n" {
		t.Fatalf("retained log %q: %v", data, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Go(func() {
			if _, err := writer.Write([]byte("event\n")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	info, err := f.Stat()
	if err != nil || info.Size() > 16 {
		t.Fatal("concurrent logs exceeded budget", err)
	}
}

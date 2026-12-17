package conpty

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Kakels that start at once for the first time all put the same files in
// the same place, and all find them there.
func TestManyPlaceOneFileAtOnce(t *testing.T) {
	data := bytes.Repeat([]byte("OpenConsole"), 100_000)
	for range 20 {
		path := filepath.Join(t.TempDir(), "OpenConsole.exe")
		var all sync.WaitGroup
		for range 12 {
			all.Go(func() {
				if err := place(path, data); err != nil {
					t.Error(err)
				}
			})
		}
		all.Wait()
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("it holds %d bytes of %d, %v", len(got), len(data), err)
		}
	}
}

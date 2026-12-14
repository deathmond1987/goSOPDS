package torrent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLibStoragePiecesReadyAndFreeUnneeded(t *testing.T) {
	tmp := t.TempDir()
	st := newLibStorage(tmp, tmp, discardLogger())
	piecesDir := filepath.Join(tmp, "pieces")
	writePiece := func(idx int, data string) {
		p := storeFilePath(piecesDir, idx)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writePiece(1, "aaaa")
	writePiece(2, "bbbb")
	st.mu.Lock()
	st.piecesDir = piecesDir
	st.inStore = map[int]bool{1: true, 2: true}
	st.have = []bool{true, false, false, false}
	st.mu.Unlock()

	if !st.PiecesReady(0, 1) {
		t.Fatal("piece 0 should be ready via have")
	}
	if !st.PiecesReady(1, 3) {
		t.Fatal("pieces 1-2 should be ready via store")
	}
	if st.PiecesReady(0, 4) {
		t.Fatal("piece 3 is missing")
	}

	fh, err := os.Open(storeFilePath(piecesDir, 1))
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.handles[1] = fh
	st.mu.Unlock()

	if freed := st.FreeUnneeded(map[int]bool{2: true}); freed != 1 {
		t.Fatalf("freed = %d, want 1", freed)
	}
	st.mu.Lock()
	_, h1 := st.handles[1]
	in1 := st.inStore[1]
	in2 := st.inStore[2]
	st.mu.Unlock()
	if h1 || in1 {
		t.Fatal("piece 1 still tracked")
	}
	if !in2 {
		t.Fatal("piece 2 should be kept")
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 1)); !os.IsNotExist(err) {
		t.Fatalf("piece 1 file should be removed, err = %v", err)
	}
	if _, err := os.Stat(storeFilePath(piecesDir, 2)); err != nil {
		t.Fatalf("piece 2 file should remain: %v", err)
	}
}

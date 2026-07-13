package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

const workspaceLimit = 1 << 20
const workspaceFile = ".bydlak/workspace.json"

func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(s.Root)))
	// A still-open page may outlive its server and find a different checkout on the same port.
	if r.Method == http.MethodPut && r.Header.Get("X-Workspace-Key") != key {
		http.Error(w, "workspace changed; reload before saving", http.StatusConflict)
		return
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		http.Error(w, "workspace unavailable", 500)
		return
	}
	defer func() { _ = root.Close() }()
	if r.Method != http.MethodPut {
		f, err := root.Open(workspaceFile)
		w.Header().Set("X-Workspace-Key", key)
		if errors.Is(err, os.ErrNotExist) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			http.Error(w, "cannot open layout", 500)
			return
		}
		defer func() { _ = f.Close() }()
		b, err := io.ReadAll(io.LimitReader(f, workspaceLimit+1))
		if err != nil || len(b) > workspaceLimit {
			http.Error(w, "cannot read layout", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, workspaceLimit))
	if err != nil {
		http.Error(w, "cannot read layout body", http.StatusRequestEntityTooLarge)
		return
	}
	var envelope struct {
		Version int
		Layout  map[string]json.RawMessage
	}
	if json.Unmarshal(b, &envelope) != nil || envelope.Version != 1 || envelope.Layout == nil {
		http.Error(w, "invalid workspace layout", 400)
		return
	}
	if err = writeWorkspace(root, b); err != nil {
		http.Error(w, "cannot save layout", 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeWorkspace(root *os.Root, b []byte) error {
	dir := filepath.Dir(workspaceFile)
	if err := root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	name := filepath.Join(dir, ".layout-"+rand.Text())
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(name) }()
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(name, workspaceFile)
}

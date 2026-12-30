// The gateway's code-intelligence door (KTD20): the status chip and index
// panel poll GET /api/index, search through GET /api/index/search, and
// restart or purge the engine. Each route is registered only when the host
// injects its handler; a build without the engine injects none, so they 404.
// All are same-origin: a drive-by page must neither read the workspace's
// code through search nor bounce the engine.

package gateway

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
)

// indexQueryMax bounds a search query from the panel.
const indexQueryMax = 1000

func (s *Server) handleIndexStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.IndexStatus(r.Context()))
}

func (s *Server) handleIndexSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	args := codeintel.SearchArgs{Query: strings.TrimSpace(q.Get("q")), Path: q.Get("path")}
	if args.Query == "" {
		http.Error(w, "q is required", http.StatusBadRequest)
		return
	}
	if len(args.Query) > indexQueryMax {
		http.Error(w, "query too long", http.StatusBadRequest)
		return
	}
	if b := q.Get("budget"); b != "" {
		n, err := strconv.Atoi(b)
		if err != nil || n <= 0 {
			http.Error(w, "budget must be a positive number", http.StatusBadRequest)
			return
		}
		args.Budget = n
	}
	res, err := s.IndexSearch(r.Context(), args)
	if err != nil {
		// The engine being down or the path being blocked is the user's
		// answer, not a server fault: the panel shows the message.
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleIndexRestart(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.IndexRestart(r.Context()))
}

func (s *Server) handleIndexPurge(w http.ResponseWriter, r *http.Request) {
	st, err := s.IndexPurge(r.Context())
	if errors.Is(err, codeintel.ErrIndexOff) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, st)
}

// IndexHandlers wires the index routes to one workspace's supervisor: dir is
// the folder the web UI opened, check its agent-ignore guard.
func (s *Server) IndexHandlers(sup *codeintel.Supervisor, dir string, check codeintel.PathCheck) {
	s.IndexStatus = func(ctx context.Context) codeintel.UIStatus { return sup.UIStatus(ctx, dir) }
	s.IndexSearch = func(ctx context.Context, a codeintel.SearchArgs) (codeintel.UISearch, error) {
		return codeintel.Search(ctx, sup, dir, check, a)
	}
	s.IndexRestart = func(ctx context.Context) codeintel.UIStatus {
		sup.RestartNow()
		return sup.UIStatus(ctx, dir)
	}
	s.IndexPurge = func(ctx context.Context) (codeintel.UIStatus, error) {
		if _, err := sup.Purge(); err != nil {
			return codeintel.UIStatus{}, err
		}
		return sup.UIStatus(ctx, dir), nil
	}
}

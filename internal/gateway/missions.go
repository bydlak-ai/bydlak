package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/bydlak-ai/bydlak/internal/plan"
)

func (s *Server) handleMission(w http.ResponseWriter, r *http.Request) {
	if s.Missions.Enabled() {
		w.Header().Set("X-Bydlak-Missions", "enabled")
	}
	if r.Method == http.MethodPost && r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	owner := r.PathValue("id")
	var status plan.MissionStatus
	var err error
	if r.Method == http.MethodGet {
		status, err = s.Missions.Status(r.Context(), owner)
	} else {
		var req struct {
			Operation  string
			Generation uint64
			Contract   *plan.MissionContract
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		d.DisallowUnknownFields()
		if err := d.Decode(&req); err != nil {
			http.Error(w, "invalid mission request", http.StatusBadRequest)
			return
		}
		if err := d.Decode(new(any)); err != io.EOF {
			http.Error(w, "expected one mission request", http.StatusBadRequest)
			return
		}
		if req.Operation == "start" {
			if req.Contract == nil {
				http.Error(w, "start requires a contract", http.StatusBadRequest)
				return
			}
			status, err = s.Missions.Start(r.Context(), owner, *req.Contract)
		} else {
			status, err = s.Missions.Update(r.Context(), owner, req.Operation, req.Generation, req.Contract)
		}
	}
	if err != nil {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, sql.ErrNoRows):
			code = http.StatusNotFound
		case errors.Is(err, plan.ErrMissionConflict):
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(status)
}

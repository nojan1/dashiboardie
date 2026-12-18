package api

import (
	"log/slog"
	"net/http"

	"dashiboardie/internal/commands"
)

func (s *Server) listCommands(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]commands.Command{"commands": s.commands.List()})
}

func (s *Server) runCommand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.commands == nil {
		http.NotFound(w, r)
		return
	}
	if err := s.commands.Do(r.Context(), id); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) restartUnit(w http.ResponseWriter, r *http.Request) {
	unit := r.PathValue("unit")
	if err := s.units.Restart(r.Context(), unit); err != nil {
		writeError(w, statusFor(err), err)
		return
	}
	slog.Info("restarted failed unit", "unit", unit)
	w.WriteHeader(http.StatusNoContent)
}

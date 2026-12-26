package web

import (
	"net/http"

	"copper_control_plane/internal/store"
)

func (s *Server) handleAPIBatchSettings(w http.ResponseWriter, _ *http.Request) {
	rt, err := s.store.GetBatchRuntime()
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{
			"ok": false, "error": err.Error(),
		})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"settings": rt,
		"limits": map[string]any{
			"max_executors":       store.MaxBatchExecutors,
			"max_power_executors": store.MaxPowerBatchExecutors,
		},
	})
}

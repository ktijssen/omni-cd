package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"omni-cd/internal/inventory"
	"omni-cd/internal/state"
)

// handleInventory creates (POST), updates (PUT) and deletes (DELETE) planned
// machines. Their network patches are written to Omni by the inventory
// reconciler once a machine with the entry's MAC registers.
func (s *Server) handleInventory(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req inventory.Entry
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	user := s.sessionIdentity(r)

	switch r.Method {
	case http.MethodPost:
		created, err := s.appState.CreateInventoryEntry(req)
		if err != nil {
			writeInventoryError(w, err)
			return
		}
		s.appState.AppendAudit(state.AuditEntry{User: user, Action: "machine-create", Resource: created.DisplayName(), Kind: "machine"})
		writeJSON(w, http.StatusCreated, created)
	case http.MethodPut:
		if req.ID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		if err := s.appState.UpdateInventoryEntry(req); err != nil {
			writeInventoryError(w, err)
			return
		}
		resource := strings.TrimSpace(req.Name)
		if resource == "" {
			resource, _ = inventory.NormalizeMAC(req.MAC)
		}
		s.appState.AppendAudit(state.AuditEntry{User: user, Action: "machine-update", Resource: resource, Kind: "machine"})
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	case http.MethodDelete:
		if req.ID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
			return
		}
		name, err := s.appState.DeleteInventoryEntry(req.ID)
		if err != nil {
			writeInventoryError(w, err)
			return
		}
		s.appState.AppendAudit(state.AuditEntry{User: user, Action: "machine-delete", Resource: name, Kind: "machine"})
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func writeInventoryError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, state.ErrInventoryEntryNotFound) {
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// handleLabelRules creates (POST), updates (PUT) and deletes (DELETE) label
// rules. The inventory reconciler sets their labels on every machine whose
// LLDP neighbors match.
func (s *Server) handleLabelRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req inventory.LabelRule
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	user := s.sessionIdentity(r)
	if r.Method != http.MethodPost && req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}

	switch r.Method {
	case http.MethodPost:
		created, err := s.appState.CreateLabelRule(req)
		if err != nil {
			writeLabelRuleError(w, err)
			return
		}
		s.appState.AppendAudit(state.AuditEntry{User: user, Action: "label-rule-create", Resource: created.Name, Kind: "label-rule"})
		writeJSON(w, http.StatusCreated, created)
	case http.MethodPut:
		if err := s.appState.UpdateLabelRule(req); err != nil {
			writeLabelRuleError(w, err)
			return
		}
		s.appState.AppendAudit(state.AuditEntry{User: user, Action: "label-rule-update", Resource: strings.TrimSpace(req.Name), Kind: "label-rule"})
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	case http.MethodDelete:
		name, err := s.appState.DeleteLabelRule(req.ID)
		if err != nil {
			writeLabelRuleError(w, err)
			return
		}
		s.appState.AppendAudit(state.AuditEntry{User: user, Action: "label-rule-delete", Resource: name, Kind: "label-rule"})
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func writeLabelRuleError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, state.ErrLabelRuleNotFound) {
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// handleLLDPRefresh asks the LLDP reader to read a machine's neighbors now
// (body {"id": "<machine UUID>"}), or every machine's when id is empty.
// LLDP is otherwise only read when a machine's status changes and every 30
// minutes, so a cable moved on a running machine may show late without it.
func (s *Server) handleLLDPRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	s.appState.RequestLLDPRefresh(strings.TrimSpace(req.ID))
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "ok"})
}

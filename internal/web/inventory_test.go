package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"omni-cd/internal/inventory"
	"omni-cd/internal/omni"
	"omni-cd/internal/state"
)

func doInv(t *testing.T, s *Server, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleInventory(rec, httptest.NewRequest(method, "/api/inventory", strings.NewReader(body)))
	return rec
}

func TestHandleInventory_Lifecycle(t *testing.T) {
	s := &Server{appState: state.New(100, "", true, nil)}

	rec := doInv(t, s, http.MethodPost, `{"name":"node-a1","mac":"AA-BB-CC-DD-EE-01","address":"10.0.12.11/24","gateway":"10.0.12.1","nameservers":["1.1.1.1",""]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created inventory.Entry
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" || created.MAC != "aa:bb:cc:dd:ee:01" || len(created.Nameservers) != 1 {
		t.Fatalf("created = %+v (%v)", created, err)
	}

	for name, body := range map[string]string{
		"duplicate MAC":     `{"name":"other","mac":"aa:bb:cc:dd:ee:01","address":"10.0.12.12/24"}`,
		"duplicate address": `{"name":"other","mac":"aa:bb:cc:dd:ee:02","address":"10.0.12.11/16"}`,
		"duplicate name":    `{"name":"NODE-A1","mac":"aa:bb:cc:dd:ee:02","address":"10.0.12.12/24"}`,
		"bad gateway":       `{"name":"other","mac":"aa:bb:cc:dd:ee:02","address":"10.0.12.12/24","gateway":"10.0.99.1"}`,
		"bad mac":           `{"name":"other","mac":"nope","address":"10.0.12.12/24"}`,
		"duplicate unnamed": `{"mac":"aa:bb:cc:dd:ee:01","address":"10.0.12.13/24"}`,
	} {
		if rec := doInv(t, s, http.MethodPost, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d (%s), want 400", name, rec.Code, rec.Body)
		}
	}

	// Name is optional, and two unnamed entries do not clash.
	for _, mac := range []string{"aa:bb:cc:dd:ee:03", "aa:bb:cc:dd:ee:04"} {
		rec := doInv(t, s, http.MethodPost, `{"mac":"`+mac+`","address":"10.0.12.`+mac[len(mac)-1:]+`3/24"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("unnamed %s: %d %s", mac, rec.Code, rec.Body)
		}
		var e inventory.Entry
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if rec := doInv(t, s, http.MethodDelete, `{"id":"`+e.ID+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("delete unnamed: %d", rec.Code)
		}
	}

	upd := `{"id":"` + created.ID + `","name":"node-a1","mac":"aa:bb:cc:dd:ee:01","address":"10.0.12.21/24","gateway":"10.0.12.1"}`
	if rec := doInv(t, s, http.MethodPut, upd); rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if got := s.appState.GetInventoryEntries(); len(got) != 1 || got[0].Address != "10.0.12.21/24" || got[0].Nameservers != nil {
		t.Fatalf("after update: %+v", got)
	}
	// The patch names the interface, so it is only shown once the machine
	// with the MAC is known.
	if v := s.appState.Snapshot().Inventory; len(v) != 1 || v[0].Status.State == "" || v[0].Patch != "" {
		t.Errorf("snapshot view before the machine registers = %+v", v)
	}
	s.appState.SetMachines([]omni.Machine{{ID: "m1", Links: []omni.MachineLink{{Name: "eno1", MAC: "AA:BB:CC:DD:EE:01"}}}})
	if v := s.appState.Snapshot().Inventory; len(v) != 1 || !strings.Contains(v[0].Patch, "name: eno1") || !strings.Contains(v[0].Patch, "10.0.12.21/24") {
		t.Errorf("snapshot view after the machine registered = %+v", v)
	}

	if rec := doInv(t, s, http.MethodPut, `{"id":"nope","name":"x","mac":"aa:bb:cc:dd:ee:09","address":"10.0.12.9/24"}`); rec.Code != http.StatusNotFound {
		t.Errorf("update unknown: %d", rec.Code)
	}
	if rec := doInv(t, s, http.MethodDelete, `{"id":"`+created.ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := doInv(t, s, http.MethodGet, ``); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}

	actions := map[string]bool{}
	for _, e := range s.appState.GetAuditLog() {
		actions[e.Action] = true
	}
	for _, a := range []string{"machine-create", "machine-update", "machine-delete"} {
		if !actions[a] {
			t.Errorf("audit log missing %q", a)
		}
	}
}

func TestHandleInventory_LLDP(t *testing.T) {
	s := &Server{appState: state.New(100, "", true, nil)}
	body := `{"lldp":{"switch":"leaf-01","port":"Ethernet12"},"interface":"enp1s0f1","address":"10.0.12.11/24"}`
	rec := doInv(t, s, http.MethodPost, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create LLDP entry: %d %s", rec.Code, rec.Body)
	}
	if rec := doInv(t, s, http.MethodPost, `{"lldp":{"switch":"LEAF-01","port":"Ethernet12"},"address":"10.0.12.12/24"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("duplicate switch port: %d %s", rec.Code, rec.Body)
	}
	if rec := doInv(t, s, http.MethodPost, `{"lldp":{"switch":"leaf-01","port":"Ethernet13"},"address":"10.0.12.12/24"}`); rec.Code != http.StatusCreated {
		t.Errorf("second LLDP entry: %d %s", rec.Code, rec.Body)
	}
	if rec := doInv(t, s, http.MethodPost, `{"mac":"aa:bb:cc:dd:ee:01","lldp":{"switch":"leaf-01","port":"Ethernet14"},"address":"10.0.12.14/24"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("MAC and LLDP together: %d", rec.Code)
	}
}

func TestHandleInventory_Labels(t *testing.T) {
	s := &Server{appState: state.New(100, "", true, nil)}
	rec := doInv(t, s, http.MethodPost, `{"mac":"aa:bb:cc:dd:ee:01","address":"10.0.12.11/24","labels":{" rack ":"a1","role":"worker"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with labels: %d %s", rec.Code, rec.Body)
	}
	if got := s.appState.GetInventoryEntries()[0].Labels; len(got) != 2 || got["rack"] != "a1" {
		t.Errorf("stored labels = %v", got)
	}
	for name, body := range map[string]string{
		"omni system label": `{"mac":"aa:bb:cc:dd:ee:02","address":"10.0.12.12/24","labels":{"omni.sidero.dev/cluster":"x"}}`,
		"bad value":         `{"mac":"aa:bb:cc:dd:ee:02","address":"10.0.12.12/24","labels":{"rack":"a 1"}}`,
	} {
		if rec := doInv(t, s, http.MethodPost, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", name, rec.Code)
		}
	}
}

func TestHandleLabelRules_Lifecycle(t *testing.T) {
	s := &Server{appState: state.New(100, "", true, nil)}
	do := func(method, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleLabelRules(rec, httptest.NewRequest(method, "/api/inventory/label-rules", strings.NewReader(body)))
		return rec
	}

	rec := do(http.MethodPost, `{"name":" Amsterdam ","switch":"ams-*-tor*","labels":{"site":"ams","rack":"{1}"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created inventory.LabelRule
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" || created.Name != "Amsterdam" {
		t.Fatalf("created = %+v (%v)", created, err)
	}
	for name, body := range map[string]string{
		"duplicate name": `{"name":"amsterdam","switch":"x","labels":{"a":"b"}}`,
		"no labels":      `{"name":"x","switch":"x"}`,
		"bad capture":    `{"name":"x","switch":"ams","labels":{"rack":"{1}"}}`,
	} {
		if rec := do(http.MethodPost, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d (%s), want 400", name, rec.Code, rec.Body)
		}
	}

	// The view shows the machines a rule matches.
	s.appState.SetMachines([]omni.Machine{{ID: "m1", Hostname: "ams-a1-01"}})
	s.appState.SetLLDP("m1", "ok", []omni.LLDPNeighbor{{Link: "eth0", SystemName: "ams-r01-tor1", PortID: "Ethernet1"}})
	views := s.appState.Snapshot().LabelRules
	if len(views) != 1 || len(views[0].Machines) != 1 || views[0].Machines[0].Labels["rack"] != "r01" {
		t.Fatalf("views = %+v", views)
	}

	upd := `{"id":"` + created.ID + `","name":"Amsterdam","switch":"ams-*","labels":{"site":"ams"}}`
	if rec := do(http.MethodPut, upd); rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodPut, `{"id":"nope","name":"x","switch":"x","labels":{"a":"b"}}`); rec.Code != http.StatusNotFound {
		t.Errorf("update unknown: %d", rec.Code)
	}
	if rec := do(http.MethodDelete, `{"id":"`+created.ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := s.appState.GetLabelRules(); len(got) != 0 {
		t.Errorf("rules after delete = %+v", got)
	}
}

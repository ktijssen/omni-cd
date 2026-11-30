package state_test

import (
	"testing"

	"omni-cd/internal/inventory"
	"omni-cd/internal/state"
)

func TestInventoryBindings(t *testing.T) {
	s := state.New(100, "", true, nil)
	e, err := s.CreateInventoryEntry(inventory.Entry{MAC: "aa:bb:cc:dd:ee:01", Address: "10.0.12.11/24", MachineID: "spoofed"})
	if err != nil {
		t.Fatal(err)
	}
	if e.MachineID != "" {
		t.Errorf("create must ignore a client-supplied machineId, got %q", e.MachineID)
	}

	s.BindInventory(map[string]string{e.ID: "m1"})
	if got := s.GetInventoryEntries()[0].MachineID; got != "m1" {
		t.Fatalf("after bind = %q", got)
	}

	// Editing the address keeps the binding; changing the MAC drops it.
	e.Address = "10.0.12.21/24"
	e.MachineID = ""
	if err := s.UpdateInventoryEntry(e); err != nil {
		t.Fatal(err)
	}
	if got := s.GetInventoryEntries()[0].MachineID; got != "m1" {
		t.Errorf("binding lost on address edit: %q", got)
	}
	e.MAC = "aa:bb:cc:dd:ee:02"
	if err := s.UpdateInventoryEntry(e); err != nil {
		t.Fatal(err)
	}
	if got := s.GetInventoryEntries()[0].MachineID; got != "" {
		t.Errorf("binding kept after MAC change: %q", got)
	}

	s.BindInventory(map[string]string{e.ID: "m2"})
	s.ResetInventoryBindings()
	if got := s.GetInventoryEntries()[0].MachineID; got != "" {
		t.Errorf("binding kept after instance reset: %q", got)
	}

	removed := s.RemoveInventoryEntries([]string{e.ID, "unknown"})
	if len(removed) != 1 || removed[0].ID != e.ID || len(s.GetInventoryEntries()) != 0 {
		t.Errorf("removed=%+v left=%+v", removed, s.GetInventoryEntries())
	}
}

func TestInventoryAppliedLabels(t *testing.T) {
	s := state.New(100, "", true, nil)
	e, err := s.CreateInventoryEntry(inventory.Entry{MAC: "aa:bb:cc:dd:ee:01", Address: "10.0.12.11/24",
		Labels: map[string]string{"rack": "a1", "role": "worker"}, AppliedLabels: map[string]string{"spoofed": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if e.AppliedLabels != nil {
		t.Errorf("create must ignore client-supplied appliedLabels: %v", e.AppliedLabels)
	}

	s.BindInventory(map[string]string{e.ID: "m1"})
	s.SetAppliedLabels(map[string]map[string]string{e.ID: {"rack": "a1", "role": "worker"}})

	// Editing the address keeps the record.
	e.Address = "10.0.12.21/24"
	if err := s.UpdateInventoryEntry(e); err != nil {
		t.Fatal(err)
	}
	if got := s.GetInventoryEntries()[0].AppliedLabels; len(got) != 2 {
		t.Errorf("record lost on edit: %v", got)
	}

	// A label removed in Omni is removed from the entry and the record.
	changed := s.RemoveInventoryLabels(map[string][]string{e.ID: {"rack"}})
	got := s.GetInventoryEntries()[0]
	if len(changed) != 1 || got.Labels["rack"] != "" || len(got.Labels) != 1 || len(got.AppliedLabels) != 1 {
		t.Errorf("after removal: changed=%v entry=%+v", changed, got)
	}

	// Bound to another machine: the record no longer applies.
	s.BindInventory(map[string]string{e.ID: "m2"})
	if got := s.GetInventoryEntries()[0].AppliedLabels; got != nil {
		t.Errorf("record kept after rebinding: %v", got)
	}
}

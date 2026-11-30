package state

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"strings"

	"omni-cd/internal/inventory"
)

// ErrInventoryEntryNotFound is returned for an unknown inventory entry ID.
var ErrInventoryEntryNotFound = errors.New("machine not found in inventory")

// InventoryEntryView is an inventory entry plus its computed status and the
// patch Omni CD sends for it, as shown in the UI.
type InventoryEntryView struct {
	inventory.Entry
	Status inventory.Status `json:"status"`
	Patch  string           `json:"patch,omitempty"`
}

// GetInventoryEntries returns a copy of the planned machines.
func (s *AppState) GetInventoryEntries() []inventory.Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneEntries(s.inventory)
}

// CreateInventoryEntry validates e, gives it an ID and stores it.
func (s *AppState) CreateInventoryEntry(e inventory.Entry) (inventory.Entry, error) {
	if err := prepareEntry(&e); err != nil {
		return inventory.Entry{}, err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return inventory.Entry{}, err
	}
	e.ID = hex.EncodeToString(b)
	e.MachineID = "" // set by the reconciler only
	e.AppliedLabels = nil

	s.mu.Lock()
	if err := s.checkEntryLocked(e); err != nil {
		s.mu.Unlock()
		return inventory.Entry{}, err
	}
	s.inventory = append(s.inventory, cloneEntry(e))
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	s.RequestInventorySync()
	return e, nil
}

// UpdateInventoryEntry replaces the entry with e.ID.
func (s *AppState) UpdateInventoryEntry(e inventory.Entry) error {
	if err := prepareEntry(&e); err != nil {
		return err
	}
	s.mu.Lock()
	idx := s.entryIndexLocked(e.ID)
	if idx < 0 {
		s.mu.Unlock()
		return ErrInventoryEntryNotFound
	}
	if err := s.checkEntryLocked(e); err != nil {
		s.mu.Unlock()
		return err
	}
	// The binding is Omni CD's; keep it unless the entry now names a
	// different interface.
	e.MachineID, e.AppliedLabels = "", nil
	if sameIdentity(s.inventory[idx], e) {
		e.MachineID = s.inventory[idx].MachineID
		e.AppliedLabels = maps.Clone(s.inventory[idx].AppliedLabels)
	}
	s.inventory[idx] = cloneEntry(e)
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	s.RequestInventorySync()
	return nil
}

// DeleteInventoryEntry removes the entry and returns its name.
func (s *AppState) DeleteInventoryEntry(id string) (string, error) {
	s.mu.Lock()
	idx := s.entryIndexLocked(id)
	if idx < 0 {
		s.mu.Unlock()
		return "", ErrInventoryEntryNotFound
	}
	name := s.inventory[idx].DisplayName()
	s.inventory = append(s.inventory[:idx], s.inventory[idx+1:]...)
	delete(s.inventoryStatus, id)
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	s.RequestInventorySync()
	return name, nil
}

// BindInventory records the machine each entry was matched to (entry ID ->
// machine UUID).
func (s *AppState) BindInventory(bind map[string]string) {
	if len(bind) == 0 {
		return
	}
	s.mu.Lock()
	for i := range s.inventory {
		if id, ok := bind[s.inventory[i].ID]; ok {
			if s.inventory[i].MachineID != id {
				// Labels confirmed on the previous machine say nothing about
				// the new one.
				s.inventory[i].AppliedLabels = nil
			}
			s.inventory[i].MachineID = id
		}
	}
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
}

// RemoveInventoryEntries deletes entries by ID and returns the removed ones.
func (s *AppState) RemoveInventoryEntries(ids []string) []inventory.Entry {
	if len(ids) == 0 {
		return nil
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		drop[id] = true
	}
	s.mu.Lock()
	var removed []inventory.Entry
	kept := s.inventory[:0]
	for _, e := range s.inventory {
		if drop[e.ID] {
			removed = append(removed, e)
			delete(s.inventoryStatus, e.ID)
			continue
		}
		kept = append(kept, e)
	}
	s.inventory = kept
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	return removed
}

// RemoveInventoryLabels drops label keys (entry ID -> keys) from entries,
// because they were removed from the machine in Omni. It returns the names of
// the changed entries with the removed keys.
func (s *AppState) RemoveInventoryLabels(removed map[string][]string) map[string][]string {
	if len(removed) == 0 {
		return nil
	}
	out := make(map[string][]string)
	s.mu.Lock()
	for i := range s.inventory {
		keys := removed[s.inventory[i].ID]
		if len(keys) == 0 {
			continue
		}
		e := &s.inventory[i]
		for _, k := range keys {
			delete(e.Labels, k)
			delete(e.AppliedLabels, k)
		}
		if len(e.Labels) == 0 {
			e.Labels = nil
		}
		if len(e.AppliedLabels) == 0 {
			e.AppliedLabels = nil
		}
		out[e.DisplayName()] = keys
	}
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
	return out
}

// SetAppliedLabels records the labels confirmed on each entry's machine
// (entry ID -> labels).
func (s *AppState) SetAppliedLabels(applied map[string]map[string]string) {
	if len(applied) == 0 {
		return
	}
	s.mu.Lock()
	for i := range s.inventory {
		if l, ok := applied[s.inventory[i].ID]; ok {
			s.inventory[i].AppliedLabels = maps.Clone(l)
		}
	}
	s.mu.Unlock()
	s.save()
}

// ResetInventoryBindings forgets which machine each entry was matched to.
// Called when the Omni instance changes, so machines missing from the new
// instance do not count as deleted.
func (s *AppState) ResetInventoryBindings() {
	s.mu.Lock()
	for i := range s.inventory {
		s.inventory[i].MachineID = ""
		s.inventory[i].AppliedLabels = nil
	}
	s.inventoryStatus = nil
	s.inventoryVersion++
	s.mu.Unlock()
	s.save()
	s.notifyChange()
}

// SetInventoryStatus stores the statuses computed by the inventory
// reconciler, keyed by entry ID.
func (s *AppState) SetInventoryStatus(statuses map[string]inventory.Status) {
	s.mu.Lock()
	if maps.Equal(s.inventoryStatus, statuses) {
		s.mu.Unlock()
		return
	}
	s.inventoryStatus = maps.Clone(statuses)
	s.inventoryVersion++
	s.mu.Unlock()
	s.notifyChange()
}

// InventoryVersion changes whenever entries or their statuses change.
func (s *AppState) InventoryVersion() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.inventoryVersion
}

// inventoryViewsLocked builds the UI view of every entry. Caller holds s.mu.
func (s *AppState) inventoryViewsLocked() []InventoryEntryView {
	out := make([]InventoryEntryView, 0, len(s.inventory))
	machines := s.machinesWithLLDPLocked()
	for _, e := range s.inventory {
		st, ok := s.inventoryStatus[e.ID]
		if !ok {
			st = inventory.Status{State: inventory.StatePending, Message: "Waiting for the first check against Omni"}
		}
		// The patch names the interface, which is only known once the
		// machine has registered (and, for LLDP, reported its neighbors).
		var patch string
		if ms := inventory.Matching(e, machines); len(ms) == 1 {
			if link := inventory.TargetLink(e, ms[0]); link != "" {
				patch, _ = e.Patch(link)
			}
		}
		out = append(out, InventoryEntryView{Entry: cloneEntry(e), Status: st, Patch: patch})
	}
	return out
}

// sameIdentity reports whether two entries find their machine the same way.
func sameIdentity(a, b inventory.Entry) bool {
	if (a.LLDP == nil) != (b.LLDP == nil) {
		return false
	}
	if a.LLDP != nil {
		return strings.EqualFold(a.LLDP.Switch, b.LLDP.Switch) && a.LLDP.Port == b.LLDP.Port
	}
	return a.MAC == b.MAC
}

func prepareEntry(e *inventory.Entry) error {
	if err := e.Normalize(); err != nil {
		return err
	}
	return e.Validate()
}

// checkEntryLocked rejects an entry whose name, MAC or IP address is already
// used by another entry. Caller holds s.mu.
func (s *AppState) checkEntryLocked(e inventory.Entry) error {
	p, _ := e.Prefix()
	for _, o := range s.inventory {
		if o.ID == e.ID {
			continue
		}
		if e.Name != "" && strings.EqualFold(o.Name, e.Name) {
			return fmt.Errorf("a machine named %q already exists", o.Name)
		}
		if sameIdentity(o, e) {
			if e.LLDP != nil {
				return fmt.Errorf("switch port %s already has a static IP (%s)", e.Identifier(), o.DisplayName())
			}
			return fmt.Errorf("MAC %s already has a static IP (%s)", e.MAC, o.DisplayName())
		}
		if op, err := netip.ParsePrefix(o.Address); err == nil && op.Addr() == p.Addr() {
			return fmt.Errorf("address %s is already used by %s", p.Addr(), o.DisplayName())
		}
	}
	return nil
}

func (s *AppState) entryIndexLocked(id string) int {
	for i, e := range s.inventory {
		if e.ID == id {
			return i
		}
	}
	return -1
}

func cloneEntry(e inventory.Entry) inventory.Entry {
	if e.Nameservers != nil {
		e.Nameservers = append([]string(nil), e.Nameservers...)
	}
	if e.LLDP != nil {
		l := *e.LLDP
		e.LLDP = &l
	}
	if e.Labels != nil {
		e.Labels = maps.Clone(e.Labels)
	}
	if e.AppliedLabels != nil {
		e.AppliedLabels = maps.Clone(e.AppliedLabels)
	}
	return e
}

func cloneEntries(in []inventory.Entry) []inventory.Entry {
	out := make([]inventory.Entry, len(in))
	for i, e := range in {
		out[i] = cloneEntry(e)
	}
	return out
}

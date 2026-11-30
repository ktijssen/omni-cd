package state

import (
	"reflect"
	"strings"

	"omni-cd/internal/omni"
)

// SetMachines replaces the machine inventory with the latest list from Omni.
// nil means the list is unknown (e.g. after switching Omni instances) rather
// than empty. The UI is only notified when something actually changed, as
// MachineStatus updates often without any field we show changing.
func (s *AppState) SetMachines(machines []omni.Machine) {
	loaded := machines != nil
	if machines == nil {
		machines = []omni.Machine{}
	}
	s.mu.Lock()
	if s.machinesLoaded == loaded && reflect.DeepEqual(s.machines, machines) {
		s.mu.Unlock()
		return
	}
	s.machines = machines
	s.machinesLoaded = loaded
	// Drop LLDP data of machines that are gone (or of the previous Omni
	// instance when the list is reset).
	present := make(map[string]bool, len(machines))
	for _, m := range machines {
		present[m.ID] = true
	}
	for id := range s.lldp {
		if !present[id] {
			delete(s.lldp, id)
		}
	}
	s.machinesVersion++
	s.mu.Unlock()
	s.notifyChange()
	s.RequestInventorySync()
	s.wakeLLDP()
}

// RequestLLDPRefresh asks the LLDP reader to read a machine's neighbors now,
// or those of every machine when machineID is "".
func (s *AppState) RequestLLDPRefresh(machineID string) {
	s.mu.Lock()
	if s.lldpRequests == nil {
		s.lldpRequests = make(map[string]bool)
	}
	s.lldpRequests[machineID] = true
	s.mu.Unlock()
	s.wakeLLDP()
}

// TakeLLDPRequests returns and clears the machines passed to
// RequestLLDPRefresh; all is true when every machine was requested.
func (s *AppState) TakeLLDPRequests() (ids map[string]bool, all bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, s.lldpRequests = s.lldpRequests, nil
	return ids, ids[""]
}

// LLDPWake receives a value when the machine list changed or an LLDP
// refresh was requested.
func (s *AppState) LLDPWake() <-chan struct{} { return s.lldpWake }

func (s *AppState) wakeLLDP() {
	select {
	case s.lldpWake <- struct{}{}:
	default:
	}
}

// SetLLDP stores the result of reading a machine's LLDP neighbors: status
// is "ok", "unavailable" or "error: …" (see omni.Machine.LLDPStatus). On an
// error the last known neighbors are kept.
func (s *AppState) SetLLDP(machineID, status string, neighbors []omni.LLDPNeighbor) {
	s.mu.Lock()
	cur, had := s.lldp[machineID]
	next := lldpInfo{status: status, neighbors: neighbors}
	if strings.HasPrefix(status, "error") && had {
		next.neighbors = cur.neighbors
	}
	if had && cur.status == next.status && reflect.DeepEqual(cur.neighbors, next.neighbors) {
		s.mu.Unlock()
		return
	}
	if s.lldp == nil {
		s.lldp = make(map[string]lldpInfo)
	}
	s.lldp[machineID] = next
	s.machinesVersion++
	s.mu.Unlock()
	s.notifyChange()
	s.RequestInventorySync()
}

// lldpInfo is the last LLDP read of a machine.
type lldpInfo struct {
	status    string
	neighbors []omni.LLDPNeighbor
}

// machinesWithLLDPLocked returns the machines with their LLDP neighbors
// merged in. Caller holds s.mu (read or write).
func (s *AppState) machinesWithLLDPLocked() []omni.Machine {
	if len(s.lldp) == 0 {
		return s.machines
	}
	out := make([]omni.Machine, len(s.machines))
	for i, m := range s.machines {
		if info, ok := s.lldp[m.ID]; ok {
			m.LLDP = info.neighbors
			m.LLDPStatus = info.status
		}
		out[i] = m
	}
	return out
}

// MachinesLoaded reports whether the machine list has been read from Omni
// since startup or the last Omni instance switch. Until then an empty list
// does not mean there are no machines.
func (s *AppState) MachinesLoaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.machinesLoaded
}

// RequestInventorySync asks the inventory reconciler to run soon.
func (s *AppState) RequestInventorySync() {
	select {
	case s.inventorySync <- struct{}{}:
	default:
	}
}

// InventorySync receives a value whenever the inventory reconciler should run.
func (s *AppState) InventorySync() <-chan struct{} { return s.inventorySync }

// GetMachines returns the machine inventory with LLDP data merged in. The
// slice may be shared and must not be modified.
func (s *AppState) GetMachines() []omni.Machine {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.machinesWithLLDPLocked()
}

// MachinesVersion changes whenever the machine inventory changes.
func (s *AppState) MachinesVersion() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.machinesVersion
}

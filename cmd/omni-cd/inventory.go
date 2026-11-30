package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"omni-cd/internal/inventory"
	"omni-cd/internal/omni"
	"omni-cd/internal/state"
)

// inventoryResyncInterval is how often the inventory reconciler runs without
// a trigger, to repair patches changed or removed in Omni by hand and to pick
// up retries after a failed write.
const inventoryResyncInterval = time.Minute

// watchInventory keeps Omni's config patches in line with the planned
// machines. It runs when an entry changes, when the machine list from Omni
// changes, and every inventoryResyncInterval.
func watchInventory() {
	ticker := time.NewTicker(inventoryResyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-appState.InventorySync():
			// Let a burst of machine updates settle into one pass.
			time.Sleep(2 * time.Second)
		case <-ticker.C:
		}
		reconcileInventory()
	}
}

func reconcileInventory() {
	entries := appState.GetInventoryEntries()
	rules := appState.GetLabelRules()
	if !appState.IsOmniConfigured() || !appState.MachinesLoaded() {
		// Without the real machine list every patch would look orphaned.
		return
	}
	existing, err := omni.ListInventoryPatches()
	if err != nil {
		logError("Inventory: failed to list config patches", "component", "Inventory", "error", err)
		return
	}
	labelSets, labelErr := omni.ListMachineLabels()
	if labelErr != nil {
		logError("Inventory: failed to list machine labels", "component", "Inventory", "error", labelErr)
	}
	managedLabels, allLabels := inventory.LabelStates(labelSets)
	if len(entries) == 0 && len(rules) == 0 && len(existing) == 0 && len(managedLabels) == 0 {
		appState.SetInventoryStatus(nil)
		return
	}

	// Bind entries to their machines, and drop entries whose machine was
	// deleted from Omni (their patches are cleaned up by Plan below).
	machines := appState.GetMachines()
	bind, remove := inventory.Bindings(entries, machines)
	appState.BindInventory(bind)
	for _, e := range appState.RemoveInventoryEntries(remove) {
		logInfo("Inventory: machine deleted from Omni, removing it from the inventory", "component", "Inventory", "machine", e.DisplayName(), "uuid", e.MachineID)
		appState.AppendAudit(state.AuditEntry{User: "omni-cd", Action: "machine-delete", Resource: e.DisplayName(), Kind: "machine"})
	}
	entries = appState.GetInventoryEntries()

	// Labels removed from a machine in Omni are removed from its entry too,
	// instead of being set again.
	if labelErr == nil {
		for name, keys := range appState.RemoveInventoryLabels(inventory.RemovedInOmni(entries, machines, allLabels)) {
			logInfo("Inventory: labels removed in Omni, removing them from the inventory", "component", "Inventory", "machine", name, "labels", keys)
			appState.AppendAudit(state.AuditEntry{User: "omni-cd", Action: "machine-label-delete", Resource: name + ": " + strings.Join(keys, ", "), Kind: "machine"})
		}
		entries = appState.GetInventoryEntries()
	}

	patches := make([]inventory.ExistingPatch, len(existing))
	for i, p := range existing {
		patches[i] = inventory.ExistingPatch{ID: p.ID, MachineID: p.MachineID, EntryID: p.EntryID, Data: p.Data}
	}
	actions, statuses := inventory.Plan(entries, machines, patches)

	for _, a := range actions {
		if a.Delete {
			if err := omni.DeleteInventoryPatch(a.PatchID); err != nil {
				logError("Inventory: failed to remove network patch", "component", "Inventory", "patch", a.PatchID, "machine", a.MachineID, "error", err)
				continue
			}
			logInfo("Inventory: removed network patch", "component", "Inventory", "patch", a.PatchID, "machine", a.MachineID)
			continue
		}
		if err := omni.PutInventoryPatch(a.PatchID, a.MachineID, a.EntryID, a.EntryName, a.Data); err != nil {
			logError("Inventory: failed to write network patch", "component", "Inventory", "machine", a.EntryName, "uuid", a.MachineID, "error", err)
			statuses[a.EntryID] = inventory.Status{State: inventory.StateError, MachineID: a.MachineID, Message: "Writing the patch to Omni failed: " + err.Error()}
			continue
		}
		logInfo("Inventory: applied network patch", "component", "Inventory", "machine", a.EntryName, "uuid", a.MachineID, "patch", a.PatchID)
		statuses[a.EntryID] = inventory.Status{State: inventory.StateConfigured, MachineID: a.MachineID,
			Message: "Patch written to Omni; waiting for the machine to report its new address"}
	}
	// Labels: only the keys Omni CD set are changed; skipped when they could
	// not be read, so nothing is removed by mistake.
	if labelErr == nil {
		// The managed labels per machine after this pass's writes, to record
		// which entry labels are confirmed on their machine.
		after := make(map[string]map[string]string, len(managedLabels))
		for _, l := range managedLabels {
			after[l.MachineID] = l.Labels
		}
		for _, a := range inventory.PlanLabels(entries, rules, machines, managedLabels) {
			if err := omni.SetInventoryLabels(a.MachineID, a.Labels, a.RuleKeys); err != nil {
				logError("Inventory: failed to set machine labels", "component", "Inventory", "uuid", a.MachineID, "error", err)
				if a.EntryID != "" {
					st := statuses[a.EntryID]
					st.State, st.Message = inventory.StateError, "Setting labels in Omni failed: "+err.Error()
					statuses[a.EntryID] = st
				}
				continue
			}
			after[a.MachineID] = a.Labels
			if len(a.Labels) == 0 {
				logInfo("Inventory: removed machine labels", "component", "Inventory", "uuid", a.MachineID)
			} else {
				logInfo("Inventory: set machine labels", "component", "Inventory", "machine", a.EntryName, "uuid", a.MachineID, "labels", a.Labels, "fromRules", a.RuleKeys)
			}
		}
		appState.SetAppliedLabels(inventory.AppliedNow(entries, machines, after))
	}

	appState.SetInventoryStatus(statuses)
}

// lldpPollInterval is how often LLDP neighbors are read from machines.
const lldpPollInterval = time.Minute

// lldpConcurrency limits parallel LLDP reads through Omni.
const lldpConcurrency = 4

// watchLLDP reads the LLDP neighbors of every connected machine on Talos
// 1.15+ through Omni's Talos API proxy, for display and for inventory
// entries that identify machines by switch port.
func watchLLDP() {
	ticker := time.NewTicker(lldpPollInterval)
	defer ticker.Stop()
	for {
		pollLLDP()
		<-ticker.C
	}
}

var (
	lldpErrMu   sync.Mutex
	lldpLastErr = map[string]string{}
)

// lastLLDPError records the latest LLDP error of a machine ("" for success)
// and reports whether it differs from the previous one.
func lastLLDPError(machineID, status string) bool {
	lldpErrMu.Lock()
	defer lldpErrMu.Unlock()
	changed := lldpLastErr[machineID] != status
	lldpLastErr[machineID] = status
	return changed
}

func pollLLDP() {
	if !appState.IsOmniConfigured() || !appState.MachinesLoaded() {
		return
	}
	sem := make(chan struct{}, lldpConcurrency)
	var wg sync.WaitGroup
	for _, m := range appState.GetMachines() {
		if !m.Connected || !inventory.TalosAtLeast(m.TalosVersion, inventory.MinLLDPTalosMinor) {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer wg.Done()
			defer func() { <-sem }()
			neighbors, err := omni.GetLLDPNeighbors(context.Background(), id)
			switch {
			case errors.Is(err, omni.ErrLLDPUnavailable):
				appState.SetLLDP(id, "unavailable", nil)
			case err != nil:
				// Log once per distinct error; the last known neighbors are
				// kept and the next poll retries.
				status := "error: " + err.Error()
				if lastLLDPError(id, status) {
					logWarn("Inventory: reading LLDP neighbors failed", "component", "Inventory", "machine", id, "error", err)
				}
				appState.SetLLDP(id, status, nil)
			default:
				lastLLDPError(id, "")
				appState.SetLLDP(id, "ok", neighbors)
			}
		}(m.ID)
	}
	wg.Wait()
}

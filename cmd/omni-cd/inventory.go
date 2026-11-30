package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"omni-cd/internal/inventory"
	"omni-cd/internal/omni"
	"omni-cd/internal/state"
)

// inventoryRetryInterval is how soon the inventory reconciler runs again
// after a pass in which reading or writing Omni failed.
const inventoryRetryInterval = time.Minute

// watchInventory keeps Omni's config patches and machine labels in line with
// the planned machines. It runs when an entry or label rule changes, when the
// machine list or LLDP neighbors change, when Omni CD's patches or any
// machine labels change in Omni (watchInventoryResources), and again after
// inventoryRetryInterval when a pass failed.
func watchInventory() {
	var retry <-chan time.Time
	for {
		select {
		case <-appState.InventorySync():
			// Let a burst of machine updates settle into one pass.
			time.Sleep(2 * time.Second)
		case <-retry:
		}
		retry = nil
		if !reconcileInventory() {
			retry = time.After(inventoryRetryInterval)
		}
	}
}

// watchInventoryResources triggers the inventory reconciler when Omni CD's
// config patches or machine labels change in Omni, e.g. when someone edits
// or deletes them by hand, and after every (re)connect of the watch.
func watchInventoryResources() {
	for {
		ctx, cancel := context.WithCancel(context.Background())
		err := omni.WatchInventoryResources(ctx, appState.RequestInventorySync)
		cancel()
		if err != nil && !errors.Is(err, context.Canceled) {
			logError("Inventory watch failed, retrying in 5s", "component", "Inventory", "error", err)
		}
		time.Sleep(5 * time.Second)
	}
}

// reconcileInventory runs one inventory pass and reports whether it
// succeeded; false means it should be retried.
func reconcileInventory() bool {
	entries := appState.GetInventoryEntries()
	rules := appState.GetLabelRules()
	if !appState.IsOmniConfigured() || !appState.MachinesLoaded() {
		// Without the real machine list every patch would look orphaned.
		// SetMachines triggers a pass once the list is known.
		return true
	}
	existing, err := omni.ListInventoryPatches()
	if err != nil {
		logError("Inventory: failed to list config patches", "component", "Inventory", "error", err)
		return false
	}
	labelSets, labelErr := omni.ListMachineLabels()
	if labelErr != nil {
		logError("Inventory: failed to list machine labels", "component", "Inventory", "error", labelErr)
	}
	managedLabels, allLabels := inventory.LabelStates(labelSets)
	if len(entries) == 0 && len(rules) == 0 && len(existing) == 0 && len(managedLabels) == 0 {
		appState.SetInventoryStatus(nil)
		return labelErr == nil
	}
	ok := labelErr == nil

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
				ok = false
				continue
			}
			logInfo("Inventory: removed network patch", "component", "Inventory", "patch", a.PatchID, "machine", a.MachineID)
			continue
		}
		if err := omni.PutInventoryPatch(a.PatchID, a.MachineID, a.EntryID, a.EntryName, a.Data); err != nil {
			logError("Inventory: failed to write network patch", "component", "Inventory", "machine", a.EntryName, "uuid", a.MachineID, "error", err)
			statuses[a.EntryID] = inventory.Status{State: inventory.StateError, MachineID: a.MachineID, Message: "Writing the patch to Omni failed: " + err.Error()}
			ok = false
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
				ok = false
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
	return ok
}

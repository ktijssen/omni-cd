package inventory

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"omni-cd/internal/omni"
)

// Entry states shown in the UI.
const (
	// StateWaiting: no registered machine has the entry's MAC address yet.
	StateWaiting = "waiting"
	// StateConflict: the MAC is on several machines, or the machine is
	// matched by several entries. Nothing is applied.
	StateConflict = "conflict"
	// StateUnsupported: the machine runs a Talos version that cannot take
	// the multi-document network config (before 1.12).
	StateUnsupported = "unsupported"
	// StateInCluster: the machine is already in a cluster and its patch is
	// missing or outdated. Omni CD never changes the network of a machine in
	// a cluster.
	StateInCluster = "in-cluster"
	// StatePending: the patch is about to be written to Omni.
	StatePending = "pending"
	// StateConfigured: the patch is in Omni; the machine does not report the
	// static address yet.
	StateConfigured = "configured"
	// StateActive: the machine reports the static address.
	StateActive = "active"
	// StateError: writing the patch to Omni failed.
	StateError = "error"
)

// PatchIDPrefix starts the ID of every config patch Omni CD manages. Omni
// applies patches in ID order (later wins), so user patches named 500-… or
// higher still override these.
const PatchIDPrefix = "400-omni-cd-network-"

// MinTalosMinor is the first Talos 1.x minor that accepts the generated
// patch in maintenance mode.
const MinTalosMinor = 12

// PatchID returns the ID of the config patch for a machine.
func PatchID(machineID string) string { return PatchIDPrefix + machineID }

// Status is the computed state of an entry.
type Status struct {
	State     string `json:"state"`
	MachineID string `json:"machineId,omitempty"`
	Message   string `json:"message,omitempty"`
}

// ExistingPatch is a config patch in Omni that Omni CD created.
type ExistingPatch struct {
	ID        string
	MachineID string
	EntryID   string
	Data      string
}

// Action is a change to make in Omni.
type Action struct {
	Delete    bool
	PatchID   string
	MachineID string
	EntryID   string
	EntryName string
	Data      string
}

// MatchLink returns the interface of m through which e identifies it: the
// interface with e.MAC, or the interface the LLDP switch port was seen on.
// It returns "" when m does not match e.
func MatchLink(e Entry, m omni.Machine) string {
	if e.LLDP != nil {
		for _, n := range m.LLDP {
			if e.LLDP.Matches(n) {
				return n.Link
			}
		}
		return ""
	}
	return LinkName(m, e.MAC)
}

// Matching returns the machines that match e.
func Matching(e Entry, machines []omni.Machine) []omni.Machine {
	var out []omni.Machine
	for _, m := range machines {
		if MatchLink(e, m) != "" {
			out = append(out, m)
		}
	}
	return out
}

// Bindings works out which machine each entry belongs to now. bind maps
// entry IDs to the UUID of the single machine matching them, when that
// differs from the stored MachineID. remove lists entries whose machine was
// deleted from Omni: they were matched before, and neither that machine nor
// any other matching machine exists any more.
//
// machines must be the complete list from Omni.
func Bindings(entries []Entry, machines []omni.Machine) (bind map[string]string, remove []string) {
	exists := make(map[string]bool, len(machines))
	for _, m := range machines {
		exists[m.ID] = true
	}
	bind = make(map[string]string)
	for _, e := range entries {
		ms := Matching(e, machines)
		switch {
		case len(ms) == 1:
			if ms[0].ID != e.MachineID {
				bind[e.ID] = ms[0].ID
			}
		case len(ms) == 0 && e.MachineID != "" && !exists[e.MachineID]:
			remove = append(remove, e.ID)
		}
	}
	return bind, remove
}

// Plan matches entries to machines (by MAC or LLDP) and returns the changes
// that bring Omni's config patches in line with the entries, plus the status
// of every entry.
//
// Safety rules: a patch of a machine that is in a cluster is never created,
// changed or deleted, as that would change the network of a running node;
// nothing is applied when an entry or machine is matched ambiguously; and the
// patch of a machine an entry was bound to stays while that machine exists,
// even when it does not match right now (e.g. its LLDP data is not read yet).
func Plan(entries []Entry, machines []omni.Machine, existing []ExistingPatch) ([]Action, map[string]Status) {
	statuses := make(map[string]Status, len(entries))

	machineByID := make(map[string]omni.Machine, len(machines))
	for _, m := range machines {
		machineByID[m.ID] = m
	}
	patchByID := make(map[string]ExistingPatch, len(existing))
	for _, p := range existing {
		patchByID[p.ID] = p
	}
	desired := make(map[string]bool) // patch IDs that must stay

	// First pass: which single machine does each entry match?
	matched := make(map[string]omni.Machine) // entry ID -> machine
	entriesByMachine := make(map[string][]Entry)
	for _, e := range entries {
		ms := Matching(e, machines)
		if len(ms) != 1 {
			// Keep the patch of the machine this entry was bound to.
			if _, ok := machineByID[e.MachineID]; ok {
				desired[PatchID(e.MachineID)] = true
			}
		}
		switch len(ms) {
		case 0:
			statuses[e.ID] = waitingStatus(e, machineByID)
		case 1:
			matched[e.ID] = ms[0]
			entriesByMachine[ms[0].ID] = append(entriesByMachine[ms[0].ID], e)
		default:
			ids := make([]string, len(ms))
			for i, m := range ms {
				ids[i] = m.ID
			}
			what := "MAC " + e.MAC + " is reported"
			if e.LLDP != nil {
				what = "Switch port " + e.Identifier() + " is seen"
			}
			statuses[e.ID] = Status{State: StateConflict, Message: what + " by several machines: " + strings.Join(ids, ", ")}
		}
	}

	var actions []Action

	for _, e := range entries {
		m, ok := matched[e.ID]
		if !ok {
			continue
		}
		pid := PatchID(m.ID)
		if others := entriesByMachine[m.ID]; len(others) > 1 {
			names := make([]string, len(others))
			for i, o := range others {
				names[i] = o.DisplayName()
			}
			sort.Strings(names)
			statuses[e.ID] = Status{State: StateConflict, MachineID: m.ID,
				Message: "Machine " + m.ID + " is matched by several entries: " + strings.Join(names, ", ")}
			desired[pid] = true // leave whatever is there alone
			continue
		}

		link := TargetLink(e, m)
		if link == "" {
			names := make([]string, 0, len(m.Links))
			for _, l := range m.Links {
				names = append(names, l.Name)
			}
			statuses[e.ID] = Status{State: StateError, MachineID: m.ID,
				Message: fmt.Sprintf("Machine has no interface %q; it has: %s", e.Interface, strings.Join(names, ", "))}
			desired[pid] = true // keep what is there, nothing new is written
			continue
		}
		data, err := e.Patch(link)
		if err != nil {
			statuses[e.ID] = Status{State: StateError, MachineID: m.ID, Message: err.Error()}
			desired[pid] = true
			continue
		}
		cur, has := patchByID[pid]
		upToDate := has && cur.Data == data && cur.EntryID == e.ID
		desired[pid] = true

		switch {
		case upToDate:
			statuses[e.ID] = appliedStatus(e, m)
		case m.Cluster != "":
			statuses[e.ID] = Status{State: StateInCluster, MachineID: m.ID,
				Message: "Machine is in cluster " + m.Cluster + "; Omni CD does not change the network of a machine in a cluster. Remove it from the cluster to apply."}
		case m.TalosVersion == "":
			statuses[e.ID] = Status{State: StatePending, MachineID: m.ID, Message: "Waiting for the machine to report its Talos version"}
		case !talosSupported(m.TalosVersion):
			statuses[e.ID] = Status{State: StateUnsupported, MachineID: m.ID,
				Message: fmt.Sprintf("Talos %s cannot take the network config before joining a cluster; 1.%d or newer is required", m.TalosVersion, MinTalosMinor)}
		default:
			statuses[e.ID] = Status{State: StatePending, MachineID: m.ID, Message: "Writing the network patch to Omni"}
			actions = append(actions, Action{PatchID: pid, MachineID: m.ID, EntryID: e.ID, EntryName: e.DisplayName(), Data: data})
		}
	}

	// Remove patches nothing asks for any more, unless their machine is in a
	// cluster (unknown machines are gone from Omni and safe to clean up).
	for _, p := range existing {
		if desired[p.ID] {
			continue
		}
		if m, ok := machineByID[p.MachineID]; ok && m.Cluster != "" {
			continue
		}
		actions = append(actions, Action{Delete: true, PatchID: p.ID, MachineID: p.MachineID, EntryID: p.EntryID})
	}
	sort.SliceStable(actions, func(i, j int) bool { return actions[i].PatchID < actions[j].PatchID })
	return actions, statuses
}

// waitingStatus explains why an entry matches no machine.
func waitingStatus(e Entry, machineByID map[string]omni.Machine) Status {
	if m, ok := machineByID[e.MachineID]; ok && e.LLDP != nil && len(m.LLDP) == 0 {
		return Status{State: StateWaiting, MachineID: m.ID,
			Message: "Waiting for LLDP data from the machine; its network patch is kept"}
	}
	if e.LLDP != nil {
		return Status{State: StateWaiting, Message: "No machine reports switch port " + e.Identifier() + " over LLDP yet (needs Talos 1.15+)"}
	}
	return Status{State: StateWaiting, Message: "No machine with MAC " + e.MAC + " has registered with Omni yet"}
}

// TargetLink returns the interface of m that gets e's address: e.Interface
// when set and present on the machine, else the interface through which e
// identifies the machine (MAC or LLDP). It returns "" when the machine has
// no such interface.
func TargetLink(e Entry, m omni.Machine) string {
	if e.Interface == "" {
		return MatchLink(e, m)
	}
	for _, l := range m.Links {
		if l.Name == e.Interface {
			return l.Name
		}
	}
	return ""
}

// LinkName returns the name of the machine's interface with the given MAC,
// or "" if it has none.
func LinkName(m omni.Machine, mac string) string {
	for _, l := range m.Links {
		if n, err := NormalizeMAC(l.MAC); err == nil && n == mac {
			return l.Name
		}
	}
	return ""
}

// appliedStatus reports whether the machine already uses the static address.
func appliedStatus(e Entry, m omni.Machine) Status {
	for _, a := range m.Addresses {
		if a == e.Address {
			return Status{State: StateActive, MachineID: m.ID, Message: "Machine uses " + e.Address}
		}
	}
	msg := "Patch is in Omni; waiting for the machine to report " + e.Address
	if !m.Connected {
		msg = "Patch is in Omni; the machine is disconnected"
	}
	return Status{State: StateConfigured, MachineID: m.ID, Message: msg}
}

// talosSupported reports whether a Talos version (e.g. "v1.12.3") is 1.12+.
func talosSupported(v string) bool { return TalosAtLeast(v, MinTalosMinor) }

// MinLLDPTalosMinor is the first Talos 1.x minor that reports LLDP neighbors.
const MinLLDPTalosMinor = 15

// TalosAtLeast reports whether a Talos version (e.g. "v1.15.0-alpha.1") is
// 1.<minor> or newer.
func TalosAtLeast(v string, minorWant int) bool {
	v = strings.TrimPrefix(v, "v")
	major, rest, ok := strings.Cut(v, ".")
	if !ok {
		return false
	}
	minorStr, _, _ := strings.Cut(rest, ".")
	maj, err1 := strconv.Atoi(major)
	minor, err2 := strconv.Atoi(minorStr)
	if err1 != nil || err2 != nil {
		return false
	}
	return maj > 1 || (maj == 1 && minor >= minorWant)
}

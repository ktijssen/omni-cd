package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"omni-cd/internal/inventory"
	"omni-cd/internal/omni"
)

// LLDP neighbors live on the machines, not in Omni, so there is no Omni event
// when a cable moves. Instead of polling every machine all the time, a
// machine is read when there is a reason to:
//
//   - it connects, reboots, changes Talos version or a link goes up or down
//     (all visible in its MachineStatus, which is watched);
//   - someone asks for it (refresh in the UI, or a new switch-port entry);
//   - lldpFallbackInterval passed, to catch changes nothing else reported.
//
// Switches send LLDP every 30 seconds or so, so a machine that has just come
// up often has no neighbors yet. Reads triggered by a change that find none
// are retried after each of lldpRetryDelays.
const lldpFallbackInterval = 30 * time.Minute

var lldpRetryDelays = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute}

// lldpConcurrency limits parallel LLDP reads through Omni.
const lldpConcurrency = 4

// lldpResult is the outcome of reading one machine.
type lldpResult int

const (
	lldpFound       lldpResult = iota // read, with neighbors
	lldpEmpty                         // read, but no neighbors (yet)
	lldpFailed                        // the read failed
	lldpUnsupported                   // the machine cannot report LLDP
)

// lldpScheduler decides which machines to read. It is not safe for
// concurrent use; watchLLDP owns it.
type lldpScheduler struct {
	seen    map[string]string    // machine ID -> fingerprint at the last check
	retries map[string]int       // retries done for machines waiting for neighbors
	due     map[string]time.Time // next retry per machine
}

func newLLDPScheduler() *lldpScheduler {
	return &lldpScheduler{seen: map[string]string{}, retries: map[string]int{}, due: map[string]time.Time{}}
}

// lldpEligible reports whether a machine can be read: connected and on a
// Talos version that reports LLDP neighbors.
func lldpEligible(m omni.Machine) bool {
	return m.Connected && inventory.TalosAtLeast(m.TalosVersion, inventory.MinLLDPTalosMinor)
}

// lldpFingerprint covers the MachineStatus fields that change when a
// machine's LLDP neighbors are likely to change.
func lldpFingerprint(m omni.Machine) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s", m.Connected, m.TalosVersion)
	for _, l := range m.Links {
		fmt.Fprintf(&b, "|%s,%s,%v", l.Name, l.MAC, l.Up)
	}
	return b.String()
}

// plan returns the machines to read now, sorted, and whether each read may
// be retried when it finds no neighbors (only reads with a reason may: the
// fallback alone would otherwise retry every VM, which never sees any).
func (s *lldpScheduler) plan(machines []omni.Machine, requested map[string]bool, all, fallback bool, now time.Time) (ids []string, retryable map[string]bool) {
	retryable = map[string]bool{}
	present := make(map[string]bool, len(machines))
	for _, m := range machines {
		if !lldpEligible(m) {
			continue
		}
		present[m.ID] = true
		changed := false
		if fp := lldpFingerprint(m); s.seen[m.ID] != fp {
			s.seen[m.ID] = fp
			changed = true
		}
		switch {
		case changed || all || requested[m.ID]:
			// A new reason starts the retries over.
			delete(s.retries, m.ID)
			delete(s.due, m.ID)
			retryable[m.ID] = true
		case !s.due[m.ID].IsZero() && !now.Before(s.due[m.ID]):
			delete(s.due, m.ID)
			retryable[m.ID] = true
		case fallback:
			retryable[m.ID] = false
		default:
			continue
		}
		ids = append(ids, m.ID)
	}
	// Forget machines that went away or disconnected, so they are read again
	// when they come back.
	for id := range s.seen {
		if !present[id] {
			delete(s.seen, id)
			delete(s.retries, id)
			delete(s.due, id)
		}
	}
	sort.Strings(ids)
	return ids, retryable
}

// done records the result of a read and schedules a retry when a machine
// that was read for a reason has no neighbors yet.
func (s *lldpScheduler) done(id string, res lldpResult, retryable bool, now time.Time) {
	if res == lldpFound || res == lldpUnsupported || !retryable {
		delete(s.retries, id)
		delete(s.due, id)
		return
	}
	n := s.retries[id]
	if n >= len(lldpRetryDelays) {
		delete(s.retries, id)
		delete(s.due, id)
		return
	}
	s.retries[id] = n + 1
	s.due[id] = now.Add(lldpRetryDelays[n])
}

// next returns the earliest scheduled retry, or the zero time when none is.
func (s *lldpScheduler) next() time.Time {
	var t time.Time
	for _, d := range s.due {
		if t.IsZero() || d.Before(t) {
			t = d
		}
	}
	return t
}

// watchLLDP reads the LLDP neighbors of machines on Talos 1.15+ through
// Omni's Talos API proxy, for display and for inventory entries and label
// rules that match switch ports. See lldpScheduler for when.
func watchLLDP() {
	sched := newLLDPScheduler()
	fallback := time.NewTicker(lldpFallbackInterval)
	defer fallback.Stop()
	retry := time.NewTimer(0)
	<-retry.C

	for {
		isFallback := false
		select {
		case <-appState.LLDPWake():
		case <-retry.C:
		case <-fallback.C:
			isFallback = true
		}
		if !appState.IsOmniConfigured() || !appState.MachinesLoaded() {
			continue // SetMachines wakes us once the list is known
		}
		requested, all := appState.TakeLLDPRequests()
		now := time.Now()
		ids, retryable := sched.plan(appState.GetMachines(), requested, all, isFallback, now)
		for id, res := range readLLDP(ids) {
			sched.done(id, res, retryable[id], time.Now())
		}

		retry.Stop()
		select { // drain a timer that fired while we were busy
		case <-retry.C:
		default:
		}
		if t := sched.next(); !t.IsZero() {
			retry.Reset(time.Until(t))
		}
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

// readLLDP reads the given machines, stores the results in the app state and
// returns the outcome per machine.
func readLLDP(ids []string) map[string]lldpResult {
	results := make(map[string]lldpResult, len(ids))
	var mu sync.Mutex
	sem := make(chan struct{}, lldpConcurrency)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			neighbors, err := omni.GetLLDPNeighbors(context.Background(), id)
			var res lldpResult
			switch {
			case errors.Is(err, omni.ErrLLDPUnavailable):
				appState.SetLLDP(id, "unavailable", nil)
				res = lldpUnsupported
			case err != nil:
				// Log once per distinct error; the last known neighbors are
				// kept and the next trigger retries.
				status := "error: " + err.Error()
				if lastLLDPError(id, status) {
					logWarn("Inventory: reading LLDP neighbors failed", "component", "Inventory", "machine", id, "error", err)
				}
				appState.SetLLDP(id, status, nil)
				res = lldpFailed
			default:
				lastLLDPError(id, "")
				appState.SetLLDP(id, "ok", neighbors)
				res = lldpEmpty
				if len(neighbors) > 0 {
					res = lldpFound
				}
			}
			mu.Lock()
			results[id] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

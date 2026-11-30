package main

import (
	"reflect"
	"testing"
	"time"

	"omni-cd/internal/omni"
)

func lldpMachine(id string, up bool) omni.Machine {
	return omni.Machine{ID: id, Connected: true, TalosVersion: "v1.15.0",
		Links: []omni.MachineLink{{Name: "eth0", MAC: "aa:bb:cc:dd:ee:01", Up: up}}}
}

func TestLLDPScheduler_ReadsOnChangeOnly(t *testing.T) {
	s := newLLDPScheduler()
	now := time.Now()
	ms := []omni.Machine{lldpMachine("a", true), lldpMachine("b", true)}

	ids, _ := s.plan(ms, nil, false, false, now)
	if !reflect.DeepEqual(ids, []string{"a", "b"}) {
		t.Fatalf("first plan = %v, want every machine", ids)
	}
	if ids, _ := s.plan(ms, nil, false, false, now); len(ids) != 0 {
		t.Fatalf("unchanged machines read again: %v", ids)
	}
	ms[1] = lldpMachine("b", false) // link went down (cable moved)
	if ids, _ := s.plan(ms, nil, false, false, now); !reflect.DeepEqual(ids, []string{"b"}) {
		t.Fatalf("plan after link change = %v, want [b]", ids)
	}
}

func TestLLDPScheduler_SkipsIneligible(t *testing.T) {
	s := newLLDPScheduler()
	old := lldpMachine("old", true)
	old.TalosVersion = "v1.14.2"
	off := lldpMachine("off", true)
	off.Connected = false
	if ids, _ := s.plan([]omni.Machine{old, off}, nil, true, true, time.Now()); len(ids) != 0 {
		t.Fatalf("ineligible machines planned: %v", ids)
	}
}

func TestLLDPScheduler_ReconnectReadsAgain(t *testing.T) {
	s := newLLDPScheduler()
	now := time.Now()
	m := lldpMachine("a", true)
	s.plan([]omni.Machine{m}, nil, false, false, now)
	m.Connected = false
	s.plan([]omni.Machine{m}, nil, false, false, now)
	m.Connected = true
	if ids, _ := s.plan([]omni.Machine{m}, nil, false, false, now); !reflect.DeepEqual(ids, []string{"a"}) {
		t.Fatalf("reconnected machine not read: %v", ids)
	}
}

func TestLLDPScheduler_RequestsAndFallback(t *testing.T) {
	s := newLLDPScheduler()
	now := time.Now()
	ms := []omni.Machine{lldpMachine("a", true), lldpMachine("b", true)}
	s.plan(ms, nil, false, false, now)

	ids, retry := s.plan(ms, map[string]bool{"b": true}, false, false, now)
	if !reflect.DeepEqual(ids, []string{"b"}) || !retry["b"] {
		t.Fatalf("requested read = %v (retry %v), want [b] retryable", ids, retry)
	}
	ids, retry = s.plan(ms, map[string]bool{"": true}, true, false, now)
	if !reflect.DeepEqual(ids, []string{"a", "b"}) || !retry["a"] {
		t.Fatalf("refresh all = %v (retry %v)", ids, retry)
	}
	ids, retry = s.plan(ms, nil, false, true, now)
	if !reflect.DeepEqual(ids, []string{"a", "b"}) || retry["a"] || retry["b"] {
		t.Fatalf("fallback = %v (retry %v), want both, not retryable", ids, retry)
	}
}

func TestLLDPScheduler_RetriesUntilNeighbors(t *testing.T) {
	s := newLLDPScheduler()
	now := time.Now()
	ms := []omni.Machine{lldpMachine("a", true)}
	_, retry := s.plan(ms, nil, false, false, now)

	// No neighbors right after connecting: retried after each delay.
	s.done("a", lldpEmpty, retry["a"], now)
	for i, d := range lldpRetryDelays {
		if got := s.next(); !got.Equal(now.Add(d)) {
			t.Fatalf("retry %d due %v, want %v", i, got.Sub(now), d)
		}
		if ids, _ := s.plan(ms, nil, false, false, now.Add(d-time.Second)); len(ids) != 0 {
			t.Fatalf("retry %d read early: %v", i, ids)
		}
		ids, retry := s.plan(ms, nil, false, false, now.Add(d))
		if !reflect.DeepEqual(ids, []string{"a"}) {
			t.Fatalf("retry %d not read: %v", i, ids)
		}
		now = now.Add(d)
		s.done("a", lldpEmpty, retry["a"], now)
	}
	if !s.next().IsZero() {
		t.Fatalf("retries did not stop after %d attempts", len(lldpRetryDelays))
	}

	// Neighbors found: no more retries.
	_, retry = s.plan(ms, map[string]bool{"a": true}, false, false, now)
	s.done("a", lldpEmpty, retry["a"], now)
	s.done("a", lldpFound, true, now)
	if !s.next().IsZero() {
		t.Fatal("retry scheduled after neighbors were found")
	}

	// Reads by the fallback alone are never retried.
	s.done("a", lldpEmpty, false, now)
	if !s.next().IsZero() {
		t.Fatal("fallback read scheduled a retry")
	}
}

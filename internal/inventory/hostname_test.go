package inventory

import (
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configpatcher"
	"github.com/siderolabs/talos/pkg/machinery/config/container"
	"github.com/siderolabs/talos/pkg/machinery/config/types/network"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
)

func TestHostnameValidation(t *testing.T) {
	e := Entry{Name: "  Node-A1.Rack-B ", MAC: "aa:bb:cc:dd:ee:01", Address: "10.0.12.11/24"}
	if err := e.Normalize(); err != nil {
		t.Fatal(err)
	}
	if e.Name != "node-a1.rack-b" {
		t.Errorf("name not lower-cased: %q", e.Name)
	}
	if err := e.Validate(); err != nil {
		t.Errorf("valid hostname rejected: %v", err)
	}
	for _, bad := range []string{"rack b 07", "-node", "node-", "node_1", "a..b", strings.Repeat("a", 65)} {
		e := Entry{Name: bad, MAC: "aa:bb:cc:dd:ee:01", Address: "10.0.12.11/24"}
		_ = e.Normalize()
		if err := e.Validate(); err == nil {
			t.Errorf("%q should be rejected as hostname", bad)
		}
	}
}

func TestPatchHostname(t *testing.T) {
	named := entry("1", "aa:bb:cc:dd:ee:01", "10.0.12.11/24") // name "node-1"
	p, err := named.Patch("eth0")
	if err != nil {
		t.Fatal(err)
	}
	// "off" must be quoted (a bare off is a YAML 1.1 boolean); the quote style
	// depends on the Talos machinery encoder version.
	autoOff := strings.Contains(p, `auto: 'off'`) || strings.Contains(p, `auto: "off"`)
	if !strings.Contains(p, "kind: HostnameConfig") || !strings.Contains(p, "hostname: node-1") || !autoOff {
		t.Errorf("patch without the expected HostnameConfig:\n%s", p)
	}

	unnamed := named
	unnamed.Name = ""
	if p, _ := unnamed.Patch("eth0"); strings.Contains(p, "HostnameConfig") {
		t.Errorf("unnamed entry must not set a hostname:\n%s", p)
	}
}

// Omni generates cluster configs with Talos' generator, which adds
// "HostnameConfig auto: stable" for Talos 1.12+. The patch must override it
// with a valid result instead of combining "auto: stable" with a hostname.
func TestPatchHostnameOverridesGeneratedAuto(t *testing.T) {
	generated := network.NewHostnameConfigV1Alpha1()
	generated.ConfigAuto = new(nethelpers.AutoHostnameKindStable)
	base, err := container.New(generated)
	if err != nil {
		t.Fatal(err)
	}

	data, err := entry("1", "aa:bb:cc:dd:ee:01", "10.0.12.11/24").Patch("eth0")
	if err != nil {
		t.Fatal(err)
	}
	patch, err := configpatcher.LoadPatch([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := configpatcher.Apply(configpatcher.WithConfig(base), []configpatcher.Patch{patch})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	cfg, err := out.Config()
	if err != nil {
		t.Fatal(err)
	}

	var found bool
	for _, doc := range cfg.Documents() {
		h, ok := doc.(*network.HostnameConfigV1Alpha1)
		if !ok {
			continue
		}
		found = true
		if h.ConfigHostname != "node-1" || h.ConfigAuto == nil || *h.ConfigAuto != nethelpers.AutoHostnameKindOff {
			t.Errorf("merged HostnameConfig = hostname %q auto %v", h.ConfigHostname, h.ConfigAuto)
		}
		if _, err := h.Validate(nil); err != nil {
			t.Errorf("merged HostnameConfig is invalid: %v", err)
		}
	}
	if !found {
		t.Fatal("no HostnameConfig after merge")
	}
}

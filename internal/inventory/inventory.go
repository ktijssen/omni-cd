// Package inventory holds machines planned in Omni CD before they register
// with Omni. An entry identifies a machine by the MAC address of one of its
// network interfaces and carries the static network configuration that is
// sent to Omni as a machine-level config patch once the machine shows up.
//
// Omni applies machine-level patches to machines in maintenance mode right
// away (Talos 1.12+, multi-document network config only), so the machine
// switches from DHCP to its static address before it joins a cluster.
package inventory

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configpatcher"
	"github.com/siderolabs/talos/pkg/machinery/config/container"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/types/meta"
	"github.com/siderolabs/talos/pkg/machinery/config/types/network"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"

	"omni-cd/internal/omni"
)

// MaxNameservers is the maximum number of DNS servers per entry.
const MaxNameservers = 4

// Entry is a machine planned in Omni CD.
type Entry struct {
	ID string `json:"id"`
	// Name optionally identifies the machine in Omni CD. It is not sent to
	// the machine.
	Name string `json:"name,omitempty"`
	// MAC identifies the machine: the hardware address of one of its
	// interfaces, normalised to lower-case colon notation. Exactly one of MAC
	// and LLDP is set.
	MAC string `json:"mac,omitempty"`
	// LLDP identifies the machine by the switch port it is cabled to.
	LLDP *LLDPMatch `json:"lldp,omitempty"`
	// Interface is the name of the interface that gets the address, e.g.
	// enp1s0f1. Empty means the interface with MAC, or the interface the
	// LLDP switch port was seen on.
	Interface string `json:"interface,omitempty"`
	// Address is the static address with prefix length, e.g. 10.0.12.11/24.
	Address string `json:"address"`
	// Gateway is the default gateway; it must be inside Address's subnet.
	Gateway     string   `json:"gateway,omitempty"`
	Nameservers []string `json:"nameservers,omitempty"`
	// Labels are set on the machine in Omni (MachineLabels) once it is
	// matched, e.g. for machine class selectors.
	Labels map[string]string `json:"labels,omitempty"`
	// AppliedLabels are the labels Omni CD has confirmed on the bound
	// machine. Set by Omni CD, never by the user: a label in here that is
	// gone from the machine in Omni was removed there, so it is removed from
	// the entry as well instead of being set again.
	AppliedLabels map[string]string `json:"appliedLabels,omitempty"`
	// MachineID is the UUID of the machine the entry was last matched to.
	// It is set by Omni CD, never by the user: when that machine is deleted
	// from Omni, the entry is deleted too.
	MachineID string `json:"machineId,omitempty"`
}

// LLDPMatch selects a machine by the switch port one of its links is
// connected to, as reported over LLDP (Talos 1.15+).
type LLDPMatch struct {
	// Switch matches the neighbor's system name (case-insensitive) or
	// chassis ID.
	Switch string `json:"switch"`
	// Port matches the neighbor's port ID or port description.
	Port string `json:"port"`
}

// Matches reports whether an LLDP neighbor is this switch port.
func (l LLDPMatch) Matches(n omni.LLDPNeighbor) bool {
	sw := strings.EqualFold(n.SystemName, l.Switch) || strings.EqualFold(n.ChassisID, l.Switch)
	port := n.PortID == l.Port || (n.PortDescription != "" && n.PortDescription == l.Port)
	return sw && port
}

// NormalizeMAC parses a 48-bit MAC address in colon, dash or dot notation
// and returns it in lower-case colon notation.
func NormalizeMAC(s string) (string, error) {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 {
		return "", fmt.Errorf("invalid MAC address %q", s)
	}
	return hw.String(), nil
}

// Normalize trims the entry's fields and normalises the MAC address. It
// returns an error only for an unparsable MAC.
func (e *Entry) Normalize() error {
	// The name becomes the machine's hostname; hostnames are lower-case.
	e.Name = strings.ToLower(strings.TrimSpace(e.Name))
	e.Interface = strings.TrimSpace(e.Interface)
	if len(e.Labels) > 0 {
		labels := make(map[string]string, len(e.Labels))
		for k, v := range e.Labels {
			if k = strings.TrimSpace(k); k != "" {
				labels[k] = strings.TrimSpace(v)
			}
		}
		e.Labels = labels
	}
	if len(e.Labels) == 0 {
		e.Labels = nil
	}
	e.Address = strings.TrimSpace(e.Address)
	e.Gateway = strings.TrimSpace(e.Gateway)
	ns := make([]string, 0, len(e.Nameservers))
	for _, n := range e.Nameservers {
		if n = strings.TrimSpace(n); n != "" {
			ns = append(ns, n)
		}
	}
	e.Nameservers = ns
	if len(e.Nameservers) == 0 {
		e.Nameservers = nil
	}
	if e.LLDP != nil {
		e.LLDP.Switch = strings.TrimSpace(e.LLDP.Switch)
		e.LLDP.Port = strings.TrimSpace(e.LLDP.Port)
		if e.LLDP.Switch == "" && e.LLDP.Port == "" {
			e.LLDP = nil
		}
	}
	e.MAC = strings.TrimSpace(e.MAC)
	if e.MAC == "" {
		return nil
	}
	mac, err := NormalizeMAC(e.MAC)
	if err != nil {
		return err
	}
	e.MAC = mac
	return nil
}

// DisplayName returns the name, or the identifier for an unnamed entry.
func (e Entry) DisplayName() string {
	if e.Name != "" {
		return e.Name
	}
	return e.Identifier()
}

// Identifier describes how the entry finds its machine: the MAC, or
// "switch port" for LLDP.
func (e Entry) Identifier() string {
	if e.LLDP != nil {
		return e.LLDP.Switch + " " + e.LLDP.Port
	}
	return e.MAC
}

// Prefix returns the parsed static address.
func (e Entry) Prefix() (netip.Prefix, error) {
	p, err := netip.ParsePrefix(e.Address)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("address %q must be an IP with prefix length, e.g. 10.0.12.11/24", e.Address)
	}
	return p, nil
}

// Validate checks a normalised entry.
func (e Entry) Validate() error {
	if e.Name != "" && !validHostname(e.Name) {
		return fmt.Errorf("name %q is used as the hostname, so it may only contain letters, digits, '-' and '.' (each part 1-63 characters, not starting or ending with '-')", e.Name)
	}
	switch {
	case e.MAC == "" && e.LLDP == nil:
		return errors.New("a MAC address or an LLDP switch and port is required")
	case e.MAC != "" && e.LLDP != nil:
		return errors.New("use either a MAC address or an LLDP switch and port, not both")
	case e.LLDP != nil:
		if e.LLDP.Switch == "" || e.LLDP.Port == "" {
			return errors.New("LLDP needs both a switch and a port")
		}
		if len(e.LLDP.Switch) > 128 || len(e.LLDP.Port) > 128 {
			return errors.New("LLDP switch and port must be at most 128 characters")
		}
	default:
		if _, err := NormalizeMAC(e.MAC); err != nil {
			return err
		}
		if hw, _ := net.ParseMAC(e.MAC); hw[0]&1 == 1 {
			return fmt.Errorf("MAC address %s is a multicast address", e.MAC)
		}
	}
	if err := validateLabels(e.Labels); err != nil {
		return err
	}
	if e.Interface != "" && !validInterfaceName(e.Interface) {
		return fmt.Errorf("interface %q is not a valid interface name (up to 15 characters, no spaces or slashes)", e.Interface)
	}
	p, err := e.Prefix()
	if err != nil {
		return err
	}
	addr := p.Addr()
	if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.IsLinkLocalUnicast() {
		return fmt.Errorf("address %s cannot be used for a machine", addr)
	}
	if addr.Is4() && p.Bits() < 31 {
		if addr == p.Masked().Addr() {
			return fmt.Errorf("address %s is the network address of %s", addr, p.Masked())
		}
		if addr == broadcast(p) {
			return fmt.Errorf("address %s is the broadcast address of %s", addr, p.Masked())
		}
	}
	if e.Gateway != "" {
		gw, err := netip.ParseAddr(e.Gateway)
		if err != nil {
			return fmt.Errorf("gateway %q is not an IP address", e.Gateway)
		}
		if gw.Is4() != addr.Is4() {
			return errors.New("gateway and address must both be IPv4 or both IPv6")
		}
		if gw == addr {
			return errors.New("gateway cannot be the machine's own address")
		}
		// An off-subnet gateway needs an extra on-link route; keep it simple
		// and require the common case, which also catches typos.
		if !p.Contains(gw) {
			return fmt.Errorf("gateway %s is outside %s", gw, p.Masked())
		}
	}
	if len(e.Nameservers) > MaxNameservers {
		return fmt.Errorf("at most %d DNS servers", MaxNameservers)
	}
	for _, n := range e.Nameservers {
		if _, err := netip.ParseAddr(n); err != nil {
			return fmt.Errorf("DNS server %q is not an IP address", n)
		}
	}
	return nil
}

// MaxLabels is the maximum number of labels per entry.
const MaxLabels = 16

var (
	labelNameRe   = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
	labelPrefixRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
)

// validateLabels checks label keys and values with the Kubernetes rules
// (optional "prefix/" + name, values up to 63 characters) and rejects Omni's
// own omni.sidero.dev/ labels.
func validateLabels(labels map[string]string) error {
	if len(labels) > MaxLabels {
		return fmt.Errorf("at most %d labels", MaxLabels)
	}
	for k, v := range labels {
		if strings.HasPrefix(k, "omni.sidero.dev/") {
			return fmt.Errorf("label %q: omni.sidero.dev/ labels are managed by Omni", k)
		}
		name := k
		if prefix, rest, ok := strings.Cut(k, "/"); ok {
			if !labelPrefixRe.MatchString(prefix) {
				return fmt.Errorf("label key %q has an invalid prefix", k)
			}
			name = rest
		}
		if !labelNameRe.MatchString(name) {
			return fmt.Errorf("label key %q: use letters, digits, '-', '_' and '.' (up to 63 characters)", k)
		}
		if v != "" && !labelNameRe.MatchString(v) {
			return fmt.Errorf("label %q: value %q may only contain letters, digits, '-', '_' and '.' (up to 63 characters)", k, v)
		}
	}
	return nil
}

// validHostname reports whether s is a valid (RFC 1123) host name of at most
// 64 characters.
func validHostname(s string) bool {
	if len(s) > 64 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// validInterfaceName follows the Linux rules for interface names.
func validInterfaceName(s string) bool {
	if len(s) > 15 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == '/' || r == ':' || r > '~' {
			return false
		}
	}
	return true
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	hostBits := 32 - p.Bits()
	for i := 3; i >= 0 && hostBits > 0; i-- {
		n := min(hostBits, 8)
		b[i] |= byte(1<<n - 1)
		hostBits -= n
	}
	return netip.AddrFrom4(b)
}

// Patch renders the machine config patch for the entry: a LinkConfig for the
// interface named link (the machine's interface with the entry's MAC) with
// the static address and default route, a HostnameConfig when the entry has
// a name, and optionally a ResolverConfig. The
// result is loaded with Talos' config patcher, as Omni does, so an invalid
// patch is never sent.
func (e Entry) Patch(link string) (string, error) {
	if link == "" {
		return "", errors.New("interface name is unknown")
	}
	p, err := e.Prefix()
	if err != nil {
		return "", err
	}

	linkCfg := network.NewLinkConfigV1Alpha1(link)
	linkCfg.LinkAddresses = []network.AddressConfig{{AddressAddress: p}}
	if e.Gateway != "" {
		gw := netip.MustParseAddr(e.Gateway)
		linkCfg.LinkRoutes = []network.RouteConfig{{RouteGateway: meta.Addr{Addr: gw}}}
	}

	docs := []config.Document{linkCfg}
	if e.Name != "" {
		// Talos generates "auto: stable" for cluster configs; "auto" and
		// "hostname" may only be combined when auto is "off", and the patch
		// value overrides the generated one when they are merged.
		hostname := network.NewHostnameConfigV1Alpha1()
		hostname.ConfigAuto = new(nethelpers.AutoHostnameKindOff)
		hostname.ConfigHostname = e.Name
		docs = append(docs, hostname)
	}
	if len(e.Nameservers) > 0 {
		resolver := network.NewResolverConfigV1Alpha1()
		for _, n := range e.Nameservers {
			resolver.ResolverNameservers = append(resolver.ResolverNameservers,
				network.NameserverConfig{Address: meta.Addr{Addr: netip.MustParseAddr(n)}})
		}
		docs = append(docs, resolver)
	}

	c, err := container.New(docs...)
	if err != nil {
		return "", err
	}
	out, err := c.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		return "", err
	}
	if _, err := configpatcher.LoadPatch(out); err != nil {
		return "", fmt.Errorf("generated patch does not load: %w", err)
	}
	return string(out), nil
}

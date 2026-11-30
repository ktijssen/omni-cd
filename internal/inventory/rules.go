package inventory

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"omni-cd/internal/omni"
)

// LabelRule labels every machine that sees a matching switch (and port)
// over LLDP, without an inventory entry per machine. Label values can take
// parts of the neighbor: {switch}, {port}, and {1}, {2}, … for what each "*"
// of the switch pattern, then of the port pattern, matched.
type LabelRule struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Switch matches the neighbor's system name or chassis ID,
	// case-insensitively; "*" matches any text.
	Switch string `json:"switch"`
	// Port optionally matches the neighbor's port ID or port description in
	// the same way; empty matches every port.
	Port   string            `json:"port,omitempty"`
	Labels map[string]string `json:"labels"`
}

// MaxRuleNameLength bounds a rule's name.
const MaxRuleNameLength = 64

var placeholderRe = regexp.MustCompile(`\{([^{}]*)\}`)

// Normalize trims the rule's fields.
func (r *LabelRule) Normalize() {
	r.Name = strings.TrimSpace(r.Name)
	r.Switch = strings.TrimSpace(r.Switch)
	r.Port = strings.TrimSpace(r.Port)
	labels := make(map[string]string, len(r.Labels))
	for k, v := range r.Labels {
		if k = strings.TrimSpace(k); k != "" {
			labels[k] = strings.TrimSpace(v)
		}
	}
	r.Labels = labels
}

// Validate checks a normalised rule.
func (r LabelRule) Validate() error {
	switch {
	case r.Name == "":
		return errors.New("a name is required")
	case len(r.Name) > MaxRuleNameLength:
		return fmt.Errorf("the name may be at most %d characters", MaxRuleNameLength)
	case r.Switch == "":
		return errors.New("a switch pattern is required (use * for every switch)")
	case len(r.Switch) > 128 || len(r.Port) > 128:
		return errors.New("switch and port patterns must be at most 128 characters")
	case len(r.Labels) == 0:
		return errors.New("at least one label is required")
	}
	captures := strings.Count(r.Switch, "*") + strings.Count(r.Port, "*")
	// Check the label rules with every placeholder replaced by a valid
	// value; the real values are checked (and cleaned) when applied.
	static := make(map[string]string, len(r.Labels))
	for k, v := range r.Labels {
		for _, m := range placeholderRe.FindAllStringSubmatch(v, -1) {
			switch name := m[1]; name {
			case "switch", "port":
			default:
				n, err := strconv.Atoi(name)
				if err != nil || n < 1 {
					return fmt.Errorf("label %q: unknown placeholder {%s} (use {switch}, {port}, or {1}, {2}, … for the *s of the patterns)", k, name)
				}
				if n > captures {
					return fmt.Errorf("label %q: {%d} needs at least %d * in the switch and port patterns", k, n, n)
				}
			}
		}
		static[k] = placeholderRe.ReplaceAllString(v, "x")
	}
	return validateLabels(static)
}

// Captures returns what the patterns' "*"s matched when n is a neighbor the
// rule selects, and whether it is one.
func (r LabelRule) Captures(n omni.LLDPNeighbor) ([]string, bool) {
	var sw []string
	ok := false
	for _, name := range []string{n.SystemName, n.ChassisID} {
		if name == "" {
			continue
		}
		if sw, ok = globMatch(r.Switch, name); ok {
			break
		}
	}
	if !ok {
		return nil, false
	}
	if r.Port == "" {
		return sw, true
	}
	for _, port := range []string{n.PortID, n.PortDescription} {
		if port == "" {
			continue
		}
		if p, ok := globMatch(r.Port, port); ok {
			return append(sw, p...), true
		}
	}
	return nil, false
}

// Render fills in a rule's label values for a neighbor it matched.
// Rendered values are cleaned into valid label values: characters a label
// value cannot hold (e.g. "/" in Gi1/0/12) become "-". Keys whose value is
// empty after cleaning but used a placeholder are left out.
func (r LabelRule) Render(n omni.LLDPNeighbor, captures []string) map[string]string {
	sw := n.SystemName
	if sw == "" {
		sw = n.ChassisID
	}
	out := make(map[string]string, len(r.Labels))
	for k, v := range r.Labels {
		if !strings.Contains(v, "{") {
			out[k] = v
			continue
		}
		val := placeholderRe.ReplaceAllStringFunc(v, func(ph string) string {
			switch name := ph[1 : len(ph)-1]; name {
			case "switch":
				return sw
			case "port":
				return n.PortID
			default:
				if i, err := strconv.Atoi(name); err == nil && i >= 1 && i <= len(captures) {
					return captures[i-1]
				}
				return ""
			}
		})
		if val = cleanLabelValue(val); val != "" {
			out[k] = val
		}
	}
	return out
}

// cleanLabelValue turns s into a valid label value: invalid characters
// become "-", at most 63 characters, starting and ending with a letter or
// digit.
func cleanLabelValue(s string) string {
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			b[i] = '-'
		}
	}
	s = string(b)
	if len(s) > 63 {
		s = s[:63]
	}
	return strings.TrimFunc(s, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9')
	})
}

// globMatch matches s against a pattern where "*" matches any text (as
// little as possible), case-insensitively, and returns what each "*"
// matched, with the case of s.
func globMatch(pattern, s string) ([]string, bool) {
	parts := strings.Split(pattern, "*")
	var b strings.Builder
	b.WriteString("(?is)^")
	for i, p := range parts {
		if i > 0 {
			b.WriteString("(.*?)")
		}
		b.WriteString(regexp.QuoteMeta(p))
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, false
	}
	m := re.FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}
	return m[1:], true
}

// RuleResult is what the label rules give one machine.
type RuleResult struct {
	// Labels are the labels to set: every key the matching rules agree on.
	Labels map[string]string
	// Conflicts lists keys that matching rules (or the same rule through
	// different switch ports) give different values; they are not set.
	Conflicts []string
	// ByRule holds, per matching rule ID, the labels it gave the machine
	// (including conflicting keys).
	ByRule map[string]map[string]string
}

// EvaluateRules applies the rules to a machine's LLDP neighbors.
func EvaluateRules(rules []LabelRule, m omni.Machine) RuleResult {
	res := RuleResult{ByRule: map[string]map[string]string{}}
	values := map[string]map[string]bool{}
	for _, r := range rules {
		for _, n := range m.LLDP {
			caps, ok := r.Captures(n)
			if !ok {
				continue
			}
			got := r.Render(n, caps)
			if res.ByRule[r.ID] == nil {
				res.ByRule[r.ID] = map[string]string{}
			}
			for k, v := range got {
				res.ByRule[r.ID][k] = v
				if values[k] == nil {
					values[k] = map[string]bool{}
				}
				values[k][v] = true
			}
		}
	}
	for k, vs := range values {
		if len(vs) > 1 {
			res.Conflicts = append(res.Conflicts, k)
			continue
		}
		if res.Labels == nil {
			res.Labels = map[string]string{}
		}
		for v := range vs {
			res.Labels[k] = v
		}
	}
	sort.Strings(res.Conflicts)
	return res
}

// LLDPKnown reports whether the machine's LLDP neighbors are known for
// sure: read successfully, or not supported by its Talos. Otherwise (not
// read yet, read failed) rule labels are left as they are.
func LLDPKnown(m omni.Machine) bool {
	return m.LLDPStatus == "ok" || m.LLDPStatus == "unavailable"
}

// RuleKeys returns every label key the rules can set.
func RuleKeys(rules []LabelRule) map[string]bool {
	out := map[string]bool{}
	for _, r := range rules {
		for k := range r.Labels {
			out[k] = true
		}
	}
	return out
}

// CloneRule returns a deep copy of r.
func CloneRule(r LabelRule) LabelRule {
	r.Labels = maps.Clone(r.Labels)
	return r
}

// SortedKeys returns the keys of m in order.
func SortedKeys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

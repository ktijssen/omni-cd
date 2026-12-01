package omni

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cosi-project/runtime/pkg/resource"
	resourcepb "github.com/cosi-project/runtime/pkg/resource/protobuf"
	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	omnispec "github.com/siderolabs/omni/client/api/omni/specs"
	"github.com/siderolabs/omni/client/pkg/client"
	"github.com/siderolabs/omni/client/pkg/diff"
	omniapi "github.com/siderolabs/omni/client/pkg/omni/resources/omni"
	sysresources "github.com/siderolabs/omni/client/pkg/omni/resources/system"
	"github.com/siderolabs/omni/client/pkg/template/operations"
	"go.yaml.in/yaml/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
)

// ============================================================
// Client initialisation
// ============================================================

var (
	omniClient            *client.Client
	omniState             cosistate.State
	omniEndpoint          string
	omniServiceAccountKey string
)

// CacheTTL bounds how long a watch-maintained cache is trusted after its last
// update. The caches have exactly one writer — the watch callbacks — so a watch
// that stalls without returning an error would otherwise serve frozen data
// forever, making resources created directly in Omni permanently invisible.
// Past the TTL the getters report not-ok and every caller falls back to a direct
// query, so staleness is bounded even when the watch is wedged.
const CacheTTL = 90 * time.Second

// clusterSnapshot caches the latest cluster IDs and tearing-down set from
// WatchClusters so reconcile can skip API round-trips.
var (
	clusterCacheMu    sync.RWMutex
	cachedClusterIDs  []string
	cachedTearingDown map[string]bool
	clusterCacheAt    time.Time // zero = never populated
)

// machineClassCache caches the latest MachineClass content from WatchMachineClasses.
var (
	mcCacheMu            sync.RWMutex
	cachedMachineClasses map[string]string // id -> YAML content
	mcCacheAt            time.Time         // zero = never populated
)

// cacheFresh reports whether a cache stamped at the given time is still within
// CacheTTL. A zero time means the cache was never populated.
func cacheFresh(at time.Time) bool {
	return !at.IsZero() && time.Since(at) < CacheTTL
}

// CacheClusterSnapshot stores the latest IDs and tearing-down set from the
// watch so callers can read them without an extra API call.
func CacheClusterSnapshot(allIDs []string, tearingDown map[string]bool) {
	clusterCacheMu.Lock()
	cachedClusterIDs = allIDs
	cachedTearingDown = tearingDown
	clusterCacheAt = time.Now()
	clusterCacheMu.Unlock()
}

// GetCachedClusterIDsWithPhases returns the watch-maintained cache.
// ok is false when the cache has not been populated yet (before the first watch
// bootstrap) or when its contents are older than CacheTTL.
func GetCachedClusterIDsWithPhases() (allIDs []string, tearingDown map[string]bool, ok bool) {
	clusterCacheMu.RLock()
	defer clusterCacheMu.RUnlock()
	if !cacheFresh(clusterCacheAt) {
		return nil, nil, false
	}
	ids := make([]string, len(cachedClusterIDs))
	copy(ids, cachedClusterIDs)
	td := make(map[string]bool, len(cachedTearingDown))
	for k, v := range cachedTearingDown {
		td[k] = v
	}
	return ids, td, true
}

// CacheMachineClassSnapshot stores the latest MachineClass content from the watch.
func CacheMachineClassSnapshot(content map[string]string) {
	mcCacheMu.Lock()
	cachedMachineClasses = content
	mcCacheAt = time.Now()
	mcCacheMu.Unlock()
}

// GetCachedMachineClasses returns the watch-maintained machine class cache.
// ok is false when the cache has not been populated yet or when its contents are
// older than CacheTTL.
func GetCachedMachineClasses() (map[string]string, bool) {
	mcCacheMu.RLock()
	defer mcCacheMu.RUnlock()
	if !cacheFresh(mcCacheAt) {
		return nil, false
	}
	out := make(map[string]string, len(cachedMachineClasses))
	for k, v := range cachedMachineClasses {
		out[k] = v
	}
	return out, true
}

// ClearCache resets the cluster and machine class caches. Must be called when
// switching to a different Omni instance so stale data from the previous
// instance does not pollute the new connection.
func ClearCache() {
	clusterCacheMu.Lock()
	cachedClusterIDs = nil
	cachedTearingDown = nil
	clusterCacheAt = time.Time{}
	clusterCacheMu.Unlock()

	mcCacheMu.Lock()
	cachedMachineClasses = nil
	mcCacheAt = time.Time{}
	mcCacheMu.Unlock()
}

// keepaliveParams enables gRPC-level keepalive pings on the persistent client.
//
// Without these, a connection that is silently black-holed (NAT/load-balancer
// idle timeout, DNS or routing change, Omni restart) stays "open" from gRPC's
// point of view indefinitely. Long-lived watch streams then block forever
// without ever returning an error, so their reconnect loops never fire and the
// watch-maintained caches freeze. With keepalive a dead connection surfaces
// as an Errored watch event and the watch reconnects on its own.
//
// Note: the Omni client (v1.14) appends its own keepalive (Time: 1m, default
// 20s timeout) after these options, and the last one wins, so in practice a
// dead connection is detected within about 80s.
var keepaliveParams = keepalive.ClientParameters{
	Time:                30 * time.Second,
	Timeout:             10 * time.Second,
	PermitWithoutStream: true,
}

// Init creates the Omni gRPC client. Must be called once at startup before
// any other function in this package.
func Init(endpoint, serviceAccountKey string) error {
	ClearCache()
	c, err := client.New(endpoint,
		client.WithServiceAccount(serviceAccountKey),
		client.WithGrpcOpts(
			grpc.WithKeepaliveParams(keepaliveParams),
			grpc.WithStatsHandler(connStatsHandler{}),
		),
	)
	if err != nil {
		return fmt.Errorf("failed to create Omni client: %w", err)
	}
	omniClient = c
	omniState = c.Omni().State()
	omniEndpoint = endpoint
	omniServiceAccountKey = serviceAccountKey
	return nil
}

// ============================================================
// Connectivity
// ============================================================

// CheckConnectivity verifies that the Omni API is reachable by reading the
// SysVersion resource.
func CheckConnectivity() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := safe.StateGet[*sysresources.SysVersion](ctx, omniState,
		sysresources.NewSysVersion(sysresources.SysVersionID).Metadata())
	return err
}

// TestConnectivity creates a throwaway client to verify credentials without
// touching the global omniClient state.
func TestConnectivity(endpoint, serviceAccountKey string) error {
	c, err := client.New(endpoint, client.WithServiceAccount(serviceAccountKey))
	if err != nil {
		return fmt.Errorf("failed to create client: %w", err)
	}
	defer c.Close()
	st := c.Omni().State()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err = safe.StateGet[*sysresources.SysVersion](ctx, st,
		sysresources.NewSysVersion(sysresources.SysVersionID).Metadata())
	return err
}

// ============================================================
// Version
// ============================================================

// GetOmniVersion returns the Omni backend version string.
func GetOmniVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sv, err := safe.StateGet[*sysresources.SysVersion](ctx, omniState,
		sysresources.NewSysVersion(sysresources.SysVersionID).Metadata())
	if err != nil {
		return "unknown"
	}
	return sv.TypedSpec().Value.GetBackendVersion()
}

// ============================================================
// Machine Classes
// ============================================================

// Apply applies a YAML resource file to Omni (create or update any resource).
// Supports multi-document YAML files separated by ---.
func Apply(file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return applyBytes(ctx, data, nil)
}

// ApplyIDs applies only the resources from file whose metadata ID is in allowedIDs.
// If allowedIDs is nil, all resources in the file are applied (same as Apply).
func ApplyIDs(file string, allowedIDs map[string]bool) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return applyBytes(ctx, data, allowedIDs)
}

func applyBytes(ctx context.Context, data []byte, allowedIDs map[string]bool) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var res resourcepb.YAMLResource
		if err := dec.Decode(&res); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("failed to decode resource: %w", err)
		}
		r := res.Resource()
		if allowedIDs != nil && !allowedIDs[r.Metadata().ID()] {
			continue
		}
		got, err := omniState.Get(ctx, r.Metadata())
		if cosistate.IsNotFoundError(err) {
			if createErr := omniState.Create(ctx, r); createErr != nil {
				return fmt.Errorf("failed to create %s %q: %w", r.Metadata().Type(), r.Metadata().ID(), createErr)
			}
		} else if err == nil {
			r.Metadata().SetVersion(got.Metadata().Version())
			if updateErr := omniState.Update(ctx, r); updateErr != nil {
				return fmt.Errorf("failed to update %s %q: %w", r.Metadata().Type(), r.Metadata().ID(), updateErr)
			}
		} else {
			return fmt.Errorf("failed to get %s %q: %w", r.Metadata().Type(), r.Metadata().ID(), err)
		}
	}
}

// MCDryRunResult holds the per-resource result of a dry run.
type MCDryRunResult struct {
	Diff string // empty = in sync
	// Missing is true when the resource does not exist in Omni at all, i.e. the
	// diff is a pure creation rather than a change to an existing resource.
	Missing bool
	Err     error // non-nil = decode/API error for this resource
}

// MachineClassDryRunPerID runs a dry-run for every resource in file and returns
// a map of resource-ID → result. Callers can then handle each ID independently.
func MachineClassDryRunPerID(file string) (map[string]MCDryRunResult, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	results := map[string]MCDryRunResult{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var yamlRes resourcepb.YAMLResource
		if err := dec.Decode(&yamlRes); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to decode resource: %w", err)
		}
		fileRes := yamlRes.Resource()
		id := fileRes.Metadata().ID()
		liveRes, err := omniState.Get(ctx, fileRes.Metadata())
		if cosistate.IsNotFoundError(err) {
			fileYAML, specErr := marshalResourceYAML(fileRes)
			if specErr != nil {
				results[id] = MCDryRunResult{Missing: true, Diff: fmt.Sprintf("+ new: %s %q", fileRes.Metadata().Type(), id)}
			} else {
				body, dErr := diff.Compute(nil, []byte(fileYAML))
				if dErr != nil || body == "" {
					body = fileYAML
				}
				results[id] = MCDryRunResult{Missing: true, Diff: fmt.Sprintf("--- /dev/null\n+++ %s\n%s", resource.String(fileRes), body)}
			}
			continue
		}
		if err != nil {
			results[id] = MCDryRunResult{Err: err}
			continue
		}
		fileSpec, e1 := marshalSpecYAML(fileRes)
		liveSpec, e2 := marshalSpecYAML(liveRes)
		if e1 != nil || e2 != nil {
			results[id] = MCDryRunResult{Diff: fmt.Sprintf("~ changed: %s %q", fileRes.Metadata().Type(), id)}
			continue
		}
		if fileSpec != liveSpec {
			body, dErr := diff.Compute([]byte(liveSpec), []byte(fileSpec))
			if dErr != nil || body == "" {
				body = fmt.Sprintf("--- live\n%s\n+++ desired\n%s", liveSpec, fileSpec)
			}
			results[id] = MCDryRunResult{Diff: fmt.Sprintf("--- %s\n+++ %s\n%s", resource.String(liveRes), resource.String(fileRes), body)}
		} else {
			results[id] = MCDryRunResult{} // in sync
		}
	}
	return results, nil
}

// MachineClassDryRun checks whether a machine class file would change the live
// state. Returns a non-empty diff string if changes are needed, empty string if
// already in sync, and an error if the file is invalid.
func MachineClassDryRun(file string) (string, error) {
	perID, err := MachineClassDryRunPerID(file)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, r := range perID {
		if r.Err != nil {
			return "", r.Err
		}
		if r.Diff != "" {
			parts = append(parts, r.Diff)
		}
	}
	return strings.Join(parts, "\n"), nil
}

// marshalResourceYAML marshals a resource (metadata + spec) to a YAML string.
func marshalResourceYAML(r resource.Resource) (string, error) {
	v, err := resource.MarshalYAML(r)
	if err != nil {
		return "", err
	}
	out, err := yaml.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// marshalSpecYAML marshals only the spec portion of a resource to YAML.
func marshalSpecYAML(r resource.Resource) (string, error) {
	out, err := yaml.Marshal(r.Spec())
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// GetMachineClassIDs returns all machine class IDs currently registered in Omni.
func GetMachineClassIDs() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.MachineClass](ctx, omniState)
	if err != nil {
		return nil, err
	}
	var ids []string
	list.ForEach(func(r *omniapi.MachineClass) {
		ids = append(ids, r.Metadata().ID())
	})
	return ids, nil
}

// GetLiveMachineClass returns the live machine class state as a YAML string.
func GetLiveMachineClass(id string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mc, err := safe.StateGet[*omniapi.MachineClass](ctx, omniState, omniapi.NewMachineClass(id).Metadata())
	if err != nil {
		return "", err
	}
	return marshalResourceYAML(mc)
}

// GetAllLiveMachineClasses fetches all machine classes as YAML strings, keyed by ID.
func GetAllLiveMachineClasses() (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.MachineClass](ctx, omniState)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string)
	var iterErr error
	list.ForEach(func(r *omniapi.MachineClass) {
		if iterErr != nil {
			return
		}
		y, e := marshalResourceYAML(r)
		if e != nil {
			iterErr = e
			return
		}
		result[r.Metadata().ID()] = y
	})
	return result, iterErr
}

// GetAllMachineHostnames returns a map of machine UUID -> hostname for every
// machine known to Omni. The hostname comes from the MachineStatus network spec.
func GetAllMachineHostnames() (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.MachineStatus](ctx, omniState)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string)
	list.ForEach(func(r *omniapi.MachineStatus) {
		hn := r.TypedSpec().Value.GetNetwork().GetHostname()
		if hn != "" {
			result[r.Metadata().ID()] = hn
		}
	})
	return result, nil
}

// GetMachineSetNodes returns machine UUIDs grouped by MachineSet resource ID
// for a given cluster.  The map key is the MachineSet ID (e.g.
// "mycluster-control-planes") and the value is the list of machine UUIDs
// allocated to that MachineSet.
func GetMachineSetNodes(clusterID string) (map[string][]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.MachineSetNode](ctx, omniState,
		cosistate.WithLabelQuery(resource.LabelEqual(omniapi.LabelCluster, clusterID)))
	if err != nil {
		return nil, err
	}
	result := make(map[string][]string)
	list.ForEach(func(r *omniapi.MachineSetNode) {
		ms, _ := r.Metadata().Labels().Get(omniapi.LabelMachineSet)
		if ms != "" {
			result[ms] = append(result[ms], r.Metadata().ID())
		}
	})
	return result, nil
}

// DeleteMachineClass deletes a machine class from Omni by ID.
// Returns the error message as the first return value (for "still in use" checks).
func DeleteMachineClass(id string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	md := omniapi.NewMachineClass(id).Metadata()
	if err := omniState.TeardownAndDestroy(ctx, md); err != nil {
		return err.Error(), err
	}
	return "", nil
}

// ============================================================
// Cluster Templates
// ============================================================

// templateOpMu serialises all cluster-template operations that use os.Chdir,
// because os.Chdir is process-wide and not safe for concurrent use.
var templateOpMu sync.Mutex

// withTemplateDir chdirs to the directory of file, calls fn, then restores the
// original working directory. Must be called with templateOpMu held.
func withTemplateDir(file string, fn func() error) error {
	orig, err := os.Getwd()
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.Chdir(dir); err != nil {
		return err
	}
	defer os.Chdir(orig) //nolint:errcheck
	return fn()
}

// ClusterTemplateValidate validates a cluster template file (offline, no API access).
func ClusterTemplateValidate(file string) error {
	templateOpMu.Lock()
	defer templateOpMu.Unlock()

	return withTemplateDir(file, func() error {
		f, err := os.Open(filepath.Base(file))
		if err != nil {
			return err
		}
		defer f.Close() //nolint:errcheck
		root, err := os.OpenRoot(".")
		if err != nil {
			return err
		}
		defer root.Close() //nolint:errcheck
		return operations.ValidateTemplate(f, root)
	})
}

// ClusterTemplateSync syncs a cluster template to Omni (create/update/delete resources).
func ClusterTemplateSync(file string) error {
	templateOpMu.Lock()
	defer templateOpMu.Unlock()

	return withTemplateDir(file, func() error {
		f, err := os.Open(filepath.Base(file))
		if err != nil {
			return err
		}
		defer f.Close() //nolint:errcheck
		root, err := os.OpenRoot(".")
		if err != nil {
			return err
		}
		defer root.Close() //nolint:errcheck
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		return operations.SyncTemplate(ctx, f, io.Discard, omniState,
			operations.SyncOptions{}, root)
	})
}

// ClusterTemplateDiff returns the human-readable diff for a cluster template.
// Returns empty string if there are no changes.
func ClusterTemplateDiff(file string) (string, error) {
	templateOpMu.Lock()
	defer templateOpMu.Unlock()

	var result string
	err := withTemplateDir(file, func() error {
		f, err := os.Open(filepath.Base(file))
		if err != nil {
			return err
		}
		defer f.Close() //nolint:errcheck
		root, err := os.OpenRoot(".")
		if err != nil {
			return err
		}
		defer root.Close() //nolint:errcheck
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var buf strings.Builder
		if err := operations.DiffTemplate(ctx, f, &buf, omniState, root); err != nil {
			return err
		}
		result = buf.String()
		return nil
	})
	return result, err
}

// ============================================================
// Clusters
// ============================================================

// GetClusterIDs returns all cluster IDs currently registered in Omni.
func GetClusterIDs() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.Cluster](ctx, omniState)
	if err != nil {
		return nil, err
	}
	var ids []string
	list.ForEach(func(r *omniapi.Cluster) {
		ids = append(ids, r.Metadata().ID())
	})
	return ids, nil
}

// GetClusterIDsWithPhases returns all cluster IDs and a set of IDs that are
// currently in the TearingDown phase (i.e. being deleted in Omni).
func GetClusterIDsWithPhases() (allIDs []string, tearingDown map[string]bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := safe.StateListAll[*omniapi.Cluster](ctx, omniState)
	if err != nil {
		return nil, nil, err
	}
	tearingDown = make(map[string]bool)
	list.ForEach(func(r *omniapi.Cluster) {
		id := r.Metadata().ID()
		allIDs = append(allIDs, id)
		if r.Metadata().Phase() == resource.PhaseTearingDown {
			tearingDown[id] = true
		}
	})
	return allIDs, tearingDown, nil
}

// ClusterExistsInOmni reports whether a Cluster resource with the given ID
// currently exists in Omni.
//
// It prefers the watch-maintained snapshot so the common case costs no RPC.
// When the snapshot has not been bootstrapped yet — at startup, and after
// ClearCache() on an Omni instance switch — it falls back to a direct Get, so
// callers never have to infer absence from an unpopulated cache.
//
// ok is false only when Omni itself could not be reached. Callers MUST treat
// ok=false as "unknown" and keep their previous behaviour; reporting a cluster
// as absent on the strength of exists=false when ok=false would make every
// cluster flash as missing whenever Omni is briefly unreachable.
func ClusterExistsInOmni(id string) (exists, ok bool) {
	if cachedIDs, _, cacheOK := GetCachedClusterIDsWithPhases(); cacheOK {
		for _, cid := range cachedIDs {
			if cid == id {
				return true, true
			}
		}
		return false, true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := safe.StateGet[*omniapi.Cluster](ctx, omniState, omniapi.NewCluster(id).Metadata()); err != nil {
		if cosistate.IsNotFoundError(err) {
			return false, true
		}
		return false, false
	}
	return true, true
}

// WatchClusterConfigChanges watches MachineSet resources for changes made
// directly in Omni (outside of omni-cd). Calls onChanged with the affected
// cluster ID on every Created, Updated, or Destroyed event.
// Cluster-level config changes are delivered via the onClusterChange callback
// in WatchClusters, so no separate Cluster watch is needed here.
// Does NOT bootstrap initial state — only fires on actual changes.
// Blocks until ctx is cancelled. Run in a goroutine.
func WatchClusterConfigChanges(ctx context.Context, onChanged func(clusterID string)) error {
	machineSetCh := make(chan safe.WrappedStateEvent[*omniapi.MachineSet], 64)
	if err := safe.StateWatchKind[*omniapi.MachineSet](ctx, omniState, omniapi.NewMachineSet("").Metadata(), machineSetCh); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-machineSetCh:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Created, cosistate.Updated, cosistate.Destroyed:
				if r, err := event.Resource(); err == nil {
					if clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster); ok && clusterID != "" {
						onChanged(clusterID)
					}
				}
			}
		}
	}
}

// WatchMachineSetNodes watches MachineSetNode resources and calls onChanged with
// the cluster ID whenever a node is created, updated, or destroyed. This fires
// when Omni assigns or removes a machine from a MachineSet — e.g. during cluster
// creation or pool scaling — enabling the UI to reflect machine topology changes
// in real time without waiting for the next full reconcile cycle.
// Does NOT bootstrap initial state — only fires on actual changes.
// Blocks until ctx is cancelled. Run in a goroutine.
func WatchMachineSetNodes(ctx context.Context, onChanged func(clusterID string)) error {
	ch := make(chan safe.WrappedStateEvent[*omniapi.MachineSetNode], 64)
	msnMeta := resource.NewMetadata("default", omniapi.MachineSetNodeType, "", resource.VersionUndefined)
	if err := safe.StateWatchKind[*omniapi.MachineSetNode](ctx, omniState, msnMeta, ch); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-ch:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Created, cosistate.Updated, cosistate.Destroyed:
				if r, err := event.Resource(); err == nil {
					if clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster); ok && clusterID != "" {
						onChanged(clusterID)
					}
				}
			}
		}
	}
}

// WatchMachineClasses watches MachineClass resources and maintains an in-memory
// cache of id -> YAML content. onUpdate is called after bootstrap and on every change.
// Blocks until ctx is cancelled. Run in a goroutine.
func WatchMachineClasses(ctx context.Context, onUpdate func(content map[string]string)) error {
	ch := make(chan safe.WrappedStateEvent[*omniapi.MachineClass], 64)
	if err := safe.StateWatchKind[*omniapi.MachineClass](ctx, omniState, omniapi.NewMachineClass("").Metadata(), ch,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	cache := make(map[string]string)

	snapshot := func() map[string]string {
		out := make(map[string]string, len(cache))
		for k, v := range cache {
			out[k] = v
		}
		return out
	}

	// Suppress callbacks until the initial contents have all been delivered.
	//
	// With WithBootstrapContents(true) every pre-existing MachineClass arrives as
	// its own Created event, so emitting per event would hand the caller a series
	// of progressively larger partial snapshots. Callers diff consecutive
	// snapshots to detect real changes, and every one of those partial deliveries
	// looks like a change — producing a burst of spurious reactive applies on
	// startup and on every watch reconnect. Emit once on Bootstrapped instead,
	// then on genuine post-bootstrap changes. This mirrors how WatchClusters gates
	// notify() on its own bootstrap flags.
	bootstrapped := false

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-ch:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Bootstrapped:
				bootstrapped = true
				onUpdate(snapshot())
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				y, err := marshalResourceYAML(r)
				if err != nil {
					continue
				}
				cache[r.Metadata().ID()] = y
				if bootstrapped {
					onUpdate(snapshot())
				}
			case cosistate.Destroyed:
				r, err := event.Resource()
				if err == nil {
					delete(cache, r.Metadata().ID())
					if bootstrapped {
						onUpdate(snapshot())
					}
				}
			}
		}
	}
}

// WatchClusters watches ClusterStatus, ControlPlaneStatus, Cluster,
// MachineSetStatus and EtcdBackupOverallStatus resources in real time. It calls onUpdate with the full current snapshot whenever anything
// changes. onClusterChange (may be nil) is called on every Cluster Updated event
// so callers can detect config changes without a separate watch.
// Blocks until ctx is cancelled — run in a goroutine.
// Returns an error only if the initial watch setup fails.
func WatchClusters(
	ctx context.Context,
	onUpdate func(statuses map[string]ClusterStatus, allIDs []string, tearingDown map[string]bool),
	onClusterChange func(clusterID string),
) error {
	statusCh := make(chan safe.WrappedStateEvent[*omniapi.ClusterStatus], 64)
	if err := safe.StateWatchKind[*omniapi.ClusterStatus](ctx, omniState, omniapi.NewClusterStatus("").Metadata(), statusCh,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	clusterCh := make(chan safe.WrappedStateEvent[*omniapi.Cluster], 64)
	if err := safe.StateWatchKind[*omniapi.Cluster](ctx, omniState, omniapi.NewCluster("").Metadata(), clusterCh,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	cpCh := make(chan safe.WrappedStateEvent[*omniapi.ControlPlaneStatus], 64)
	if err := safe.StateWatchKind[*omniapi.ControlPlaneStatus](ctx, omniState, omniapi.NewControlPlaneStatus("").Metadata(), cpCh,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	msStatusCh := make(chan safe.WrappedStateEvent[*omniapi.MachineSetStatus], 64)
	if err := safe.StateWatchKind[*omniapi.MachineSetStatus](ctx, omniState, omniapi.NewMachineSetStatus("").Metadata(), msStatusCh,
		cosistate.WithBootstrapContents(true)); err != nil {
		return err
	}

	// Etcd backup status is a single resource for all clusters. It is only
	// extra information: when it cannot be watched, the cluster statuses are
	// still delivered, without backup details (a nil channel never fires).
	backupCh := make(chan safe.WrappedStateEvent[*omniapi.EtcdBackupOverallStatus], 4)
	if err := safe.StateWatchKind[*omniapi.EtcdBackupOverallStatus](ctx, omniState, omniapi.NewEtcdBackupOverallStatus().Metadata(), backupCh,
		cosistate.WithBootstrapContents(true)); err != nil {
		if status.Code(err) != codes.PermissionDenied {
			return err
		}
		backupCh = nil
	}
	var backupEnabled bool
	var lastBackup time.Time

	statusCache := make(map[string]ClusterStatus)
	clusterPhases := make(map[string]resource.Phase)
	clusterLabels := make(map[string]map[string]string)
	// msPhasesByCluster: clusterID -> msID -> MachineSetPhase
	// Used to derive the cluster-level operational phase from individual MachineSet phases.
	msPhasesByCluster := make(map[string]map[string]omnispec.MachineSetPhase)
	statusReady := false
	clusterReady := false

	// derivedClusterPhase returns the operational phase string for a cluster.
	// When the cluster itself is tearing down, MachineSetPhase_Destroying is the
	// expected state and maps to "destroying". When the cluster is alive,
	// MachineSetPhase_Destroying means a worker group is being removed (scale-to-zero)
	// and is treated as "scaling-down" to avoid confusing the user.
	derivedClusterPhase := func(clusterID string, clusterTearingDown bool) string {
		phases, ok := msPhasesByCluster[clusterID]
		if !ok || len(phases) == 0 {
			return "running"
		}
		best := omnispec.MachineSetPhase_Running
		for _, p := range phases {
			switch {
			case p == omnispec.MachineSetPhase_Destroying:
				if clusterTearingDown {
					return "destroying"
				}
				// Worker group being removed — treat as scaling-down.
				if best != omnispec.MachineSetPhase_ScalingDown {
					best = omnispec.MachineSetPhase_ScalingDown
				}
			case p == omnispec.MachineSetPhase_ScalingDown && best != omnispec.MachineSetPhase_ScalingDown:
				best = p
			case p == omnispec.MachineSetPhase_ScalingUp && best != omnispec.MachineSetPhase_ScalingDown:
				best = p
			case p == omnispec.MachineSetPhase_Reconfiguring && best == omnispec.MachineSetPhase_Running:
				best = p
			}
		}
		switch best {
		case omnispec.MachineSetPhase_ScalingDown:
			return "scaling-down"
		case omnispec.MachineSetPhase_ScalingUp:
			return "scaling-up"
		case omnispec.MachineSetPhase_Reconfiguring:
			return "reconfiguring"
		default:
			return "running"
		}
	}

	notify := func() {
		if !statusReady || !clusterReady {
			return
		}
		allIDs := make([]string, 0, len(clusterPhases))
		td := make(map[string]bool)
		for id, phase := range clusterPhases {
			allIDs = append(allIDs, id)
			if phase == resource.PhaseTearingDown {
				td[id] = true
			}
		}
		statuses := make(map[string]ClusterStatus, len(statusCache))
		for k, v := range statusCache {
			v.Phase = derivedClusterPhase(k, td[k])
			v.Labels = clusterLabels[k]
			v.BackupEnabled = backupEnabled
			v.LastBackupTime = lastBackup
			statuses[k] = v
		}
		onUpdate(statuses, allIDs, td)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-statusCh:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Bootstrapped:
				statusReady = true
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				spec := r.TypedSpec().Value
				// Preserve existing ControlPlane fields when updating ClusterStatus.
				existing := statusCache[r.Metadata().ID()]
				cs := ClusterStatus{
					Ready:              spec.GetReady(),
					KubernetesAPIReady: spec.GetKubernetesAPIReady(),
					ControlPlaneReady:  spec.GetControlplaneReady(),
					EtcdStatus:         existing.EtcdStatus,
					WireGuardStatus:    existing.WireGuardStatus,
					Phase:              clusterPhaseString(spec.GetPhase()),
				}
				if cs.EtcdStatus == "" {
					cs.EtcdStatus = "unknown"
				}
				if cs.WireGuardStatus == "" {
					cs.WireGuardStatus = "unknown"
				}
				if m := spec.GetMachines(); m != nil {
					cs.MachinesHealthy = int(m.GetHealthy())
					cs.MachinesTotal = int(m.GetTotal())
				}
				statusCache[r.Metadata().ID()] = cs
			case cosistate.Destroyed:
				r, err := event.Resource()
				if err == nil {
					delete(statusCache, r.Metadata().ID())
				}
			}
			notify()
		case event := <-cpCh:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster)
				if !ok || clusterID == "" {
					continue
				}
				cs := statusCache[clusterID]
				for _, cond := range r.TypedSpec().Value.GetConditions() {
					ready := cond.GetStatus() == omnispec.ControlPlaneStatusSpec_Condition_Ready
					switch cond.GetType() {
					case omnispec.ConditionType_Etcd:
						if ready {
							cs.EtcdStatus = "ok"
						} else {
							cs.EtcdStatus = "not-ready"
						}
					case omnispec.ConditionType_WireguardConnection:
						if ready {
							cs.WireGuardStatus = "ok"
						} else {
							cs.WireGuardStatus = "not-ready"
						}
					}
				}
				statusCache[clusterID] = cs
			case cosistate.Destroyed:
				r, err := event.Resource()
				if err == nil {
					clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster)
					if ok && clusterID != "" {
						cs := statusCache[clusterID]
						cs.EtcdStatus = "unknown"
						cs.WireGuardStatus = "unknown"
						statusCache[clusterID] = cs
					}
				}
			}
			notify()
		case event := <-clusterCh:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Bootstrapped:
				clusterReady = true
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				id := r.Metadata().ID()
				clusterPhases[id] = r.Metadata().Phase()
				clusterLabels[id] = UserLabels(r.Metadata().Labels().Raw())
				if onClusterChange != nil {
					onClusterChange(id)
				}
			case cosistate.Destroyed:
				r, err := event.Resource()
				if err == nil {
					id := r.Metadata().ID()
					delete(clusterPhases, id)
					delete(clusterLabels, id)
					delete(msPhasesByCluster, id)
					if onClusterChange != nil {
						onClusterChange(id)
					}
				}
			}
			notify()
		case event := <-msStatusCh:
			// The stream broke (e.g. the connection to Omni was lost): return so
			// the caller reconnects. Without this the watch hangs silently.
			if event.Type() == cosistate.Errored {
				return event.Error()
			}
			switch event.Type() {
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster)
				if !ok || clusterID == "" {
					continue
				}
				if msPhasesByCluster[clusterID] == nil {
					msPhasesByCluster[clusterID] = make(map[string]omnispec.MachineSetPhase)
				}
				msPhasesByCluster[clusterID][r.Metadata().ID()] = r.TypedSpec().Value.GetPhase()
			case cosistate.Destroyed:
				r, err := event.Resource()
				if err == nil {
					clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster)
					if ok && clusterID != "" {
						delete(msPhasesByCluster[clusterID], r.Metadata().ID())
					}
				}
			}
			notify()
		case event := <-backupCh:
			switch event.Type() {
			case cosistate.Created, cosistate.Updated:
				r, err := event.Resource()
				if err != nil {
					continue
				}
				backupEnabled, lastBackup = backupInfo(r)
			case cosistate.Destroyed:
				backupEnabled, lastBackup = false, time.Time{}
			case cosistate.Errored:
				if status.Code(event.Error()) != codes.PermissionDenied {
					return event.Error()
				}
				backupCh = nil
				continue
			default:
				continue
			}
			notify()
		}
	}
}

// backupInfo returns whether etcd backups are enabled and when the last one
// was taken (zero when unknown or disabled).
func backupInfo(r *omniapi.EtcdBackupOverallStatus) (enabled bool, last time.Time) {
	spec := r.TypedSpec().Value
	enabled = spec.GetConfigurationName() != "disabled"
	if enabled {
		if lbs := spec.GetLastBackupStatus(); lbs != nil {
			if t := lbs.GetLastBackupTime(); t != nil {
				last = t.AsTime()
			}
		}
	}
	return enabled, last
}

// ClusterStatus holds relevant status fields from the Omni ClusterStatus resource.
type ClusterStatus struct {
	Ready              bool
	KubernetesAPIReady bool
	ControlPlaneReady  bool
	MachinesHealthy    int
	MachinesTotal      int
	EtcdStatus         string // "ok", "not-ready", "unknown"
	WireGuardStatus    string // "ok", "not-ready", "unknown"
	LastBackupTime     time.Time
	BackupEnabled      bool
	Phase              string // "running", "scaling-up", "scaling-down", "destroying", "unknown"
	// Labels are the user labels on the Cluster resource (see UserLabels).
	Labels map[string]string
}

// systemLabelPrefix marks labels Omni manages itself; they are hidden in the UI.
const systemLabelPrefix = "omni.sidero.dev/"

// UserLabels returns the labels set by users (e.g. via the cluster
// template's `labels:`), dropping Omni's own omni.sidero.dev/* labels.
// Returns nil when there are none.
func UserLabels(all map[string]string) map[string]string {
	var out map[string]string
	for k, v := range all {
		if strings.HasPrefix(k, systemLabelPrefix) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}
	return out
}

// clusterPhaseString converts an Omni ClusterStatusSpec_Phase to a short string.
func clusterPhaseString(p omnispec.ClusterStatusSpec_Phase) string {
	switch p {
	case omnispec.ClusterStatusSpec_SCALING_UP:
		return "scaling-up"
	case omnispec.ClusterStatusSpec_SCALING_DOWN:
		return "scaling-down"
	case omnispec.ClusterStatusSpec_DESTROYING:
		return "destroying"
	case omnispec.ClusterStatusSpec_RUNNING:
		return "running"
	default:
		return "unknown"
	}
}

// GetAllClusterReadyStatuses fetches ready-status fields for every cluster.
// Returns a map of cluster ID -> ClusterStatus.
func GetAllClusterReadyStatuses() (map[string]ClusterStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// --- ClusterStatus: ready + machine counts ---
	list, err := safe.StateListAll[*omniapi.ClusterStatus](ctx, omniState)
	if err != nil {
		return nil, err
	}
	result := make(map[string]ClusterStatus)
	list.ForEach(func(r *omniapi.ClusterStatus) {
		spec := r.TypedSpec().Value
		cs := ClusterStatus{
			Ready:              spec.GetReady(),
			KubernetesAPIReady: spec.GetKubernetesAPIReady(),
			ControlPlaneReady:  spec.GetControlplaneReady(),
			EtcdStatus:         "unknown",
			WireGuardStatus:    "unknown",
			Phase:              clusterPhaseString(spec.GetPhase()),
		}
		if m := spec.GetMachines(); m != nil {
			cs.MachinesHealthy = int(m.GetHealthy())
			cs.MachinesTotal = int(m.GetTotal())
		}
		result[r.Metadata().ID()] = cs
	})

	// --- Cluster: user labels ---
	if clusters, err := safe.StateListAll[*omniapi.Cluster](ctx, omniState); err == nil {
		clusters.ForEach(func(r *omniapi.Cluster) {
			if cs, ok := result[r.Metadata().ID()]; ok {
				cs.Labels = UserLabels(r.Metadata().Labels().Raw())
				result[r.Metadata().ID()] = cs
			}
		})
	}

	// --- ControlPlaneStatus: etcd + wireguard conditions ---
	cpList, err := safe.StateListAll[*omniapi.ControlPlaneStatus](ctx, omniState)
	if err == nil {
		cpList.ForEach(func(r *omniapi.ControlPlaneStatus) {
			clusterID, ok := r.Metadata().Labels().Get(omniapi.LabelCluster)
			if !ok || clusterID == "" {
				return
			}
			cs, ok := result[clusterID]
			if !ok {
				return
			}
			for _, cond := range r.TypedSpec().Value.GetConditions() {
				ready := cond.GetStatus() == omnispec.ControlPlaneStatusSpec_Condition_Ready
				switch cond.GetType() {
				case omnispec.ConditionType_Etcd:
					if ready {
						cs.EtcdStatus = "ok"
					} else {
						cs.EtcdStatus = "not-ready"
					}
				case omnispec.ConditionType_WireguardConnection:
					if ready {
						cs.WireGuardStatus = "ok"
					} else {
						cs.WireGuardStatus = "not-ready"
					}
				}
			}
			result[clusterID] = cs
		})
	}

	// --- EtcdBackupOverallStatus: global last backup time ---
	backupStatus, err := safe.StateGet[*omniapi.EtcdBackupOverallStatus](ctx, omniState,
		omniapi.NewEtcdBackupOverallStatus().Metadata())
	if err == nil {
		backupEnabled, lastBackup := backupInfo(backupStatus)
		for id, cs := range result {
			cs.BackupEnabled = backupEnabled
			cs.LastBackupTime = lastBackup
			result[id] = cs
		}
	}

	return result, nil
}

// clusterDeleteTimeout bounds DeleteCluster. The delete tears the cluster
// down in phases and destroys each resource once Omni has released it, which
// takes several minutes for a cluster with machines.
const clusterDeleteTimeout = 15 * time.Minute

// DeleteCluster deletes a cluster from Omni and waits until it is gone.
func DeleteCluster(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), clusterDeleteTimeout)
	defer cancel()
	return operations.DeleteCluster(ctx, id, io.Discard, omniState,
		operations.SyncOptions{})
}

// IsNotFound reports whether err means the requested resource does not exist
// in Omni.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	if cosistate.IsNotFoundError(err) {
		return true
	}
	st, ok := status.FromError(err)
	return ok && st.Code() == codes.NotFound
}

// ExportCluster exports a cluster configuration as cluster template YAML.
func ExportCluster(id string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var buf strings.Builder
	_, err := operations.ExportTemplate(ctx, omniState, id, false, &buf)
	if err != nil {
		return "", err
	}
	return buf.String(), nil
}

// GetLiveCluster returns the live cluster state (same as ExportCluster).
func GetLiveCluster(id string) (string, error) {
	return ExportCluster(id)
}

// GetAllLiveClusters fetches all cluster templates in parallel.
// Returns a map of cluster name -> YAML content.
func GetAllLiveClusters() (map[string]string, error) {
	ids, err := GetClusterIDs()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return make(map[string]string), nil
	}

	type result struct {
		id      string
		content string
	}
	resultChan := make(chan result, len(ids))
	for _, id := range ids {
		go func(clusterID string) {
			content, _ := ExportCluster(clusterID)
			resultChan <- result{id: clusterID, content: content}
		}(id)
	}
	resultMap := make(map[string]string)
	for range ids {
		r := <-resultChan
		if r.content != "" {
			resultMap[r.id] = r.content
		}
	}
	return resultMap, nil
}

// GetMachineClassCreatedAt returns the creation timestamp from the MachineClass resource metadata.
func GetMachineClassCreatedAt(id string) time.Time {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mc, err := safe.StateGet[*omniapi.MachineClass](ctx, omniState, omniapi.NewMachineClass(id).Metadata())
	if err != nil {
		return time.Time{}
	}
	return mc.Metadata().Created()
}

// GetClusterCreatedAt returns the creation timestamp from the Cluster resource metadata.
func GetClusterCreatedAt(id string) time.Time {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cluster, err := safe.StateGet[*omniapi.Cluster](ctx, omniState, omniapi.NewCluster(id).Metadata())
	if err != nil {
		return time.Time{}
	}
	return cluster.Metadata().Created()
}

// IsClusterTearingDown returns true if the cluster resource in Omni is currently
// in the tearingdown phase (i.e. a delete is in progress on Omni's side).
// Returns false if the cluster no longer exists or an error occurs.
func IsClusterTearingDown(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cluster, err := safe.StateGet[*omniapi.Cluster](ctx, omniState, omniapi.NewCluster(id).Metadata())
	if err != nil {
		// Cluster not found or other error — treat as already gone, not still deleting.
		return false
	}
	return cluster.Metadata().Phase() == resource.PhaseTearingDown
}

// IsClusterTemplateManaged checks if a cluster has the managed-by-cluster-templates annotation.
func IsClusterTemplateManaged(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cluster, err := safe.StateGet[*omniapi.Cluster](ctx, omniState, omniapi.NewCluster(id).Metadata())
	if err != nil {
		return false
	}
	_, ok := cluster.Metadata().Annotations().Get(omniapi.ResourceManagedByClusterTemplates)
	return ok
}

// ManifestStatus holds the status of a single Kubernetes manifest resource.
type ManifestStatus struct {
	Phase     string `json:"phase"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Group     string `json:"group"`
}

// ManifestGroupStatus holds the status of a KubernetesManifestGroup.
type ManifestGroupStatus struct {
	Phase     string                    `json:"phase"`
	Mode      string                    `json:"mode"`
	Manifests map[string]ManifestStatus `json:"manifests"`
}

// ClusterManifestStatus holds the full manifest sync status for a cluster.
type ClusterManifestStatus struct {
	Groups    map[string]ManifestGroupStatus `json:"groups"`
	OutOfSync int32                          `json:"outOfSync"`
	Total     int32                          `json:"total"`
	LastError string                         `json:"lastError"`
}

// GetClusterManifestStatus fetches the KubernetesManifestGroup sync status for a cluster.
func GetClusterManifestStatus(clusterID string) (*ClusterManifestStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := safe.StateGet[*omniapi.ClusterKubernetesManifestsStatus](ctx, omniState,
		omniapi.NewClusterKubernetesManifestsStatus(clusterID).Metadata())
	if err != nil {
		if cosistate.IsNotFoundError(err) {
			return nil, nil
		}
		return nil, err
	}
	spec := res.TypedSpec().Value
	out := &ClusterManifestStatus{
		Groups:    make(map[string]ManifestGroupStatus, len(spec.GetGroups())),
		OutOfSync: spec.GetOutOfSync(),
		Total:     spec.GetTotal(),
		LastError: spec.GetLastError(),
	}
	for name, g := range spec.GetGroups() {
		manifests := make(map[string]ManifestStatus, len(g.GetManifests()))
		for mKey, m := range g.GetManifests() {
			manifests[mKey] = ManifestStatus{
				Phase:     manifestPhaseString(int32(m.GetPhase())),
				Kind:      m.GetKind(),
				Name:      m.GetName(),
				Namespace: m.GetNamespace(),
				Group:     m.GetGroup(),
			}
		}
		out.Groups[name] = ManifestGroupStatus{
			Phase:     groupPhaseString(int32(g.GetPhase())),
			Mode:      manifestModeString(int32(g.GetMode())),
			Manifests: manifests,
		}
	}
	return out, nil
}

func groupPhaseString(p int32) string {
	switch p {
	case 1:
		return "pending"
	case 2:
		return "progressing"
	case 3:
		return "applied"
	case 4:
		return "deleting"
	default:
		return "unknown"
	}
}

func manifestPhaseString(p int32) string {
	switch p {
	case 1:
		return "pending"
	case 2:
		return "applied"
	case 3:
		return "deleting"
	default:
		return "unknown"
	}
}

func manifestModeString(m int32) string {
	switch m {
	case 1:
		return "full"
	case 2:
		return "one-time"
	default:
		return "unknown"
	}
}

// ============================================================
// Cluster Template Parsing
// ============================================================

// WorkerGroup holds information about a single Workers pool from a cluster template.
type WorkerGroup struct {
	Name         string
	Count        int
	MachineClass string
	Machines     []string
	Extensions   []string
}

// ClusterTemplateInfo holds parsed information from an exported cluster template.
type ClusterTemplateInfo struct {
	TalosVersion             string
	KubernetesVersion        string
	ControlPlaneName         string
	ControlPlaneCount        int
	ControlPlaneMachineClass string
	ControlPlaneMachines     []string
	ControlPlaneExtensions   []string
	WorkerGroups             []WorkerGroup
	// Extensions defined at the cluster level (kind: Cluster => systemExtensions)
	ClusterExtensions []string
	// Extensions defined per individual machine (kind: Machine => systemExtensions, keyed by machine name/UUID)
	MachineExtensions map[string][]string
}

// ParseClusterTemplate parses a cluster template YAML and extracts version and
// node group information. It supports two formats:
//   - The legacy `kind: ControlPlane / Workers` template format
//   - The Omni resource format (`type: MachineSets.omni.sidero.dev`) produced
//     by `omnictl cluster template render`
func ParseClusterTemplate(yamlContent string) ClusterTemplateInfo {
	// Detect format: resource format uses "type: MachineSets.omni.sidero.dev"
	for _, line := range strings.Split(yamlContent, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "type: MachineSets.omni.sidero.dev") ||
			strings.HasPrefix(t, "type: Clusters.omni.sidero.dev") ||
			strings.HasPrefix(t, "type: ExtensionsConfigurations.omni.sidero.dev") {
			return parseResourceFormat(yamlContent)
		}
	}
	return parseLegacyFormat(yamlContent)
}

// parseLegacyFormat handles the `kind: Cluster / ControlPlane / Workers` template format.
func parseLegacyFormat(yamlContent string) ClusterTemplateInfo {
	var info ClusterTemplateInfo

	// Scan full content for version fields.
	var inTalos, inKubernetes bool
	for _, line := range strings.Split(yamlContent, "\n") {
		trimmed := strings.TrimSpace(line)
		if info.TalosVersion == "" && strings.HasPrefix(trimmed, "talosVersion:") {
			info.TalosVersion = strings.TrimSpace(strings.TrimPrefix(trimmed, "talosVersion:"))
		}
		if info.KubernetesVersion == "" && strings.HasPrefix(trimmed, "kubernetesVersion:") {
			info.KubernetesVersion = strings.TrimSpace(strings.TrimPrefix(trimmed, "kubernetesVersion:"))
		}
		if trimmed == "talos:" {
			inTalos = true
			inKubernetes = false
			continue
		}
		if trimmed == "kubernetes:" {
			inKubernetes = true
			inTalos = false
			continue
		}
		if strings.HasPrefix(trimmed, "version:") {
			v := strings.TrimSpace(strings.TrimPrefix(trimmed, "version:"))
			if inTalos && info.TalosVersion == "" {
				info.TalosVersion = v
			}
			if inKubernetes && info.KubernetesVersion == "" {
				info.KubernetesVersion = v
			}
			inTalos = false
			inKubernetes = false
			continue
		}
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			inTalos = false
			inKubernetes = false
		}
	}

	machineExtensions := make(map[string][]string)

	for _, doc := range strings.Split(yamlContent, "\n---") {
		doc = strings.TrimSpace(doc)
		if doc == "" {
			continue
		}

		var kind, docName string
		var inMachines, inMachineClass, inSystemExtensions bool
		var machineClassSize int
		var machineClassName string
		var machines, systemExtensions []string

		for _, line := range strings.Split(doc, "\n") {
			trimmed := strings.TrimSpace(line)
			// Only treat `kind:` and `name:` as document-level declarations when they
			// are at the root level (no leading whitespace). Indented `kind:` fields
			// inside inline patches (e.g. `kind: UserVolumeConfig`) must not overwrite
			// the document kind — doing so drops the entire worker group from parsing.
			if len(line) > 0 && line[0] != ' ' && line[0] != '\t' && strings.HasPrefix(trimmed, "kind:") {
				kind = strings.TrimSpace(strings.TrimPrefix(trimmed, "kind:"))
				inMachines, inMachineClass, inSystemExtensions = false, false, false
				continue
			}
			if len(line) > 0 && line[0] != ' ' && line[0] != '\t' && strings.HasPrefix(trimmed, "name:") {
				docName = strings.TrimSpace(strings.TrimPrefix(trimmed, "name:"))
				continue
			}
			switch kind {
			case "ControlPlane", "Workers":
				// A new unindented key resets all section flags.
				if len(line) > 0 && line[0] != ' ' && line[0] != '\t' && !strings.HasPrefix(trimmed, "- ") {
					inMachines, inMachineClass, inSystemExtensions = false, false, false
				}
				if strings.HasPrefix(trimmed, "machines:") {
					inMachines = true
					inMachineClass, inSystemExtensions = false, false
				} else if strings.HasPrefix(trimmed, "machineClass:") {
					inMachineClass = true
					inMachines, inSystemExtensions = false, false
				} else if strings.HasPrefix(trimmed, "systemExtensions:") {
					inSystemExtensions = true
					inMachines, inMachineClass = false, false
				} else if inMachines && strings.HasPrefix(trimmed, "- ") {
					machines = append(machines, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
				} else if inSystemExtensions && strings.HasPrefix(trimmed, "- ") {
					systemExtensions = append(systemExtensions, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
				} else if inMachineClass && strings.HasPrefix(trimmed, "name:") {
					machineClassName = strings.TrimSpace(strings.TrimPrefix(trimmed, "name:"))
				} else if strings.HasPrefix(trimmed, "size:") {
					parts := strings.Fields(trimmed)
					if len(parts) >= 2 {
						machineClassSize, _ = strconv.Atoi(parts[1])
					}
				}
			case "Cluster", "Machine":
				if len(line) > 0 && line[0] != ' ' && line[0] != '\t' && !strings.HasPrefix(trimmed, "- ") {
					if strings.HasPrefix(trimmed, "systemExtensions:") {
						inSystemExtensions = true
					} else {
						inSystemExtensions = false
					}
				} else if inSystemExtensions && strings.HasPrefix(trimmed, "- ") {
					systemExtensions = append(systemExtensions, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
				}
			case "Patch":
				// Config patches are not rendered in the topology graph — skip.
			}
		}

		switch kind {
		case "ControlPlane":
			if info.ControlPlaneName == "" {
				info.ControlPlaneName = "control-planes"
			}
			if machineClassName != "" {
				info.ControlPlaneMachineClass = machineClassName
				info.ControlPlaneCount = machineClassSize
			} else {
				info.ControlPlaneMachines = machines
				info.ControlPlaneCount = len(machines)
			}
			info.ControlPlaneExtensions = systemExtensions
		case "Workers":
			wg := WorkerGroup{Name: docName}
			if machineClassName != "" {
				wg.MachineClass = machineClassName
				wg.Count = machineClassSize
			} else {
				wg.Machines = machines
				wg.Count = len(machines)
			}
			wg.Extensions = systemExtensions
			info.WorkerGroups = append(info.WorkerGroups, wg)
		case "Cluster":
			if len(systemExtensions) > 0 {
				info.ClusterExtensions = append(info.ClusterExtensions, systemExtensions...)
			}
		case "Machine":
			if docName != "" && len(systemExtensions) > 0 {
				machineExtensions[docName] = append(machineExtensions[docName], systemExtensions...)
			}
		}
	}

	if len(machineExtensions) > 0 {
		info.MachineExtensions = machineExtensions
	}

	return info
}

// parseResourceFormat handles the Omni resource format produced by
// `omnictl cluster template render`, which uses typed documents with
// metadata labels to express roles and relationships.
func parseResourceFormat(yamlContent string) ClusterTemplateInfo {
	var info ClusterTemplateInfo

	type msEntry struct {
		id           string
		clusterID    string
		isCP         bool
		isWorker     bool
		machineClass string
		count        int
	}
	type extEntry struct {
		machineSetID string
		extensions   []string
	}
	type machExtEntry struct {
		machineID  string
		extensions []string
	}

	var msEntries []msEntry
	var extEntries []extEntry
	var machExtEntries []machExtEntry

	for _, doc := range strings.Split(yamlContent, "\n---") {
		doc = strings.TrimSpace(doc)
		if doc == "" {
			continue
		}

		var docType, docID, clusterID, machineSetID, clusterMachineID string
		var isCP, isWorker bool
		var machineClass string
		var machineCount int
		var extensions []string
		var section, subSection string

		for _, line := range strings.Split(doc, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			indent := len(line) - len(strings.TrimLeft(line, " \t"))
			trimmed := strings.TrimSpace(line)

			if indent == 0 {
				switch trimmed {
				case "metadata:":
					section = "metadata"
				case "spec:":
					section = "spec"
				default:
					section = ""
				}
				subSection = ""
				continue
			}

			if indent == 2 {
				switch section {
				case "metadata":
					switch {
					case trimmed == "labels:":
						subSection = "labels"
					case strings.HasPrefix(trimmed, "type:"):
						docType = strings.TrimSpace(strings.TrimPrefix(trimmed, "type:"))
						subSection = ""
					case strings.HasPrefix(trimmed, "id:"):
						docID = strings.TrimSpace(strings.TrimPrefix(trimmed, "id:"))
						subSection = ""
					default:
						subSection = ""
					}
				case "spec":
					switch {
					case strings.HasPrefix(trimmed, "machineallocation:"):
						subSection = "machineallocation"
					case strings.HasPrefix(trimmed, "extensions:"):
						subSection = "extensions"
					case strings.HasPrefix(strings.ToLower(trimmed), "talosversion:"):
						if info.TalosVersion == "" {
							info.TalosVersion = strings.TrimSpace(trimmed[strings.Index(trimmed, ":")+1:])
						}
						subSection = ""
					case strings.HasPrefix(strings.ToLower(trimmed), "kubernetesversion:"):
						if info.KubernetesVersion == "" {
							info.KubernetesVersion = strings.TrimSpace(trimmed[strings.Index(trimmed, ":")+1:])
						}
						subSection = ""
					default:
						subSection = ""
					}
				}
				continue
			}

			if indent == 4 {
				switch subSection {
				case "labels":
					switch {
					case strings.HasPrefix(trimmed, "omni.sidero.dev/cluster:"):
						clusterID = strings.TrimSpace(strings.TrimPrefix(trimmed, "omni.sidero.dev/cluster:"))
					case strings.HasPrefix(trimmed, "omni.sidero.dev/role-controlplane"):
						isCP = true
					case strings.HasPrefix(trimmed, "omni.sidero.dev/role-worker"):
						isWorker = true
					case strings.HasPrefix(trimmed, "omni.sidero.dev/machine-set:"):
						machineSetID = strings.TrimSpace(strings.TrimPrefix(trimmed, "omni.sidero.dev/machine-set:"))
					case strings.HasPrefix(trimmed, "omni.sidero.dev/cluster-machine:"):
						clusterMachineID = strings.TrimSpace(strings.TrimPrefix(trimmed, "omni.sidero.dev/cluster-machine:"))
					}
				case "machineallocation":
					switch {
					case strings.HasPrefix(trimmed, "name:"):
						machineClass = strings.TrimSpace(strings.TrimPrefix(trimmed, "name:"))
					case strings.HasPrefix(trimmed, "machinecount:"):
						parts := strings.Fields(trimmed)
						if len(parts) >= 2 {
							machineCount, _ = strconv.Atoi(parts[1])
						}
					}
				case "extensions":
					if strings.HasPrefix(trimmed, "- ") {
						extensions = append(extensions, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
					}
				}
			}
		}

		switch {
		case strings.Contains(docType, "MachineSets"):
			if docID == "" {
				continue
			}
			msEntries = append(msEntries, msEntry{
				id: docID, clusterID: clusterID,
				isCP: isCP, isWorker: isWorker,
				machineClass: machineClass, count: machineCount,
			})
		case strings.Contains(docType, "ExtensionsConfigurations"):
			if machineSetID != "" {
				extEntries = append(extEntries, extEntry{
					machineSetID: machineSetID,
					extensions:   extensions,
				})
			} else if clusterMachineID != "" {
				machExtEntries = append(machExtEntries, machExtEntry{
					machineID:  clusterMachineID,
					extensions: extensions,
				})
			}
		}
	}

	// Build extension lookup by machine-set ID
	extMap := make(map[string][]string)
	for _, e := range extEntries {
		extMap[e.machineSetID] = e.extensions
	}

	for _, ms := range msEntries {
		exts := extMap[ms.id]
		// Strip cluster-id prefix from the display name (e.g. "cluster-6-workers" => "workers")
		displayName := ms.id
		if ms.clusterID != "" && strings.HasPrefix(displayName, ms.clusterID+"-") {
			displayName = displayName[len(ms.clusterID)+1:]
		}
		switch {
		case ms.isCP:
			info.ControlPlaneName = displayName
			info.ControlPlaneCount = ms.count
			info.ControlPlaneMachineClass = ms.machineClass
			info.ControlPlaneExtensions = exts
		case ms.isWorker:
			info.WorkerGroups = append(info.WorkerGroups, WorkerGroup{
				Name:         displayName,
				Count:        ms.count,
				MachineClass: ms.machineClass,
				Extensions:   exts,
			})
		}
	}

	if len(machExtEntries) > 0 {
		info.MachineExtensions = make(map[string][]string)
		for _, e := range machExtEntries {
			info.MachineExtensions[e.machineID] = e.extensions
		}
	}
	return info
}

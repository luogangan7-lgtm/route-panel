//go:build linux && routepanel_kernel

package routernet_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/routernet"
)

// kernelRunner executes every netfilter/policy-routing command through the real
// Exec runner. Module probes (modprobe/lsmod) are answered synthetically because
// the disposable privileged container shares the host kernel modules; xt_TPROXY
// availability is independently proven by the real TPROXY chain in the same job.
type kernelRunner struct{}

func (kernelRunner) Run(ctx context.Context, argv []string) ([]byte, error) {
	switch argv[0] {
	case "modprobe":
		return nil, nil
	case "lsmod":
		return []byte("Module                  Size  Used by\nxt_TPROXY              16384  0\n"), nil
	}
	return routernet.Exec().Run(ctx, argv)
}

func kernelSpec() routernet.Spec {
	return routernet.Spec{
		Iface: "veth-r2", IP: "10.99.0.1", Mask: "16",
		RedirPort: 23467, TProxyPort: 23468, DNSPort: 23463,
	}
}

func kernelConflicts() routernet.Conflicts {
	return routernet.Conflicts{
		Set: true, AiProtection: "0", QoS: "0", Traffic: "0",
		FlowCache: "1", CTF: "1",
	}
}

// TestKernelAdapterLifecycle drives the production adapter (New/Apply/Status/
// Cleanup) against the real kernel. The caller selects the phase and state
// directory through RP_KERNEL_PHASE / RP_KERNEL_DIR; traffic assertions run in
// the lab shell between the apply and cleanup phases.
func TestKernelAdapterLifecycle(t *testing.T) {
	dir := os.Getenv("RP_KERNEL_DIR")
	if dir == "" {
		t.Skip("RP_KERNEL_DIR not set; kernel lab drives this test")
	}
	phase := os.Getenv("RP_KERNEL_PHASE")
	a, err := routernet.New(dir, kernelRunner{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Conflicts = kernelConflicts()
	ctx := context.Background()
	switch phase {
	case "apply":
		if err := a.Apply(ctx, kernelSpec()); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		st, err := a.Status(ctx)
		if err != nil || st.State != routernet.StateApplied || !st.Marker {
			t.Fatalf("Status after Apply: %+v err=%v", st, err)
		}
		fmt.Println("KERNEL_ADAPTER_APPLY=PASS")
	case "applied":
		st, err := a.Status(ctx)
		if err != nil || st.State != routernet.StateApplied || !st.Marker {
			t.Fatalf("Status: %+v err=%v", st, err)
		}
		fmt.Println("KERNEL_ADAPTER_STATUS=PASS")
	case "cleanup":
		if err := a.Cleanup(ctx, routernet.CleanupOption{}); err != nil {
			t.Fatalf("Cleanup: %v", err)
		}
		st, err := a.Status(ctx)
		if err != nil || st.State != routernet.StateAbsent || st.Marker {
			t.Fatalf("Status after Cleanup: %+v err=%v", st, err)
		}
		fmt.Println("KERNEL_ADAPTER_CLEANUP=PASS")
	default:
		t.Fatalf("unknown RP_KERNEL_PHASE %q", phase)
	}
}

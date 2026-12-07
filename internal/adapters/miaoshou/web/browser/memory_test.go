package browser

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestDockerMemoryLimitFollowsAccountAcrossRecreation(t *testing.T) {
	d := &Docker{DataDir: t.TempDir(), Prefix: "test-"}
	running := false
	var updated, created []string
	d.Run = func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "inspect":
			if !running {
				return nil, errors.New("missing")
			}
			return []byte(fmt.Sprintf(`[{"Id":"owned","State":{"Running":true},"HostConfig":{"Memory":3221225472,"MemorySwap":6442450944},"Config":{"Labels":{"order-processor.account":"2","order-processor.data":%q}}}]`, d.DataDir)), nil
		case "ps":
			return nil, nil
		case "stats":
			return []byte("650MiB / 3GiB"), nil
		case "update":
			updated = args
			return nil, nil
		case "run":
			created = args
			return nil, errors.New("stop before waiting for health")
		default:
			t.Fatalf("unexpected Docker command %v", args)
			return nil, nil
		}
	}
	if state, err := d.Memory(t.Context(), "2", 0); err != nil || state.Exists || state.LimitBytes != defaultMemory {
		t.Fatal(state, err)
	}
	running = true
	if state, err := d.Memory(t.Context(), "2", 0); err != nil || !state.Running || state.Usage != "650MiB" {
		t.Fatal(state, err)
	}
	if _, err := d.Memory(t.Context(), "2", 512); err == nil || updated != nil {
		t.Fatal("accepted a limit below current usage", err, updated)
	}
	const limitMiB = 4096
	const limitBytes = "4294967296"
	if state, err := d.Memory(t.Context(), "2", limitMiB); err != nil || state.LimitBytes != limitMiB*mib {
		t.Fatal(state, err)
	}
	if want := []string{"update", "--memory", limitBytes, "--memory-swap", "7516192768", "owned"}; !reflect.DeepEqual(updated, want) {
		t.Fatalf("Docker update = %v, want %v", updated, want)
	}
	running = false
	if state, err := d.Memory(t.Context(), "2", 0); err != nil || state.Exists || state.LimitBytes != limitMiB*mib {
		t.Fatal(state, err)
	}
	_, _ = d.Resolve(t.Context(), "2", true)
	if !strings.Contains(strings.Join(created, " "), "--memory "+limitBytes+" ") {
		t.Fatal("new container did not use saved limit", created)
	}
}

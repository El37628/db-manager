package policy

import (
	"context"
	"errors"
	"net"
	"testing"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	raws, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	out := make([]net.IPAddr, 0, len(raws))
	for _, s := range raws {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out, nil
}

func TestNetworkPolicySSRFAndRebindingDefense(t *testing.T) {
	ctx := context.Background()
	resolver := fakeResolver{
		"allowed.db.internal": {"198.51.100.10"},
		"private.db.internal": {"10.20.30.40"},
		"mixed.db.internal":   {"198.51.100.10", "169.254.169.254"},
		"empty.db.internal":   {},
	}

	pol, err := NewNetworkPolicy(NetworkPolicyOptions{
		AllowedHosts:  []string{"allowed.db.internal", "mixed.db.internal"},
		AllowedCIDRs:  []string{"198.51.100.0/24", "169.254.0.0/16", "fe80::/10", "100.100.100.0/24"},
		AllowedPorts:  []int{3306, 3307},
		AllowLoopback: false,
		Resolver:      resolver,
	})
	if err != nil {
		t.Fatalf("NewNetworkPolicy failed: %v", err)
	}

	// Metadata and link-local addresses must remain blocked even if allowlisted.
	alwaysBlocked := []string{
		"169.254.169.254",
		"fe80::1",
		"fd00:ec2::254",
		"100.100.100.200",
		net.IPv4zero.String(), // unspecified IPv4 target must be rejected
		"224.0.0.1",
		"127.0.0.1",
		"::1",
		"10.0.0.5",
		"192.168.1.10",
		"172.16.0.10",
		"100.64.0.5",
		"private.db.internal",
	}
	for _, host := range alwaysBlocked {
		if _, err := pol.ValidateAndResolve(ctx, host, 3306); !errors.Is(err, ErrNetworkBlocked) {
			t.Fatalf("host %q got err=%v, want ErrNetworkBlocked", host, err)
		}
	}

	// Multi-IP DNS resolution containing a blocked metadata IP fails closed.
	if _, err := pol.ValidateAndResolve(ctx, "mixed.db.internal", 3306); !errors.Is(err, ErrNetworkBlocked) {
		t.Fatalf("mixed multi-IP host got err=%v, want ErrNetworkBlocked", err)
	}

	if _, err := pol.ValidateAndResolve(ctx, "empty.db.internal", 3306); !errors.Is(err, ErrDNSResolutionEmpty) {
		t.Fatalf("empty DNS response got err=%v, want ErrDNSResolutionEmpty", err)
	}

	// Port outside allowlist must fail with ErrPortNotAllowed.
	if _, err := pol.ValidateAndResolve(ctx, "allowed.db.internal", 22); !errors.Is(err, ErrPortNotAllowed) {
		t.Fatalf("port 22 got err=%v, want ErrPortNotAllowed", err)
	}

	// Malformed host or port must fail with ErrInvalidHostOrPort.
	for _, bad := range []string{"", "db/path", "db:3306", "user@db"} {
		if _, err := pol.ValidateAndResolve(ctx, bad, 3306); !errors.Is(err, ErrInvalidHostOrPort) {
			t.Fatalf("malformed host %q got err=%v, want ErrInvalidHostOrPort", bad, err)
		}
	}
	if _, err := pol.ValidateAndResolve(ctx, "allowed.db.internal", 70000); !errors.Is(err, ErrInvalidHostOrPort) {
		t.Fatalf("out-of-range port got err=%v, want ErrInvalidHostOrPort", err)
	}

	// Explicit allowlisted hostname + CIDR resolves to pinned IPs.
	ips, err := pol.ValidateAndResolve(ctx, "allowed.db.internal", 3306)
	if err != nil {
		t.Fatalf("allowed host failed: %v", err)
	}
	if len(ips) != 1 || ips[0].String() != "198.51.100.10" {
		t.Fatalf("unexpected resolved IPs: %v", ips)
	}

	// Loopback explicit opt-in allows 127.0.0.1 while still blocking metadata/unspecified.
	localPol, err := NewNetworkPolicy(NetworkPolicyOptions{
		AllowLoopback: true,
		AllowedPorts:  []int{13306},
		Resolver:      resolver,
	})
	if err != nil {
		t.Fatalf("NewNetworkPolicy loopback failed: %v", err)
	}
	if ips, err := localPol.ValidateAndResolve(ctx, "127.0.0.1", 13306); err != nil || len(ips) != 1 || ips[0].String() != "127.0.0.1" {
		t.Fatalf("loopback opt-in failed: ips=%v err=%v", ips, err)
	}
	if _, err := localPol.ValidateAndResolve(ctx, "169.254.169.254", 13306); !errors.Is(err, ErrNetworkBlocked) {
		t.Fatalf("metadata under loopback opt-in got err=%v, want ErrNetworkBlocked", err)
	}
}

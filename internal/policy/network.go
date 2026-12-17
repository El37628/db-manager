package policy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

var (
	ErrInvalidHostOrPort  = errors.New("invalid database host or port")
	ErrPortNotAllowed     = errors.New("database port is blocked by outbound policy")
	ErrNetworkBlocked     = errors.New("target database address is blocked by outbound network policy")
	ErrDNSResolutionEmpty = errors.New("database hostname resolved to no usable addresses")
)

// IPResolver abstracts hostname resolution for deterministic DNS-rebinding tests.
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type netResolver struct{}

func (netResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

// NetworkPolicy enforces outbound host, port, and resolved IP allowlists against SSRF and DNS rebinding.
type NetworkPolicy struct {
	allowedHosts  map[string]struct{}
	allowedCIDRs  []*net.IPNet
	allowedPorts  map[int]struct{}
	allowLoopback bool
	denyLoopback  bool
	resolver      IPResolver
}

// NetworkPolicyOptions configures outbound database network restrictions.
type NetworkPolicyOptions struct {
	AllowedHosts  []string
	AllowedCIDRs  []string
	AllowedPorts  []int
	AllowLoopback bool
	DenyLoopback  bool
	Resolver      IPResolver
}

var (
	_, metadataV4Net, _ = net.ParseCIDR("169.254.0.0/16")
	_, linkLocalV6, _   = net.ParseCIDR("fe80::/10")
	_, ec2MetadataV6, _ = net.ParseCIDR("fd00:ec2::254/128")
	alibabaMetadataIP   = net.ParseIP("100.100.100.200")
	_, cgnatV4Net, _    = net.ParseCIDR("100.64.0.0/10")
)

// NewNetworkPolicy builds a validated NetworkPolicy.
func NewNetworkPolicy(opts NetworkPolicyOptions) (*NetworkPolicy, error) {
	hosts := make(map[string]struct{}, len(opts.AllowedHosts))
	for _, h := range opts.AllowedHosts {
		clean := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
		if clean != "" {
			hosts[clean] = struct{}{}
		}
	}

	var cidrs []*net.IPNet
	for _, raw := range opts.AllowedCIDRs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if ip := net.ParseIP(trimmed); ip != nil {
			maskBits := 128
			if v4 := ip.To4(); v4 != nil {
				ip = v4
				maskBits = 32
			}
			cidrs = append(cidrs, &net.IPNet{IP: ip, Mask: net.CIDRMask(maskBits, maskBits)})
			continue
		}
		_, ipNet, err := net.ParseCIDR(trimmed)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", trimmed, err)
		}
		cidrs = append(cidrs, ipNet)
	}

	ports := make(map[int]struct{}, len(opts.AllowedPorts))
	for _, p := range opts.AllowedPorts {
		if p >= 1 && p <= 65535 {
			ports[p] = struct{}{}
		}
	}
	if len(ports) == 0 {
		ports[3306] = struct{}{}
		ports[3307] = struct{}{}
	}

	resolver := opts.Resolver
	if resolver == nil {
		resolver = netResolver{}
	}

	return &NetworkPolicy{
		allowedHosts:  hosts,
		allowedCIDRs:  cidrs,
		allowedPorts:  ports,
		allowLoopback: opts.AllowLoopback,
		denyLoopback:  opts.DenyLoopback,
		resolver:      resolver,
	}, nil
}

// ValidateAndResolve verifies host/port policy and returns validated resolved IP addresses to dial directly.
func (p *NetworkPolicy) ValidateAndResolve(ctx context.Context, host string, port int) ([]net.IP, error) {
	cleanHost := strings.TrimSpace(host)
	if cleanHost == "" || len(cleanHost) > 253 || strings.ContainsAny(cleanHost, "/\\@?# \t\r\n") {
		return nil, ErrInvalidHostOrPort
	}
	if port < 1 || port > 65535 {
		return nil, ErrInvalidHostOrPort
	}

	literal := net.ParseIP(cleanHost)
	if literal == nil && strings.Contains(cleanHost, ":") {
		return nil, ErrInvalidHostOrPort
	}

	if _, ok := p.allowedPorts[port]; !ok {
		return nil, ErrPortNotAllowed
	}

	lowerHost := strings.ToLower(strings.TrimSuffix(cleanHost, "."))
	_, hostAllowlisted := p.allowedHosts[lowerHost]

	var candidateIPs []net.IP
	if literal != nil {
		candidateIPs = []net.IP{literal}
	} else {
		resolveCtx := ctx
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			resolveCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
		}
		addrs, err := p.resolver.LookupIPAddr(resolveCtx, cleanHost)
		if err != nil {
			return nil, fmt.Errorf("%w: lookup failed", ErrNetworkBlocked)
		}
		for _, a := range addrs {
			if a.IP != nil {
				candidateIPs = append(candidateIPs, a.IP)
			}
		}
	}

	if len(candidateIPs) == 0 {
		return nil, ErrDNSResolutionEmpty
	}

	validated := make([]net.IP, 0, len(candidateIPs))
	for _, rawIP := range candidateIPs {
		ip := normalizeIP(rawIP)
		if err := p.checkIP(ip, hostAllowlisted); err != nil {
			return nil, err
		}
		validated = append(validated, ip)
	}
	return validated, nil
}

func (p *NetworkPolicy) checkIP(ip net.IP, hostAllowlisted bool) error {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return ErrNetworkBlocked
	}
	// Always block cloud metadata and link-local ranges even when host allowlists exist.
	if metadataV4Net.Contains(ip) || linkLocalV6.Contains(ip) || ec2MetadataV6.Contains(ip) ||
		ip.Equal(alibabaMetadataIP) || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return ErrNetworkBlocked
	}

	cidrAllowlisted := p.matchesCIDR(ip)

	if ip.IsLoopback() {
		if p.denyLoopback {
			return ErrNetworkBlocked
		}
		if !p.allowLoopback && !cidrAllowlisted {
			return ErrNetworkBlocked
		}
		if (len(p.allowedHosts) > 0 || len(p.allowedCIDRs) > 0) && !p.allowLoopback && !hostAllowlisted && !cidrAllowlisted {
			return ErrNetworkBlocked
		}
		return nil
	}

	if len(p.allowedHosts) > 0 || len(p.allowedCIDRs) > 0 {
		if !hostAllowlisted && !cidrAllowlisted {
			return ErrNetworkBlocked
		}
	}

	// Private RFC1918 / ULA / CGNAT ranges require explicit CIDR or host allowlist authorization.
	if ip.IsPrivate() || cgnatV4Net.Contains(ip) {
		if !cidrAllowlisted && !hostAllowlisted {
			return ErrNetworkBlocked
		}
	}

	return nil
}

func (p *NetworkPolicy) matchesCIDR(ip net.IP) bool {
	for _, netBlock := range p.allowedCIDRs {
		if netBlock.Contains(ip) {
			return true
		}
	}
	return false
}

func normalizeIP(ip net.IP) net.IP {
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

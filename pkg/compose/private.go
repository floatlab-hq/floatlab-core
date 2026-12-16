package compose

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/docker/go-connections/nat"
	"github.com/google/uuid"
)

type PrivateNetwork struct {
	AllowFrom []string `json:"allow_from,omitempty"`
}

func (n PrivateNetwork) validate() error {
	seen := map[string]bool{}
	for _, id := range n.AllowFrom {
		u, err := uuid.Parse(id)
		if err != nil || u == uuid.Nil || u.String() != id || seen[id] {
			return fmt.Errorf("compose: x-fl-stack.network.allow_from requires unique canonical stack UUIDs, got %q", id)
		}
		seen[id] = true
	}
	return nil
}

type PrivatePort struct {
	Service  string `json:"service"`
	Protocol string `json:"protocol"`
	Port     uint16 `json:"port"`
	Target   uint16 `json:"target"`
	// A dynamic mapping is resolved from Docker's actual binding at activation.
	Published string `json:"published,omitempty"`
}

// PrivatePorts reads only declarations in Compose, never EXPOSE from an image.
func (spec *LifecycleSpec) PrivatePorts() ([]PrivatePort, error) {
	var ports []PrivatePort
	seen := map[string]PrivatePort{}
	add := func(p PrivatePort) error {
		p.Protocol = strings.ToLower(p.Protocol)
		if p.Protocol == "" {
			p.Protocol = "tcp"
		}
		if p.Target == 0 || (p.Protocol != "tcp" && p.Protocol != "udp" && p.Protocol != "sctp") {
			return fmt.Errorf("compose: invalid private port on %s", p.Service)
		}
		if p.Port != 0 {
			key := fmt.Sprintf("%d/%s", p.Port, p.Protocol)
			if old, ok := seen[key]; ok {
				if old.Service == p.Service && old.Target == p.Target {
					return nil
				}
				return fmt.Errorf("compose: conflicting private port %s on %s and %s", key, old.Service, p.Service)
			}
			seen[key] = p
		}
		if len(ports) >= 4096 {
			return fmt.Errorf("compose: more than 4096 private port declarations")
		}
		ports = append(ports, p)
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Project.Services)) {
		s := spec.Project.Services[name]
		for _, p := range s.Ports {
			if p.Target < 1 || p.Target > 65535 {
				return nil, fmt.Errorf("compose: invalid target on %s", name)
			}
			item := PrivatePort{Service: name, Protocol: p.Protocol, Target: uint16(p.Target), Published: p.Published}
			if p.Published != "" {
				lo, hi, err := nat.ParsePortRange(p.Published)
				if err != nil {
					return nil, err
				}
				if lo == hi {
					item.Port = uint16(lo)
				}
			}
			if err := add(item); err != nil {
				return nil, err
			}
		}
		for _, raw := range s.Expose {
			value, proto, _ := strings.Cut(string(raw), "/")
			lo, hi, err := nat.ParsePortRange(value)
			if err != nil || lo == 0 {
				return nil, fmt.Errorf("compose: invalid expose %q on %s", raw, name)
			}
			for i := int(lo); i <= int(hi); i++ {
				if err := add(PrivatePort{Service: name, Protocol: proto, Port: uint16(i), Target: uint16(i)}); err != nil {
					return nil, err
				}
			}
		}
	}
	return ports, nil
}

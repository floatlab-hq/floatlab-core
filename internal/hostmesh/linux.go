package hostmesh

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	managementDev = "flwg0"
	meshAlias     = "floatlab:hostmesh"
)

type device struct {
	Name  string `json:"ifname"`
	Alias string `json:"ifalias"`
	Info  struct {
		Kind string `json:"info_kind"`
	} `json:"linkinfo"`
	Addresses []struct {
		Local string `json:"local"`
		Scope string `json:"scope"`
		Bits  int    `json:"prefixlen"`
	} `json:"addr_info"`
}

func (d device) owned() bool {
	return d.Alias == meshAlias && ((d.Name == managementDev && d.Info.Kind == "dummy") ||
		(d.Name != managementDev && strings.HasPrefix(d.Name, "flwg") && d.Info.Kind == "wireguard"))
}

type route struct {
	Dst      string          `json:"dst"`
	Dev      string          `json:"dev"`
	Src      string          `json:"prefsrc"`
	Protocol json.RawMessage `json:"protocol"`
	Gateway  string          `json:"gateway"`
}

// Reconcile converges the dedicated host-only devices to a validated plan.
// Callers serialize updates. An empty plan also works without a key file.
func Reconcile(ctx context.Context, plan Plan, keyPath string) error {
	run := func(stdin, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdin = strings.NewReader(stdin)
		// wg diagnostics may echo a malformed private key. Never return stderr.
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), err)
		}
		return out, nil
	}
	return meshCommands(run).apply(plan, keyPath)
}

type meshCommands func(stdin, name string, args ...string) ([]byte, error)

func (run meshCommands) ip(args ...string) error {
	_, err := run("", "ip", args...)
	return err
}

func (run meshCommands) inspect(dst any, args ...string) error {
	out, err := run("", "ip", append([]string{"-j"}, args...)...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, dst)
}

type meshState struct {
	current  map[string]device
	hasRoute map[string]bool
}

func (run meshCommands) apply(plan Plan, keyPath string) error {
	var devices []device
	if err := run.inspect(&devices, "-d", "address", "show"); err != nil {
		return err
	}
	want := make(map[string]Link)
	if plan.Address != "" {
		want[managementDev] = Link{Name: managementDev, Address: plan.Address}
		for _, l := range plan.Links {
			want[l.Name] = l
		}
	}
	// Devices are exclusively owned. Remove retired peers before any
	// additions, even when a subsequent update cannot be applied.
	current := make(map[string]device)
	for _, d := range devices {
		if _, ok := want[d.Name]; ok {
			current[d.Name] = d
		} else if d.owned() {
			if err := run.ip("link", "delete", "dev", d.Name); err != nil {
				return err
			}
		}
	}
	if plan.Address == "" {
		return nil
	}

	state := meshState{current, make(map[string]bool)}
	if err := run.prepare(want, devices, state); err != nil {
		return err
	}
	return run.configure(plan, keyPath, state)
}

func (run meshCommands) prepare(want map[string]Link, devices []device, state meshState) error {
	var routes []route
	if err := run.inspect(&routes, "-6", "route", "show"); err != nil {
		return err
	}

	address := want[managementDev].Address
	destinations := make(map[string]string)
	for name, link := range want {
		destinations[link.Address] = name
	}
	reset := make(map[string]bool)
	for _, d := range devices {
		if !d.owned() {
			if _, ok := want[d.Name]; ok {
				return fmt.Errorf("mesh device %s already in use", d.Name)
			}
			for _, a := range d.Addresses {
				if _, ok := destinations[a.Local]; ok {
					return fmt.Errorf("mesh address %s already in use", a.Local)
				}
			}
			continue
		}
		for _, a := range d.Addresses {
			if a.Scope == "global" && (d.Name != managementDev || a.Local != address || a.Bits != 128) {
				reset[d.Name] = true
			}
		}
	}
	for _, r := range routes {
		dst := strings.TrimSuffix(r.Dst, "/128")
		if d, ok := state.current[r.Dev]; ok && d.Name != managementDev {
			// Workload /80 routes have their own owner and lifecycle.
			if p, err := netip.ParsePrefix(r.Dst); err == nil && p.Bits() == 80 && p.Addr().Is6() && strings.Trim(string(r.Protocol), "\"") == "198" {
				continue
			}
			if dst != want[r.Dev].Address || r.Src != address || r.Gateway != "" || state.hasRoute[r.Dev] {
				reset[r.Dev] = true
			}
			state.hasRoute[r.Dev] = true
		} else if name, ok := destinations[dst]; ok && r.Dev != name && !reset[r.Dev] {
			return fmt.Errorf("mesh route to %s already in use", dst)
		}
	}
	// Release *all* changed bindings first. An insertion can shift every
	// following peer's port. Deleting a device also withdraws its routes.
	for name := range state.current {
		if name != managementDev && !reset[name] {
			port, err := run("", "wg", "show", name, "listen-port")
			if err != nil {
				return err
			}
			reset[name] = strings.TrimSpace(string(port)) != strconv.Itoa(want[name].ListenPort)
		}
		if reset[name] {
			if err := run.ip("link", "delete", "dev", name); err != nil {
				return err
			}
			delete(state.current, name)
			delete(state.hasRoute, name)
		}
	}
	return nil
}

func (run meshCommands) configure(plan Plan, keyPath string, state meshState) error {
	create := func(name, kind string) error {
		if _, ok := state.current[name]; ok {
			return nil
		}
		if err := run.ip("link", "add", "name", name, "type", kind); err != nil {
			return err
		}
		// Linux ignores IFLA_IFALIAS during link creation.
		if err := run.ip("link", "set", "dev", name, "alias", meshAlias); err != nil {
			_ = run.ip("link", "delete", "dev", name)
			return err
		}
		return nil
	}
	if err := create(managementDev, "dummy"); err != nil {
		return err
	}
	if err := run.ip("link", "set", "dev", managementDev, "up"); err != nil {
		return err
	}
	if err := run.ip("-6", "address", "replace", plan.Address+"/128", "dev", managementDev, "nodad"); err != nil {
		return err
	}
	if len(plan.Links) == 0 {
		return nil
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	for _, l := range plan.Links {
		if err := create(l.Name, "wireguard"); err != nil {
			return err
		}
		config := fmt.Sprintf(`[Interface]
PrivateKey = %s
ListenPort = %d

[Peer]
PublicKey = %s
AllowedIPs = %s
Endpoint = %s
PersistentKeepalive = 25
`, strings.TrimSpace(string(key)), l.ListenPort, l.PublicKey, strings.Join(append([]string{l.Address + "/128"}, plan.StackRoutes[l.Address]...), ","), l.Endpoint)
		if _, err := run(config, "wg", "syncconf", l.Name, "/dev/stdin"); err != nil {
			_ = run.ip("link", "set", "dev", l.Name, "down")
			return err
		}
		if err := run.ip("link", "set", "dev", l.Name, "mtu", "1280", "up"); err != nil {
			return err
		}
		if !state.hasRoute[l.Name] {
			// Never replace an unrelated route that raced our snapshot.
			if err := run.ip("-6", "route", "add", l.Address+"/128", "dev", l.Name, "src", plan.Address); err != nil {
				return err
			}
		}
	}
	return nil
}

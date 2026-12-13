package hostmesh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMeshCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("private\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := Plan{Address: "fd00::1", Links: []Link{{Name: "flwgabc", Address: "fd00::2", PublicKey: "public", Endpoint: "192.0.2.1:51820", ListenPort: 51821}}}
	const snapshot = `[{"ifname":"flwg0","ifalias":"floatlab:hostmesh","linkinfo":{"info_kind":"dummy"}},
 {"ifname":"flwgabc","ifalias":"floatlab:hostmesh","linkinfo":{"info_kind":"wireguard"}},
 {"ifname":"flwgforeign","linkinfo":{"info_kind":"wireguard"}}]`
	for _, tc := range []struct {
		name, routes, port           string
		plan                         Plan
		recreate, addRoute, conflict bool
	}{
		{"repeat", `[{"dst":"fd00::2","dev":"flwgabc","prefsrc":"fd00::1"}]`, "51821", plan, false, false, false},
		{"retired", "[]", "", Plan{}, true, false, false},
		{"lost route", "[]", "51821", plan, false, true, false},
		{"port reassigned", "[]", "51822", plan, true, true, false},
		{"wrong source", `[{"dst":"fd00::2","dev":"flwgabc","prefsrc":"fd00::3"}]`, "51821", plan, true, true, false},
		{"foreign route", `[{"dst":"fd00::2","dev":"eth0"}]`, "51821", plan, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands, config string
			run := meshCommands(func(stdin, name string, args ...string) ([]byte, error) {
				cmd := name + " " + strings.Join(args, " ")
				commands += cmd + "\n"
				switch cmd {
				case "ip -j -d address show":
					return []byte(snapshot), nil
				case "ip -j -6 route show":
					return []byte(tc.routes), nil
				case "wg show flwgabc listen-port":
					return []byte(tc.port + "\n"), nil
				case "wg syncconf flwgabc /dev/stdin":
					config = stdin
				}
				return nil, nil
			})
			err := run.apply(tc.plan, path)
			if (err != nil) != tc.conflict || strings.Contains(commands, "flwgforeign") || strings.Contains(commands, "private") ||
				strings.Contains(commands, "ip link delete dev flwgabc") != tc.recreate ||
				strings.Contains(commands, "ip -6 route add fd00::2/128 dev flwgabc src fd00::1") != tc.addRoute ||
				strings.Contains(commands, "ip link delete dev flwg0") != (tc.plan.Address == "") {
				t.Fatalf("unexpected reconciliation (%v)\n%s", err, commands)
			}
			if !tc.conflict && len(tc.plan.Links) > 0 && config != "[Interface]\nPrivateKey = private\nListenPort = 51821\n\n[Peer]\nPublicKey = public\nAllowedIPs = fd00::2/128\nEndpoint = 192.0.2.1:51820\nPersistentKeepalive = 25\n" {
				t.Fatal("wrong WireGuard configuration")
			}
		})
	}
}

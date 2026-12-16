package compose

import (
	"strings"
	"testing"
)

func TestPrivateNetwork(t *testing.T) {
	const source = `x-fl-stack:
  nodes: {alpha: {type: primary}}
  network:
    allow_from: [8e3e1425-c55e-46fc-b120-a9c23797d099]
services:
  web:
    image: nginx
    ports: ["8080:80"]
    expose: ["9000", "53/udp", "88-89"]
`
	s, err := ParseLifecycle(source, "demo")
	if err != nil {
		t.Fatal(err)
	}
	ports, err := s.PrivatePorts()
	if err != nil || len(ports) != 5 || ports[0].Port != 8080 || ports[0].Target != 80 || ports[1].Port != 9000 || ports[2].Protocol != "udp" || ports[4].Target != 89 || len(s.Extension.Network.AllowFrom) != 1 {
		t.Fatal(ports, err)
	}
	if _, err = ParseLifecycle(strings.Replace(source, s.Extension.Network.AllowFrom[0], "not-a-uuid", 1), "demo"); err == nil {
		t.Fatal("invalid caller accepted")
	}
	private := strings.Replace(source, "    ports: [\"8080:80\"]\n", "", 1)
	if _, err = RuntimeYAML(private, "demo", ""); err != nil {
		t.Fatal(err)
	}
	s, err = ParseLifecycle(strings.Replace(source, "9000", "8080", 1), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ValidateDeployment(); err == nil {
		t.Fatal("port collision accepted")
	}
}

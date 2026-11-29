package compose

import (
	"strings"
	"testing"
)

func TestValidateDeploymentChecksPublishedPortsOnStackIP(t *testing.T) {
	spec, err := ParseLifecycle(`services:
  web: {image: nginx, ports: ['127.0.0.1:8080:80']}
  admin: {image: nginx, ports: ['127.0.0.2:8080:80']}
`, "web")
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.ValidateDeployment(); err == nil || !strings.Contains(err.Error(), "8080") {
		t.Fatalf("expected conflicting stack port validation, got %v", err)
	}
}

func TestValidateDeploymentAcceptsTCPAndUDPOnSamePort(t *testing.T) {
	spec, err := ParseLifecycle(`services:
  web: {image: nginx, ports: ['8080:80/tcp', '8080:80/udp']}
`, "web")
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.ValidateDeployment(); err != nil {
		t.Fatal(err)
	}
}

package docker

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	dockerclient "github.com/moby/moby/client"
)

type OverlayContainer struct {
	ID, Service, Replica string
	Sandbox, Namespace   string
	Healthy              bool
	Backend              netip.Addr
	Bindings             map[string][]uint16
}

// OverlayContainers uses the immutable Docker project label, not a caller's
// choice of PID, interface or destination IP.
func (c *Client) OverlayContainers(ctx context.Context, project string) ([]OverlayContainer, error) {
	list, err := c.dc.ContainerList(ctx, dockerclient.ContainerListOptions{Filters: make(dockerclient.Filters).Add("label", LabelComposeProject+"="+project)})
	if err != nil {
		return nil, err
	}
	var out []OverlayContainer
	for _, ct := range list.Items {
		result, err := c.dc.ContainerInspect(ctx, ct.ID, dockerclient.ContainerInspectOptions{})
		if err != nil {
			return nil, err
		}
		v := result.Container
		if v.State == nil || !v.State.Running || v.State.Pid <= 1 || v.NetworkSettings == nil || v.HostConfig == nil || v.Config == nil {
			continue
		}
		labels := v.Config.Labels
		if labels[LabelComposeProject] != project || strings.EqualFold(labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		mode := string(v.HostConfig.NetworkMode)
		if mode == "host" {
			return nil, fmt.Errorf("host networking is not supported")
		}
		if mode == "none" || strings.HasPrefix(mode, "container:") {
			continue
		}
		item := OverlayContainer{ID: ct.ID, Sandbox: v.NetworkSettings.SandboxKey, Service: labels["com.docker.compose.service"], Replica: labels["com.docker.compose.container-number"], Healthy: v.State.Health == nil || v.State.Health.Status == "healthy", Bindings: map[string][]uint16{}}
		if item.Service == "" || item.Replica == "" {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(v.NetworkSettings.Networks)) {
			endpoint := v.NetworkSettings.Networks[name]
			if endpoint != nil && endpoint.IPAddress.Is4() {
				item.Backend = endpoint.IPAddress
				break
			}
		}
		for target, bindings := range v.NetworkSettings.Ports {
			for _, b := range bindings {
				port, err := strconv.ParseUint(b.HostPort, 10, 16)
				if err == nil && port != 0 && b.HostIP.Is4() {
					item.Bindings[target.String()] = append(item.Bindings[target.String()], uint16(port))
				}
			}
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b OverlayContainer) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

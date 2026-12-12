package docker

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/containerd/errdefs"
	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	composeapi "github.com/docker/compose/v5/pkg/api"
	composesdk "github.com/docker/compose/v5/pkg/compose"
	dockerclient "github.com/moby/moby/client"
)

// Client wraps the Docker daemon client for use by hostd.
type Client struct {
	dc      *dockerclient.Client
	compose composeapi.Compose
}

// New creates a Docker client, connecting to DOCKER_HOST or the default UNIX socket.
func New() (*Client, error) {
	dc, err := dockerclient.New(dockerclient.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("docker: new client: %w", err)
	}
	dockerCLI, err := command.NewDockerCli()
	if err != nil {
		dc.Close()
		return nil, fmt.Errorf("docker: compose CLI adapter: %w", err)
	}
	if err := dockerCLI.Initialize(&flags.ClientOptions{}); err != nil {
		dc.Close()
		return nil, fmt.Errorf("docker: compose initialize: %w", err)
	}
	service, err := composesdk.NewComposeService(dockerCLI, composesdk.WithStreams(io.Discard, io.Discard, nil), composesdk.WithPrompt(composesdk.AlwaysOkPrompt()))
	if err != nil {
		dc.Close()
		return nil, fmt.Errorf("docker: compose service: %w", err)
	}
	return &Client{dc: dc, compose: service}, nil
}

// Ping verifies connectivity to the Docker daemon.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.dc.Ping(ctx, dockerclient.PingOptions{})
	return err
}

func (c *Client) Close() error { return c.dc.Close() }

func (c *Client) ComposeUp(ctx context.Context, projectName, path string) error {
	project, err := c.compose.LoadProject(ctx, composeapi.ProjectLoadOptions{ConfigPaths: []string{path}, ProjectName: projectName})
	if err != nil {
		return err
	}
	return c.compose.Up(ctx, project, composeapi.UpOptions{Create: composeapi.CreateOptions{Build: &composeapi.BuildOptions{}, RemoveOrphans: true}, Start: composeapi.StartOptions{}})
}

func (c *Client) ComposeStop(ctx context.Context, projectName string) error {
	if err := c.compose.Stop(ctx, projectName, composeapi.StopOptions{}); err != nil {
		return err
	}
	return c.stopOneOffs(ctx, projectName, false)
}

func (c *Client) ComposeDown(ctx context.Context, projectName, path string, volumes bool) error {
	var project *types.Project
	if path != "" {
		var err error
		project, err = c.compose.LoadProject(ctx, composeapi.ProjectLoadOptions{ConfigPaths: []string{path}, ProjectName: projectName})
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	// An empty or missing path lets Compose discover the running project's resources by label.
	terminating := project == nil && volumes
	if terminating {
		// Compose removes orphan containers without their anonymous volumes.
		if err := c.stopOneOffs(ctx, projectName, true); err != nil {
			return err
		}
	}
	if err := c.compose.Down(ctx, projectName, composeapi.DownOptions{Project: project, RemoveOrphans: true, Volumes: volumes}); err != nil {
		return err
	}
	if terminating {
		return c.checkProjectRemoved(ctx, projectName)
	}
	return nil
}

func (c *Client) stopOneOffs(ctx context.Context, projectName string, remove bool) error {
	filters := make(dockerclient.Filters).Add("label", LabelComposeProject+"="+projectName).Add("label", composeapi.OneoffLabel+"=True")
	containers, err := c.dc.ContainerList(ctx, dockerclient.ContainerListOptions{All: remove, Filters: filters})
	if err != nil {
		return err
	}
	for _, container := range containers.Items {
		if remove {
			_, err = c.dc.ContainerRemove(ctx, container.ID, dockerclient.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		} else {
			err = c.StopContainer(ctx, container.ID)
		}
		if err != nil && !errdefs.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func (c *Client) checkProjectRemoved(ctx context.Context, projectName string) error {
	filters := make(dockerclient.Filters).Add("label", LabelComposeProject+"="+projectName)
	containers, err := c.dc.ContainerList(ctx, dockerclient.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return err
	}
	networks, err := c.dc.NetworkList(ctx, dockerclient.NetworkListOptions{Filters: filters})
	if err != nil {
		return err
	}
	volumes, err := c.dc.VolumeList(ctx, dockerclient.VolumeListOptions{Filters: filters})
	if err != nil {
		return err
	}
	if len(containers.Items) != 0 || len(networks.Items) != 0 || len(volumes.Items) != 0 {
		return fmt.Errorf("Docker project %s still has %d containers, %d networks, and %d volumes", projectName, len(containers.Items), len(networks.Items), len(volumes.Items))
	}
	return nil
}

func (c *Client) ComposePull(ctx context.Context, projectName, path string, services []string) error {
	project, err := c.compose.LoadProject(ctx, composeapi.ProjectLoadOptions{ConfigPaths: []string{path}, ProjectName: projectName})
	if err != nil {
		return err
	}
	if len(services) > 0 {
		selected, err := project.WithSelectedServices(services)
		if err != nil {
			return err
		}
		project = selected
	}
	return c.compose.Pull(ctx, project, composeapi.PullOptions{IgnoreBuildable: true})
}

package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	composeapi "github.com/docker/compose/v5/pkg/api"
	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	dockerclient "github.com/moby/moby/client"
)

// ValidateCompose checks the Docker host prerequisites that project loading cannot verify.
func (c *Client) ValidateCompose(ctx context.Context, projectName, path string) error {
	project, err := c.compose.LoadProject(ctx, composeapi.ProjectLoadOptions{ConfigPaths: []string{path}, ProjectName: projectName})
	if err != nil {
		return err
	}
	var problems []error
	for _, network := range project.Networks {
		if bool(network.External) {
			found, err := c.dc.NetworkInspect(ctx, network.Name, dockerclient.NetworkInspectOptions{})
			if err != nil {
				problems = append(problems, fmt.Errorf("external network %q: %w", network.Name, err))
			} else if found.Network.ID != network.Name && found.Network.Name != network.Name {
				problems = append(problems, fmt.Errorf("external network %q does not exist", network.Name))
			}
		}
	}
	for _, volume := range project.Volumes {
		if bool(volume.External) {
			if _, err := c.dc.VolumeInspect(ctx, volume.Name, dockerclient.VolumeInspectOptions{}); err != nil {
				problems = append(problems, fmt.Errorf("external volume %q: %w", volume.Name, err))
			}
		}
	}
	for _, service := range project.Services {
		for _, ref := range service.Secrets {
			secret := project.Secrets[ref.Source]
			if secret.External || secret.Driver != "" || secret.TemplateDriver != "" {
				problems = append(problems, fmt.Errorf("service %s uses unsupported secret %q", service.Name, ref.Source))
			} else if err := checkComposeFile(secret.File); err != nil {
				problems = append(problems, fmt.Errorf("service %s secret %q: %w", service.Name, ref.Source, err))
			}
		}
		for _, ref := range service.Configs {
			config := project.Configs[ref.Source]
			if config.External || config.Driver != "" || config.TemplateDriver != "" {
				problems = append(problems, fmt.Errorf("service %s uses unsupported config %q", service.Name, ref.Source))
			} else if err := checkComposeFile(config.File); err != nil {
				problems = append(problems, fmt.Errorf("service %s config %q: %w", service.Name, ref.Source, err))
			}
		}
		if service.Build != nil {
			if err := validateBuildSource(service.Build); err != nil {
				problems = append(problems, fmt.Errorf("service %s build: %w", service.Name, err))
			}
		}
		if service.PullPolicy == "never" && service.Image != "" && service.Build == nil {
			if _, err := c.dc.ImageInspect(ctx, service.Image); err != nil {
				problems = append(problems, fmt.Errorf("service %s requires a local image with pull_policy never: %w", service.Name, err))
			}
		}
	}
	return errors.Join(problems...)
}

func validateBuildSource(build *types.BuildConfig) error {
	local := filepath.IsAbs(build.Context)
	if local {
		context, err := os.Stat(build.Context)
		if err != nil {
			return fmt.Errorf("build context: %w", err)
		}
		if !context.IsDir() {
			return fmt.Errorf("build context %q must be a directory", build.Context)
		}
	}
	contents := build.DockerfileInline
	if contents == "" {
		// shortcut: remote contexts are checked by Docker when it fetches/builds them.
		if !local {
			return nil
		}
		dockerfile := build.Dockerfile
		if dockerfile == "" {
			dockerfile = "Dockerfile"
		}
		if !filepath.IsAbs(dockerfile) {
			dockerfile = filepath.Join(build.Context, dockerfile)
		}
		if err := checkComposeFile(dockerfile); err != nil {
			return err
		}
		raw, err := os.ReadFile(dockerfile)
		if err != nil {
			return err
		}
		contents = string(raw)
	}
	parsed, err := parser.Parse(strings.NewReader(contents))
	if err != nil {
		return err
	}
	stages, _, err := instructions.Parse(parsed.AST, nil)
	if err != nil {
		return err
	}
	if len(stages) == 0 {
		return fmt.Errorf("Dockerfile requires at least one FROM instruction")
	}
	if build.Target != "" {
		for _, stage := range stages {
			if strings.EqualFold(stage.Name, build.Target) {
				return nil
			}
		}
		return fmt.Errorf("Dockerfile has no build target %q", build.Target)
	}
	return nil
}

func checkComposeFile(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

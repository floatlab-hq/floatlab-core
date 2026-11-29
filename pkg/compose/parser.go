package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/compose-spec/compose-go/v2/interpolation"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"gopkg.in/yaml.v3"
)

const stackExtKey = "x-fl-stack"

// Parse loads and validates a FloatLab-annotated docker-compose YAML.
// projectName is used as a fallback when the compose file has no "name:" key.
func Parse(ctx context.Context, yamlContent, projectName string) (*ParsedStack, error) {
	project, err := loadProjectAt(yamlContent, projectName, "/")
	if err != nil {
		return nil, err
	}

	ext, err := decodeStackExtension(project.Extensions[stackExtKey])
	if err != nil {
		return nil, err
	}

	name := project.Name
	if name == "" {
		name = projectName
	}

	return &ParsedStack{
		Extension:   ext,
		ProjectName: name,
	}, nil
}

func loadProjectAt(yamlContent, projectName, workingDir string) (*types.Project, error) {
	return loadProject(yamlContent, projectName, workingDir, false)
}

func loadProject(yamlContent, projectName, workingDir string, normalize bool) (*types.Project, error) {
	project, err := loader.LoadWithContext(context.Background(), types.ConfigDetails{
		ConfigFiles: []types.ConfigFile{
			{Content: []byte(yamlContent)},
		},
		WorkingDir:  workingDir,
		Environment: map[string]string{},
	}, func(o *loader.Options) {
		o.SkipNormalization = !normalize
		o.SetProjectName(projectName, false)
	})
	if err != nil {
		return nil, fmt.Errorf("compose: parse: %w", err)
	}
	return project, nil
}

// ParseAndValidate is a convenience wrapper that parses then validates.
func ParseAndValidate(ctx context.Context, yamlContent, projectName string) (*ParsedStack, error) {
	ps, err := Parse(ctx, yamlContent, projectName)
	if err != nil {
		return nil, err
	}
	if err := Validate(ps); err != nil {
		return nil, err
	}
	return ps, nil
}

// ReadStackExtension reads project metadata without loading service files.
func ReadStackExtension(source string) (string, StackExtension, error) {
	var project struct {
		Name      string    `yaml:"name"`
		Extension yaml.Node `yaml:"x-fl-stack"`
	}
	if err := yaml.Unmarshal([]byte(source), &project); err != nil {
		return "", StackExtension{}, err
	}
	if project.Extension.Kind == 0 {
		return project.Name, StackExtension{}, nil
	}
	var raw map[string]any
	if err := project.Extension.Decode(&raw); err != nil {
		return "", StackExtension{}, err
	}
	resolved, err := interpolation.Interpolate(raw, interpolation.Options{
		LookupValue: func(string) (string, bool) { return "", false },
	})
	if err != nil {
		return "", StackExtension{}, err
	}
	ext, err := decodeStackExtension(resolved)
	return project.Name, ext, err
}

func decodeStackExtension(raw any) (StackExtension, error) {
	if raw == nil {
		return StackExtension{}, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return StackExtension{}, fmt.Errorf("compose: marshal %s: %w", stackExtKey, err)
	}
	var ext StackExtension
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&ext); err != nil {
		return StackExtension{}, fmt.Errorf("compose: decode %s: %w", stackExtKey, err)
	}
	return ext, ext.validate()
}

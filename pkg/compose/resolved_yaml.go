package compose

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Resolved values need dollar escaping before another Compose load; mapping keys are literal.
func marshalResolvedProject(project any) ([]byte, error) {
	var document yaml.Node
	if err := document.Encode(project); err != nil {
		return nil, err
	}
	var escape func(*yaml.Node)
	escape = func(node *yaml.Node) {
		switch node.Kind {
		case yaml.MappingNode:
			for i := 1; i < len(node.Content); i += 2 {
				escape(node.Content[i])
			}
		case yaml.ScalarNode:
			if node.Tag == "!!str" {
				node.Value = strings.ReplaceAll(node.Value, "$", "$$")
			}
		default:
			for _, child := range node.Content {
				escape(child)
			}
		}
	}
	escape(&document)
	return yaml.Marshal(&document)
}

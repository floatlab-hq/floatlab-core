package zfsbackup

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Batch hold discovery to avoid two SSH round trips per historical snapshot.
func (m Manager) holds(ctx context.Context, e Endpoint, names []string) (map[string][]string, error) {
	tags := map[string][]string{}
	for batch := range slices.Chunk(names, 128) {
		args := []string{"holds", "-H"}
		for _, name := range batch {
			args = append(args, e.Dataset+"@"+name)
		}
		raw, err := m.run(ctx, e, args...)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(raw, "\n") {
			if line == "" {
				continue
			}
			f := strings.Fields(line)
			if len(f) < 2 || !strings.HasPrefix(f[0], e.Dataset+"@") {
				return nil, fmt.Errorf("invalid holds on %s", e)
			}
			name := strings.TrimPrefix(f[0], e.Dataset+"@")
			tags[name] = append(tags[name], f[1])
		}
	}
	return tags, nil
}

func (t *transport) Protect(ctx context.Context, name, node, kind string, add bool) error {
	tag := "flzfs:" + kind + ":" + node
	tags := t.tags[name]
	if slices.Contains(tags, tag) == add {
		return nil
	}
	action := "release"
	if add {
		action = "hold"
	}
	if _, err := t.run(ctx, t.src, action, tag, t.src.Dataset+"@"+name); err != nil {
		return err
	}
	if add {
		t.tags[name] = append(tags, tag)
	} else {
		t.tags[name] = slices.DeleteFunc(tags, func(s string) bool { return s == tag })
	}
	return nil
}

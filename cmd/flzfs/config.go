package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
	"github.com/pelletier/go-toml/v2"
)

type entry struct {
	Dataset  string  `toml:"dataset"`
	Snapshot string  `toml:"snapshot"`
	Source   *string `toml:"source"`
	Dest     *string `toml:"dest"`
	Freq     string  `toml:"freq"`
}

type transfer struct {
	name, interval string
	src, dst       zfsbackup.Endpoint
}

type group struct {
	dataset   string
	tiers     []zfsbackup.RetentionTier
	pull      bool
	transfers []transfer
}

func loadConfig(path string) ([]*group, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries := map[string]entry{}
	if err = toml.NewDecoder(f).DisallowUnknownFields().Decode(&entries); err != nil {
		return nil, fmt.Errorf("invalid configuration %s: %w", path, err)
	}
	if len(entries) == 0 {
		return nil, errors.New("no jobs configured")
	}
	var groups []*group
	byDataset := map[string]*group{}
	destinations := map[zfsbackup.Endpoint]bool{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		e := entries[name]
		if err := zfsbackup.ValidateDataset(e.Dataset); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		pull := e.Source != nil
		if pull && e.Dest != nil {
			return nil, fmt.Errorf("%s: source and dest are mutually exclusive", name)
		}
		g := byDataset[e.Dataset]
		if g == nil {
			g = &group{dataset: e.Dataset, pull: pull}
			byDataset[e.Dataset] = g
			groups = append(groups, g)
		} else if g.pull || pull {
			return nil, fmt.Errorf("%s: cannot combine a pull with other jobs on %s", name, e.Dataset)
		}
		tiers, err := zfsbackup.ParseSnapshotPolicy(e.Snapshot)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if len(tiers) > 0 {
			slices.SortFunc(tiers, func(a, b zfsbackup.RetentionTier) int { return strings.Compare(a.Interval, b.Interval) })
			if len(g.tiers) > 0 && !slices.Equal(g.tiers, tiers) {
				return nil, fmt.Errorf("conflicting local policies for %s", e.Dataset)
			}
			g.tiers = tiers
		}
		if !pull && e.Dest == nil {
			if len(tiers) == 0 || e.Freq != "" {
				return nil, fmt.Errorf("%s: local jobs require snapshot and no freq", name)
			}
			continue
		}
		if !zfsbackup.ValidInterval(e.Freq) {
			return nil, fmt.Errorf("%s: expected a replication freq such as 1h", name)
		}
		var remote string
		if pull {
			remote = *e.Source
		} else {
			remote = *e.Dest
		}
		src, dst, err := endpoints(e.Dataset, remote, pull)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for previous := range destinations {
			if previous.Host == dst.Host && (previous.Dataset == dst.Dataset || strings.HasPrefix(previous.Dataset, dst.Dataset+"/") || strings.HasPrefix(dst.Dataset, previous.Dataset+"/")) {
				return nil, fmt.Errorf("%s: overlapping destinations %s and %s", name, previous, dst)
			}
		}
		destinations[dst] = true
		g.transfers = append(g.transfers, transfer{name, e.Freq, src, dst})
	}
	for _, g := range groups {
		for _, child := range groups {
			if len(g.transfers) > 0 && strings.HasPrefix(child.dataset, g.dataset+"/") && (g.pull || child.pull || len(g.tiers) > 0 && len(child.tiers) > 0 && !slices.Equal(g.tiers, child.tiers)) {
				return nil, fmt.Errorf("conflicting jobs on %s and descendant %s", g.dataset, child.dataset)
			}
		}
	}
	return groups, nil
}

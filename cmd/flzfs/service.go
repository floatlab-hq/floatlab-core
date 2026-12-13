package main

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
)

type engine interface {
	Capture(context.Context, string, bool) (zfsbackup.BackupSnapshot, []string, error)
	Replicate(context.Context, zfsbackup.Endpoint, zfsbackup.Endpoint, *zfsbackup.BackupSnapshot) (*zfsbackup.TreeResult, error)
	Prune(context.Context, string, []zfsbackup.RetentionTier) (int, error)
}

type scheduler struct {
	engine  engine
	log     *log.Logger
	busy    sync.Map
	workers sync.WaitGroup
}

func (s *scheduler) run(ctx context.Context, groups []*group) {
	s.log.Printf("started datasets=%d", len(groups))
	defer s.workers.Wait()
	for {
		now := time.Now().UTC()
		timer := time.NewTimer(time.Until(now.Truncate(time.Minute).Add(time.Minute)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case at := <-timer.C:
			s.tick(ctx, groups, at.UTC().Truncate(time.Minute))
		}
	}
}

func (s *scheduler) tick(ctx context.Context, groups []*group, now time.Time) {
	for _, g := range groups {
		var due []transfer
		for _, t := range g.transfers {
			if zfsbackup.SnapshotDue(now, t.interval) {
				due = append(due, t)
			}
		}
		capture := false
		if !g.pull {
			for _, tier := range g.tiers {
				if zfsbackup.SnapshotDue(now, tier.Interval) {
					capture = true
					break
				}
			}
		}
		if !capture && len(due) == 0 {
			continue
		}
		if _, busy := s.busy.LoadOrStore(g.dataset, true); busy {
			s.log.Printf("dataset=%s skipped, still running", g.dataset)
			continue
		}
		s.workers.Go(func() {
			defer s.busy.Delete(g.dataset)
			s.execute(ctx, g, due)
		})
	}
}

func (s *scheduler) execute(ctx context.Context, g *group, due []transfer) {
	var datasets []string
	var point *zfsbackup.BackupSnapshot
	if !g.pull {
		p, paths, err := s.engine.Capture(ctx, g.dataset, len(g.transfers) > 0)
		datasets = paths
		if err != nil {
			s.log.Printf("dataset=%s capture failed: %v", g.dataset, err)
			return
		}
		point = &p
		s.log.Printf("dataset=%s snapshot=%s", g.dataset, p.Name)
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		result, err := s.engine.Replicate(ctx, t.src, t.dst, point)
		if err != nil {
			s.log.Printf("job=%s %s -> %s failed: %v", t.name, t.src, t.dst, err)
			if g.pull {
				return
			}
			continue
		}
		datasets = result.Datasets
		s.log.Printf("job=%s %s -> %s snapshot=%s bytes=%d", t.name, t.src, t.dst, result.Snapshot, result.BytesSent)
	}
	if len(g.tiers) > 0 && ctx.Err() == nil {
		for _, dataset := range datasets {
			n, err := s.engine.Prune(ctx, dataset, g.tiers)
			if err != nil {
				s.log.Printf("dataset=%s pruned=%d failed: %v", dataset, n, err)
			} else {
				s.log.Printf("dataset=%s pruned=%d", dataset, n)
			}
		}
	}
}

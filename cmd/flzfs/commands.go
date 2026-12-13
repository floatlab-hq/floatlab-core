package main

import (
	"fmt"
	"log"
	"text/tabwriter"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
	"github.com/spf13/cobra"
)

func endpoints(dataset, remote string, pull bool) (zfsbackup.Endpoint, zfsbackup.Endpoint, error) {
	local := zfsbackup.Endpoint{Dataset: dataset}
	other, err := zfsbackup.Remote(remote)
	if err == nil {
		err = zfsbackup.ValidateDataset(dataset)
	}
	if pull {
		return other, local, err
	}
	return local, other, err
}

func rootCommand(m zfsbackup.Manager) *cobra.Command {
	root := &cobra.Command{Use: "flzfs", Short: "Manage ZFS snapshots and replicate datasets over SSH", SilenceUsage: true}
	root.CompletionOptions.DisableDefaultCmd = true
	for _, op := range []string{"send", "recv"} {
		pull := op == "recv"
		usage := "send DATASET [USER@]HOST:DATASET"
		if pull {
			usage = "recv [USER@]HOST:DATASET DATASET"
		}
		root.AddCommand(&cobra.Command{Use: usage, Short: "Recursively replicate managed snapshots over SSH", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
			local, remote := args[0], args[1]
			if pull {
				local, remote = remote, local
			}
			src, dst, err := endpoints(local, remote, pull)
			if err != nil {
				return err
			}
			result, err := m.Replicate(cmd.Context(), src, dst, nil)
			if err == nil {
				cmd.Printf("%s@%s -> %s (%d datasets, %d bytes, root GUID %s)\n", src, result.Snapshot, dst, len(result.Datasets), result.BytesSent, result.GUID)
			}
			return err
		}})
	}
	var label, path string
	snap := &cobra.Command{Use: "snap DATASET", Short: "Create a manual snapshot", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		target, err := m.Snap(cmd.Context(), args[0], label)
		if err == nil {
			cmd.Println(target)
		}
		return err
	}}
	snap.Flags().StringVar(&label, "label", "manual", "Snapshot label")
	root.AddCommand(snap, &cobra.Command{Use: "remove DATASET@SNAPSHOT", Short: "Delete one unprotected snapshot", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return m.Remove(cmd.Context(), args[0])
	}}, &cobra.Command{Use: "list DATASET", Short: "List snapshots on a local dataset", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		snaps, err := m.List(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
		fmt.Fprintln(out, "SNAPSHOT\tCREATED (UTC)\tUSED (B)\tTYPE\tPROTECTED")
		for _, s := range snaps {
			fmt.Fprintf(out, "%s@%s\t%s\t%d\t%s\t%t\n", s.Dataset, s.Name, s.CreatedAt, s.Used, zfsbackup.ClassifySnapshot(s.Name), s.Protected())
		}
		return out.Flush()
	}})
	service := &cobra.Command{Use: "service", Short: "Run configured snapshot and replication schedules", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		groups, err := loadConfig(path)
		if err != nil {
			return err
		}
		s := scheduler{engine: m, log: log.New(cmd.ErrOrStderr(), "", log.LstdFlags|log.LUTC)}
		s.run(cmd.Context(), groups)
		return nil
	}}
	service.Flags().StringVar(&path, "config", "/etc/flzfs.toml", "TOML configuration")
	root.AddCommand(service)
	return root
}

package zfsbackup

import (
	"fmt"
	"regexp"
	"strings"
)

// Endpoint names one ZFS dataset. An empty Host means the local machine.
type Endpoint struct {
	Host    string
	Dataset string
}

func (e Endpoint) String() string {
	if e.Host == "" {
		return e.Dataset
	}
	return e.Host + ":" + e.Dataset
}

var hostName = regexp.MustCompile(`^([a-zA-Z0-9_][a-zA-Z0-9_.-]*@)?[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var datasetName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]*(/[a-zA-Z0-9_.:-]+)*$`)
var snapshotName = regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)

func ValidateDataset(dataset string) error {
	if len(dataset) > 255 || !datasetName.MatchString(dataset) {
		return fmt.Errorf("invalid local dataset %q", dataset)
	}
	for _, p := range strings.Split(dataset, "/") {
		if p == "." || p == ".." {
			return fmt.Errorf("invalid dataset component %q", p)
		}
	}
	return nil
}

func Remote(value string) (Endpoint, error) {
	host, dataset, ok := strings.Cut(value, ":")
	if !ok || !hostName.MatchString(host) {
		return Endpoint{}, fmt.Errorf("expected [user@]host:dataset, got %q", value)
	}
	if err := ValidateDataset(dataset); err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Host: host, Dataset: dataset}, nil
}

// OpenSSH joins the arguments after the host for the remote login shell.
func sshArgs(host string, args []string) []string {
	out := []string{"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "--", host, "zfs"}
	for _, arg := range args {
		out = append(out, "'"+strings.ReplaceAll(arg, "'", "'\\''")+"'")
	}
	return out
}

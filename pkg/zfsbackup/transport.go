// Package zfsbackup implements Floatlab snapshot schedules and resumable,
// GUID-verified ZFS replication over local processes and OpenSSH.
package zfsbackup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Executor runs zfs on a local (empty host) or remote endpoint. Output returns
// stdout, or combined output for token inspection. Stream never buffers the payload.
type Executor interface {
	Output(context.Context, string, ...string) (string, error)
	Stream(context.Context, Endpoint, []string, Endpoint, []string) (int64, error)
}

type Commands struct{}

func command(ctx context.Context, host string, args []string) *exec.Cmd {
	name := "zfs"
	if host != "" {
		name = "ssh"
		args = sshArgs(host, args)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

func (Commands) Output(ctx context.Context, host string, args ...string) (string, error) {
	cmd := command(ctx, host, args)
	var stdout bytes.Buffer
	var diag diagnostics
	cmd.Stdout = &stdout
	cmd.Stderr = &diag
	err := cmd.Run()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", cmd.Path, args[0], errors.Join(ctx.Err(), err), strings.TrimSpace(diag.String()))
	}
	if args[0] == "send" {
		stdout.Write(diag.buf.Bytes())
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

func (Commands) Stream(ctx context.Context, src Endpoint, send []string, dst Endpoint, recv []string) (int64, error) {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	return Pipe(child, cancel, command(child, src.Host, send), command(child, dst.Host, recv))
}

type diagnostics struct{ buf bytes.Buffer }

func (d *diagnostics) String() string { return d.buf.String() }
func (d *diagnostics) Write(p []byte) (int, error) {
	if n := 65536 - d.buf.Len(); n > 0 {
		_, _ = d.buf.Write(p[:min(n, len(p))])
	}
	return len(p), nil
}

// Pipe streams between two commands bound to the same cancellable context.
// Separate OS pipes allow Wait on either process to unblock a stalled peer.
func Pipe(ctx context.Context, cancel context.CancelFunc, send, recv *exec.Cmd) (int64, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	defer w.Close()
	in, out, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer in.Close()
	defer out.Close()
	var se, re diagnostics
	send.Stdout, send.Stderr = w, &se
	recv.Stdin, recv.Stderr = in, &re
	if err = recv.Start(); err != nil {
		return 0, err
	}
	in.Close()
	if err = send.Start(); err != nil {
		cancel()
		_ = recv.Wait()
		return 0, err
	}
	w.Close()
	wait := func(cmd *exec.Cmd, done chan error) {
		err := cmd.Wait()
		if err != nil {
			cancel()
		}
		done <- err
	}
	sender, receiver := make(chan error, 1), make(chan error, 1)
	go wait(send, sender)
	go wait(recv, receiver)
	stop := context.AfterFunc(ctx, func() { r.Close(); out.Close() })
	defer stop()
	n, copyErr := io.Copy(out, r)
	out.Close()
	if copyErr != nil {
		cancel()
	}
	err = errors.Join(copyErr, <-sender, <-receiver)
	if err != nil {
		return n, fmt.Errorf("replication stream: %w; send: %s; receive: %s", err, se.String(), re.String())
	}
	return n, ctx.Err()
}

func ResumeTarget(out string) (string, string, string, error) {
	// OpenZFS dry-run token output includes the fully qualified original target.
	name, guid := "", ""
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[1] == "=" {
			if f[0] == "toname" {
				name = f[2]
			}
			if f[0] == "toguid" {
				v, e := strconv.ParseUint(f[2], 0, 64)
				if e == nil {
					guid = strconv.FormatUint(v, 10)
				}
			}
		}
	}
	parts := strings.Split(name, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || guid == "" {
		return "", "", "", errors.New("cannot verify resume token target and GUID from ZFS output")
	}

	return parts[0], parts[1], guid, nil
}

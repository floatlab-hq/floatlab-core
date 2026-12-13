//go:build integrationcoverage

package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/credentials"
	"golang.org/x/crypto/bcrypt"
)

func TestInstallerIntegration(t *testing.T) {
	if os.Getenv("FLOATLAB_INSTALLER_INTEGRATION") != "1" {
		t.Skip("run in the installer integration guest")
	}
	// Only allow real archive utilities. The VM may be offline, so report
	// a synchronized clock for the authenticator flow.
	bin := t.TempDir()
	for _, tool := range []string{"gzip", "tar"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, bin+"/"+tool); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TAR_OPTIONS", "")
	if err := os.WriteFile(bin+"/timedatectl", []byte("#!/bin/sh\necho yes\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Run("interactive", interactiveInstall)
	t.Run("reconnect", reconnectInstaller)
	t.Run("unattended", func(t *testing.T) { unattendedInstall(t, bin) })
}

// Use OS pipes like the installer frontend. Status events can arrive between
// requests, but a reply must always match the outstanding request ID.
type console struct {
	input  *os.File
	output *json.Decoder
	id     int
}

func openConsole(t *testing.T, service *Service) *console {
	t.Helper()
	in, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	receive, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*os.File{send, receive} {
		if err := f.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		err := service.Serve(t.Context(), in, out)
		in.Close()
		out.Close()
		done <- err
	}()
	t.Cleanup(func() {
		send.Close()
		receive.Close()
		if err := <-done; err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	return &console{input: send, output: json.NewDecoder(receive)}
}

func (c *console) next(t *testing.T, kind string) Event {
	t.Helper()
	for {
		var e Event
		if err := c.output.Decode(&e); err != nil {
			t.Fatal(kind, err)
		}
		if e.Type == "status" {
			continue
		}
		if e.Type != kind {
			t.Fatalf("expected %s, got %s (%s, %+v)", kind, e.Type, e.Error, e.Status)
		}
		return e
	}
}

func (c *console) request(t *testing.T, req Request, wantError string) Event {
	t.Helper()
	c.id++
	req.ID = c.id
	if err := json.NewEncoder(c.input).Encode(req); err != nil {
		t.Fatal(err)
	}
	kind := req.Type
	if wantError != "" {
		kind = "error"
	}
	e := c.next(t, kind)
	if e.ID != req.ID || !strings.Contains(e.Error, wantError) {
		t.Fatalf("%s #%d expected error containing %q, got #%d %q", req.Type, req.ID, wantError, e.ID, e.Error)
	}
	return e
}

func interactiveInstall(t *testing.T) {
	root := t.TempDir()
	hash := strings.Repeat("0", 64)
	manifest := Payload{Version: "v1", Init: "/nix/store/test/init", RootBytes: 4 * GiB, Bytes: GiB, Files: map[string]string{"floatlab-root.tar.gz": hash, "zfsbootmenu.EFI": hash}}
	if err := credentials.WritePrivate(root+"/media/floatlab-manifest.json", manifest); err != nil {
		t.Fatal(err)
	}
	disk := Disk{Path: "/dev/disk/by-id/floatlab-integration", Device: "/dev/floatlab-integration", Fingerprint: "original", Eligible: true, Size: 128 * GiB}
	small := Disk{Path: disk.Path + "-small", Device: disk.Device + "-small", Fingerprint: "small", Eligible: true, Size: GiB}
	service := Service{runtimeDir: root + "/run", persistentDir: root + "/persistent", mediaDir: root + "/media",
		inventory: func(context.Context) ([]Disk, error) { return []Disk{disk, small}, nil },
		previewPool: func(_ context.Context, args []string) (string, error) {
			if args[len(args)-1] != disk.Path {
				return "", errors.New("expected whole disk")
			}
			return "pool preview", nil
		},
		reboot: func(context.Context) error { return errors.New("reboot disabled") },
	}
	active := service
	other := openConsole(t, &service)
	other.next(t, "inventory")
	// Hold the worker at its final revalidation until the console has saved
	// credentials. Always return a changed disk, even if the test aborts.
	release := make(chan struct{})
	ctx := t.Context()
	scans := 0
	active.inventory = func(context.Context) ([]Disk, error) {
		scans++
		switch scans {
		case 1, 3:
			return []Disk{disk, small}, nil
		case 2: // Disk changed between preview and confirmation.
		default:
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		swapped := disk
		swapped.Fingerprint = "replacement"
		return []Disk{swapped}, nil
	}
	c := openConsole(t, &active)
	inv := c.next(t, "inventory")
	if !inv.NTP || inv.PayloadBytes != manifest.RootBytes || len(inv.Disks) != 2 {
		t.Fatal("unexpected inventory", inv)
	}
	if _, err := c.input.WriteString("{\n"); err != nil {
		t.Fatal(err)
	}
	if c.next(t, "error").Error != "Invalid protocol message" {
		t.Fatal("malformed message accepted")
	}
	c.request(t, Request{Type: "unknown"}, "unknown request")
	for _, kind := range []string{"configure", "validate-host", "validate-account"} {
		c.request(t, Request{Type: kind}, "unavailable")
	}
	c.request(t, Request{Type: "preview", Command: "zpool create floatlab /dev/unknown"}, "unknown")
	c.request(t, Request{Type: "preview", Command: ZPoolCommand(inv.Disks)}, "requires space")
	preview := Request{Type: "preview", Command: ZPoolCommand(inv.Disks[:1])}
	other.request(t, preview, "already running")
	p := c.request(t, preview, "")
	if p.DryRun != "pool preview" || !strings.HasSuffix(p.Command, DataPartition(disk)) {
		t.Fatal("incorrect preview", p)
	}
	confirm := Request{Type: "confirm", Command: p.Command, Confirmation: "ERASE ALL DATA"}
	c.request(t, confirm, "changed")
	c.request(t, confirm, "preview")
	c.request(t, preview, "")
	c.request(t, confirm, "")
	c.request(t, preview, "already confirmed")

	config := validConfig()
	config.Timezone = ""
	c.request(t, Request{Type: "validate-host", Config: &config}, "timezone")
	config.Timezone = "UTC"
	c.request(t, Request{Type: "validate-host", Config: &config}, "")
	account := Request{Type: "validate-account", Config: &config}
	config.PasswordConfirmation = ""
	c.request(t, account, "confirm your password")
	config.PasswordConfirmation = config.Password
	config.SSH.PublicKeys = []string{"bad-key"}
	c.request(t, account, "ssh.public_keys")
	config.SSH.PublicKeys = nil
	c.request(t, account, "")
	config.TOTP = true
	verify := Request{Type: "verify-totp", Config: &config}
	configure := Request{Type: "configure", Config: &config}
	c.request(t, verify, "enroll")
	enroll := c.request(t, Request{Type: "enroll", Config: &config}, "").Enrollment
	if enroll == nil || len(enroll.RecoveryCodes) != 10 || !strings.Contains(enroll.URI, enroll.Secret) {
		t.Fatal("incomplete enrollment")
	}
	config.TOTPCode = "invalid"
	c.request(t, verify, "invalid")
	c.request(t, configure, "recovery codes")
	config.RecoverySaved = true
	c.request(t, configure, "invalid")
	code, err := credentials.Code(enroll.Secret, time.Now().Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	config.TOTPCode = code
	c.request(t, verify, "")

	imported, local := testSSHKey(t), testSSHKey(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/keys":
			http.Redirect(w, r, "/authorized", http.StatusFound)
		case "/authorized":
			io.WriteString(w, "# account\n"+imported)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config.SSH = SSHConfig{Source: "web", Reference: server.URL + "/missing", PublicKeys: []string{imported, local}}
	c.request(t, configure, "HTTP 404")
	config.SSH.Reference = server.URL + "/keys"
	c.request(t, configure, "")
	c.request(t, configure, "unavailable")

	var sub Submission
	var op Operation
	if err := credentials.ReadPrivate(root+"/run/operation.json", &op); err != nil {
		t.Fatal(err)
	}
	if err := credentials.ReadPrivate(root+"/run/submission.json", &sub); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(root + "/run/credential.key")
	if err != nil {
		t.Fatal(err)
	}
	if op.Command != p.Command || op.Identity.NodeID != sub.Admin.NodeID || sub.Host.NodeID != sub.Admin.NodeID || credentials.ValidateBootstrap(sub.Admin) != nil {
		t.Fatal("submission does not match confirmed operation")
	}
	if sub.SSHAuthorizedKeys != imported+local {
		t.Fatal("SSH keys not merged and deduplicated")
	}
	if secret, err := credentials.Decrypt(key, sub.Admin.TOTPSecret); err != nil || secret != enroll.Secret {
		t.Fatal("invalid saved authenticator")
	}
	if password, err := credentials.Decrypt(key, sub.VerificationPassword); err != nil || password != config.Password {
		t.Fatal("invalid verification password")
	}
	if bcrypt.CompareHashAndPassword([]byte(sub.RecoveryPasswordHash), []byte(config.RecoveryPassword)) != nil {
		t.Fatal("invalid recovery password hash")
	}
	if len(sub.Admin.RecoveryHashes) != len(enroll.RecoveryCodes) {
		t.Fatal("missing recovery hashes")
	}
	for i, code := range enroll.RecoveryCodes {
		if credentials.RecoveryHash(code) != sub.Admin.RecoveryHashes[i] {
			t.Fatal("invalid recovery hash")
		}
	}
	close(release)
	failed := c.next(t, "failed").Status
	if failed == nil || failed.Ready || !strings.Contains(failed.Error, "changed") {
		t.Fatal("worker failed to reject replaced disk", failed)
	}
	c.request(t, Request{Type: "reboot"}, "disabled")
}

func reconnectInstaller(t *testing.T) {
	root := t.TempDir()
	service := func() *Service {
		return &Service{runtimeDir: root + "/run", persistentDir: root + "/persistent", reboot: func(context.Context) error { return nil }}
	}
	if err := credentials.WritePrivate(root+"/persistent/install-operation.json", Operation{}); err != nil {
		t.Fatal(err)
	}
	c := openConsole(t, service())
	if c.next(t, "failed").Status.Phase != "Installation interrupted" {
		t.Fatal("missed persistent operation")
	}
	c.request(t, Request{Type: "preview"}, "only available")
	c.request(t, Request{Type: "reboot"}, "")
	st := Status{Phase: "Installing", PoolReady: true}
	if err := saveStatusAt(root+"/run", root+"/persistent", st); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(openConsole(t, service()).next(t, "failed").Status.Error, "interrupted") {
		t.Fatal("missing interruption warning")
	}
	st.Ready, st.Progress, st.Address = true, 1, "http://192.0.2.3"
	if err := saveStatusAt(root+"/run", root+"/persistent", st); err != nil {
		t.Fatal(err)
	}
	if got := openConsole(t, service()).next(t, "complete").Status; !got.Ready || got.Address != st.Address {
		t.Fatal("lost completion status", got)
	}
}

func unattendedInstall(t *testing.T, bin string) {
	config := validConfig()
	config.Timezone = "UTC"
	config.SSH.PublicKeys = []string{testSSHKey(t)}
	answers, err := NewAnswers("zpool create floatlab mirror /dev/disk/by-id/mock-a /dev/disk/by-id/mock-b", config)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/answers.toml"
	if err := WriteAnswers(path, answers); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(config.Password)) || bytes.Contains(data, []byte(config.RecoveryPassword)) {
		t.Fatal("invalid answers file", err)
	}
	// A typo in the answers file must stop unattended installation.
	if _, err := ReadAnswers(io.MultiReader(strings.NewReader("versoin = 1\n"), bytes.NewReader(data))); err == nil {
		t.Fatal("accepted unknown answers field")
	}
	saved, err := ReadAnswers(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("stage mirrored image", func(t *testing.T) { stageInstallerImage(t, bin, saved) })
	for scenario, wantFailure := range map[string]string{
		"delayed-config":  "",
		"failure":         "image copy failed",
		"cancellation":    "frontend connection lost",
		"rejected-config": "configuration rejected",
	} {
		t.Run(scenario, func(t *testing.T) {
			s := Service{Mock: true, Scenario: scenario, StepDelay: time.Millisecond}
			var log bytes.Buffer
			err := s.InstallAnswers(t.Context(), saved, true, &log)
			if strings.Contains(log.String(), saved.Config.PasswordHash) || strings.Contains(log.String(), saved.Config.RecoveryPasswordHash) {
				t.Fatal("progress exposed hash")
			}
			if wantFailure == "" {
				if err != nil || !strings.Contains(log.String(), `"type":"complete"`) || !strings.Contains(log.String(), `"type":"reboot"`) {
					t.Fatal("unattended install did not finish", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), wantFailure) || strings.Contains(log.String(), `"type":"reboot"`) {
				t.Fatal("unattended failure did not stop installation", err)
			}
		})
	}
}

// Run the unattended frontend, service and worker together through staging.
// The "mounts" are ordinary temporary directories. Simulate an unavailable
// stack so verification cannot contact any installed services.
func stageInstallerImage(t *testing.T, bin string, saved Answers) {
	root := t.TempDir()
	run, media, persistent := root+"/run", root+"/media", root+"/system/etc"
	for _, name := range []string{"wipefs", "sfdisk", "udevadm", "mkfs.vfat", "zfs", "zpool", "mount", "mountpoint", "umount", "blkid", "findmnt", "zbm-kcl", "nix-store", "sync", "hostnamectl", "systemctl"} {
		script := `#!/bin/sh
case "${0##*/} $*" in
  "zfs list "*) exit 1 ;; # empty pool
  "blkid "*) echo "uuid-$5" ;;
  "findmnt "*) echo "/dev/fixture-iso" ;;
  "systemctl restart floatlab-core-stack.service") echo "stack offline"; exit 1 ;;
esac
`
		if err := os.WriteFile(bin+"/"+name, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// tar's --same-owner would require root on developer machines.
	if err := os.Rename(bin+"/tar", bin+"/real-tar"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin+"/tar", []byte("#!/bin/sh\nexec real-tar \"$@\" --no-same-owner\n"), 0700); err != nil {
		t.Fatal(err)
	}
	payload := Payload{Version: "v1", Init: "/nix/store/example/init", RootBytes: GiB, Files: map[string]string{}}
	archive := rootArchive(t, map[string]string{
		"nix/store/example/init": "fixture init", "boot/vmlinuz": "kernel",
		"boot/initramfs": "initrd", "nix-path-registration": "registration",
	})
	for name, data := range map[string][]byte{
		"floatlab-root.tar.gz": archive, "zfsbootmenu.EFI": []byte("bootloader"),
		"images/control.tar": []byte("offline image"),
	} {
		if err := credentials.WriteBytes(filepath.Join(media, name), data); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		payload.Files[name] = hex.EncodeToString(sum[:])
		payload.Bytes += int64(len(data))
	}
	if err := credentials.WritePrivate(media+"/floatlab-manifest.json", payload); err != nil {
		t.Fatal(err)
	}
	s := Service{runtimeDir: run, persistentDir: persistent, mediaDir: media,
		inventory: func(context.Context) ([]Disk, error) {
			return []Disk{
				{Path: "/dev/disk/by-id/mock-a", Device: "/dev/mock-a", Fingerprint: "a", Size: 128 * GiB, Eligible: true},
				{Path: "/dev/disk/by-id/mock-b", Device: "/dev/mock-b", Fingerprint: "b", Size: 128 * GiB, Eligible: true},
			}, nil
		},
		reboot: func(context.Context) error { return errors.New("reboot disabled") },
	}
	if err := s.InstallAnswers(t.Context(), saved, false, io.Discard); err == nil || !strings.Contains(err.Error(), "stack offline") {
		t.Fatal("expected stack verification failure", err)
	}
	var status Status
	if err := credentials.ReadPrivate(persistent+"/install-status.json", &status); err != nil {
		t.Fatal(err)
	}
	if status.Ready || !status.StorageReady || status.Copied != int64(len(archive)+2*len("bootloader")) || status.Copied != status.Total {
		t.Fatal("incorrect staging checkpoint", status)
	}
	for path, want := range map[string]string{
		run + "/os" + payload.Init:           "fixture init",
		run + "/efi-0/EFI/BOOT/BOOTX64.EFI":  "bootloader",
		run + "/efi-1/EFI/BOOT/BOOTX64.EFI":  "bootloader",
		root + "/system/images/control.tar":  "offline image",
		persistent + "/root-authorized-keys": saved.SSH.PublicKeys[0],
		persistent + "/root-password.hash":   saved.Config.RecoveryPasswordHash + "\n",
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("incorrect staged file %s: %v", path, err)
		}
	}
	for _, path := range []string{persistent + "/installed", run + "/finalizing"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unsafe gate left behind: %s", path)
		}
	}
}

package control

import (
	"context"
	"crypto/tls"
	"errors"
	"sync/atomic"
	"time"

	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/pkg/monitoring"
	"go.uber.org/zap"
)

const labSetupKind = "setup"
const labSetupInterval = 30 * time.Second

type labSetup struct {
	snapshot  func() lab.State
	dataDir   string
	listening bool
	cert      atomic.Pointer[tls.Certificate]
}

func (s *Server) SetLabSetup(snapshot func() lab.State, dataDir string) {
	s.labSetup = &labSetup{snapshot: snapshot, dataDir: dataDir}
}

func (s *Server) runLabSetup(ctx context.Context) {
	ticker := time.NewTicker(labSetupInterval)
	defer ticker.Stop()
	var cert *managementCertificate
	defer func() {
		if cert != nil {
			cert.stop()
		}
	}()
	for {
		state := s.labSetup.snapshot()
		if state.LabID == "" || !activeLabHost(state, state.NodeID) || (s.joinPending != nil && s.joinPending()) {
			if cert != nil {
				cert.stop()
				cert = nil
			}
			s.labSetup.cert.Store(nil)
		} else {
			var status labDNSStatus
			var dnsErr error
			cert, status, dnsErr = s.reconcileLabDNS(ctx, state, cert)
			pass, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := errors.Join(dnsErr, s.evaluateLabSetup(pass, state, status, time.Now().UTC()))
			cancel()
			if err != nil && ctx.Err() == nil {
				s.log.Warn("lab setup check failed", zap.Error(err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func activeLabHost(state lab.State, id string) bool {
	for _, member := range state.Members {
		if member.NodeID == id && member.Status == "active" {
			return true
		}
	}
	return false
}

func (s *Server) evaluateLabSetup(ctx context.Context, state lab.State, dns labDNSStatus, now time.Time) error {
	hosts := 0
	for _, member := range state.Members {
		if member.Status == "active" {
			hosts++
		}
	}
	checks, err := s.monitoringChecks(ctx, labSetupKind)
	if err != nil {
		return err
	}
	var passErr error
	for _, check := range []struct {
		id, message string
		complete    bool
	}{
		{"setup.dns", dns.Message, dns.State == "ready"},
		{"setup.second_host", "Add a second host as a destination for app backups.", hosts >= 2},
		{"setup.third_host", "Add a third host so the lab can keep quorum if one host is unavailable.", hosts >= 3},
	} {
		rule, err := s.builtInAlertRule(ctx, check.id)
		if err != nil {
			passErr = errors.Join(passErr, err)
			continue
		}
		status, action, reason := "failing", "open", check.message
		if check.complete {
			status, action, reason = "healthy", "resolve", "Setup complete"
		}
		if !rule.Enabled {
			status, action, reason = "disabled", "retire", "Setup alert disabled"
		}
		if old := checks[check.id]; old.Status == status && old.Reason == reason {
			continue
		}
		passErr = errors.Join(passErr, monitoring.Record(ctx, s.db, s.broker, monitoring.Transition{
			Result: monitoring.Result{CheckID: check.id, Producer: labSetupKind, Kind: labSetupKind, Status: status, Reason: reason, ObservedAt: now, EvaluatedAt: now},
			RuleID: check.id, Title: rule.Name, Severity: rule.Severity, Action: action, Message: reason,
		}))
	}
	return passErr
}

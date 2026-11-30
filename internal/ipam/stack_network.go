package ipam

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

// EnsureStackIPv4 installs an address, resuming an interrupted reservation when present.
func EnsureStackIPv4(ctx context.Context, db *rqlite.Client, hosts *hostclient.Pool, stackID, nodeID, networkPool string) error {
	if err := PrepareStackIPv4(ctx, db, hosts, stackID, nodeID, networkPool); err != nil {
		return err
	}
	if err := ActivateIPv4(ctx, db, stackID); err != nil {
		return fmt.Errorf("activate network allocation: %w", err)
	}
	return nil
}

// PrepareStackIPv4 reserves and installs the address without announcing it.
func PrepareStackIPv4(ctx context.Context, db *rqlite.Client, hosts *hostclient.Pool, stackID, nodeID, networkPool string) error {
	service, reserved, err := StackService(ctx, db, stackID)
	if err != nil {
		return err
	}
	if !reserved {
		pools, err := ListPools(ctx, db)
		if err != nil {
			return fmt.Errorf("list network pools: %w", err)
		}
		status, err := HostStatus(ctx, hosts, nodeID)
		if err != nil {
			return fmt.Errorf("read host network status: %w", err)
		}
		selected, err := SelectPool(pools, networkPool, status.Config.DefaultPoolID, nodeID)
		if err != nil {
			return fmt.Errorf("select network pool: %w", err)
		}
		if err := Eligible(ctx, hosts, *selected, nodeID); err != nil {
			return fmt.Errorf("check network pool %s eligibility: %w", selected.ID, err)
		}
		address, err := AllocateIPv4(ctx, db, *selected, stackID)
		if err != nil {
			return fmt.Errorf("allocate address from network pool %s: %w", selected.ID, err)
		}
		prefix, _ := netip.ParsePrefix(selected.CIDR)
		service = hostnetwork.Service{StackID: stackID, PoolID: selected.ID, Address: fmt.Sprintf("%s/%d", address, prefix.Bits())}
	}
	prefix, err := netip.ParsePrefix(service.Address)
	if err != nil {
		return fmt.Errorf("reserved stack address: %w", err)
	}
	if err := db.Execute(ctx, []rqlite.Statement{{SQL: `INSERT INTO stack_runtime(stack_id,stack_ip,network_pool,active_node_id,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(stack_id) DO UPDATE SET stack_ip=excluded.stack_ip,network_pool=excluded.network_pool,active_node_id=excluded.active_node_id,updated_at=excluded.updated_at`, Params: []any{stackID, prefix.Addr().String(), service.PoolID, nodeID, time.Now().UTC()}}}); err != nil {
		return fmt.Errorf("save network allocation: %w", err)
	}
	if _, err := hosts.Execute(ctx, nodeID, "net.service.add", service); err != nil {
		return fmt.Errorf("add host network service: %w", err)
	}
	return nil
}

func RemoveStackIPv4(ctx context.Context, db *rqlite.Client, hosts *hostclient.Pool, stackID, nodeID string) error {
	service, reserved, err := StackService(ctx, db, stackID)
	if err != nil || !reserved {
		return err
	}
	if _, err := hosts.Execute(ctx, nodeID, "net.service.del", service); err != nil {
		return err
	}
	return ReleaseIPv4(ctx, db, stackID)
}

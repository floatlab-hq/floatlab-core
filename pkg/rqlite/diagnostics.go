package rqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type RaftStatus struct {
	LeaderID     string   `json:"leader_id,omitempty"`
	State        string   `json:"state"`
	Voter        bool     `json:"voter"`
	Term         uint64   `json:"term"`
	CommitIndex  uint64   `json:"commit_index"`
	AppliedIndex uint64   `json:"applied_index"`
	Voters       []string `json:"voters"`
}

// MemberStatus probes one enrolled address using the lab's rotating mTLS transport.
func (c *Client) MemberStatus(ctx context.Context, address, nodeID string) (*RaftStatus, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" || strings.ContainsAny(address, "/?#@") {
		return nil, fmt.Errorf("invalid member address")
	}
	endpoint := url.URL{Scheme: "https", Host: address, Path: "/status"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	client := *c.httpClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("member status unavailable")
	}
	var result struct {
		Store struct {
			NodeID string `json:"node_id"`
			Leader struct {
				NodeID string `json:"node_id"`
			} `json:"leader"`
			Nodes []struct {
				ID       string `json:"id"`
				Suffrage string `json:"suffrage"`
			} `json:"nodes"`
			Raft struct {
				State   string  `json:"state"`
				Voter   *bool   `json:"voter"`
				Term    *uint64 `json:"term"`
				Commit  *uint64 `json:"commit_index"`
				Applied *uint64 `json:"applied_index"`
			} `json:"raft"`
		} `json:"store"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return nil, err
	}
	r := result.Store.Raft
	if result.Store.NodeID != nodeID || r.State == "" || r.Term == nil || r.Commit == nil || r.Applied == nil || r.Voter == nil {
		return nil, fmt.Errorf("unexpected member status")
	}
	voters := []string{}
	for _, node := range result.Store.Nodes {
		if strings.EqualFold(node.Suffrage, "Voter") {
			voters = append(voters, node.ID)
		}
	}
	slices.Sort(voters)
	return &RaftStatus{LeaderID: result.Store.Leader.NodeID, State: r.State, Voter: *r.Voter, Term: *r.Term, CommitIndex: *r.Commit, AppliedIndex: *r.Applied, Voters: voters}, nil
}

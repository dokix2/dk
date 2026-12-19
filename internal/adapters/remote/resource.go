package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Only refresh selections already made on the named target. No URI, path,
// executable, flag list, credentials, approval for setup, or extra target can
// cross this boundary. An old host without this method cannot apply it.
type ResourceSync struct {
	Manager string
	Item    string
	Targets []string
	PlanID  string
}

func (c Client) SyncResources(ctx context.Context, host string, q ResourceSync) (json.RawMessage, error) {
	if !featureID.MatchString(q.Manager) || !id.MatchString(host) || len(q.Targets) > 32 || q.PlanID != "" && !planID.MatchString(q.PlanID) {
		return nil, failure("invalid_request")
	}
	params := map[string]any{"manager": q.Manager, "action": "sync", "expect_machine": host}
	if q.Item != "" {
		kind, name, ok := strings.Cut(q.Item, "/")
		if !ok || !featureID.MatchString(kind) || !featureID.MatchString(name) {
			return nil, failure("invalid_request")
		}
		params["item"] = q.Item
	}
	if len(q.Targets) != 0 {
		seen := map[string]bool{}
		for _, k := range q.Targets {
			if seen[k] || !featureID.MatchString(k) {
				return nil, failure("invalid_request")
			}
			seen[k] = true
		}
		params["targets"] = q.Targets
	}
	method, limit := "resource.plan", 2*time.Minute
	if q.PlanID != "" {
		method = "resource.apply"
		params["approved"], params["plan_id"] = true, q.PlanID
		limit = 15 * time.Minute
	}
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return nil, failure("invalid_request")
	}
	ctx, cancel := c.withTimeout(ctx, limit)
	defer cancel()
	out, code, err := c.execute(ctx, host, bytes.NewReader(append(data, '\n')), runDK, "connect")
	if err != nil {
		return nil, err
	}
	if code == 127 {
		return nil, failure("dk_missing")
	}
	var reply struct {
		Version string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Data    json.RawMessage `json:"result"`
		Error   *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if code != 0 || json.Unmarshal(out, &reply) != nil || reply.Version != "2.0" || reply.ID != 1 {
		return nil, failure("invalid_reply")
	}
	if reply.Error != nil {
		switch reply.Error.Code {
		case -32601:
			return nil, failure("unsupported")
		case -32003:
			return nil, failure("plan_changed")
		case -32002:
			return nil, failure("busy")
		}
		return nil, failure("remote_failed")
	}
	if len(reply.Data) == 0 {
		return nil, failure("invalid_reply")
	}
	return reply.Data, nil
}

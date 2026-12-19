package environment

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

var ErrPlanChanged = errors.New("plan changed")

func digestJSON(v any) string {
	data, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Change is a single, reviewable operation. Its owner derives the digest
// again from the target and its current state before invoking apply.
type Change struct {
	Schema  int    `json:"schema"`
	Action  string `json:"action"`
	Target  string `json:"target"`
	Detail  string `json:"detail"`
	PlanID  string `json:"plan_id"`
	Applied bool   `json:"applied"`
}

func (c *Change) apply(q Request, write func() error) error {
	if q.PlanID != "" && (!q.Yes || q.PlanID != c.PlanID) {
		return fmt.Errorf("%w, preview again before applying", ErrPlanChanged)
	}
	if !q.Yes || c.Action == "noop" {
		return nil
	}
	if err := write(); err != nil {
		return err
	}
	c.Applied = true
	return nil
}

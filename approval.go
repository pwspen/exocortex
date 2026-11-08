package main

// Approval retains the exact authorization independently of execution timing.
// Records are replaced rather than mutated so chat snapshots stay safe.
type Approval struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Scope     string `json:"scope"`
	At        int64  `json:"at"`
	Completed int64  `json:"completed,omitempty"`
}

func approval(source, scope string) *Approval {
	return &Approval{ID: newID(), Source: source, Scope: scope, At: nowMs()}
}
func (c Chat) approved() bool { return c.Approval != nil && c.Approval.Completed == 0 }

// Build was explicit authorization under the previous mode contract.
func (c *Chat) migrateApproval() {
	if c.Mode == ModeImplement && c.Approval == nil {
		c.Approval = approval("legacy-build", c.Title)
	}
}
func (c *Chat) recordApproval(next *Approval) {
	if c.Approval != nil {
		c.ApprovalHistory = append(append([]Approval(nil), c.ApprovalHistory...), *c.Approval)
	}
	c.Approval = next
}

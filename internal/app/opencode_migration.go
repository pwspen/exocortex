package app

// Compatibility for saved state from the retired OpenCode adapter. Credentials
// stay in the old tool; the person signs into pi separately.
func migrateOpenCodeRoster(c *Config) {
	for i := range c.Roster {
		if c.Roster[i].Agent == "opencode" {
			c.Roster[i].Agent = "pi"
		}
	}
	delete(c.Agents, "opencode")
}

// migrateOpenCode keeps the worktree, conversation, approvals and accounting,
// but drops process-specific state. Call only for open or reopening chats.
func (c *Chat) migrateOpenCode() {
	if c.Agent != "opencode" {
		return
	}
	c.Agent, c.Session, c.Effort = "pi", "", ""
	c.Fork, c.Limited = false, false
	c.Asks, c.Totals = nil, nil
	c.Context, c.ContextAt = 0, 0
	if c.Billing == "" {
		c.Billing = BillingAPI
	}
	c.Recovery = "This OpenCode chat now uses pi. The next turn restores saved conversation text; tool state, reasoning and images may be missing. Sign in to pi for this provider first."
	c.Notice = c.Recovery
}

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
)

// Approval retains the exact authorization independently of execution timing.
// Records are replaced rather than mutated so chat snapshots stay safe.
type Approval struct {
	ID        string   `json:"id"`
	Source    string   `json:"source"`
	Scope     string   `json:"scope"`
	At        int64    `json:"at"`
	Completed int64    `json:"completed,omitempty"`
	Revoked   int64    `json:"revoked,omitempty"`
	Images    []string `json:"images,omitempty"`
}

func approval(source, scope string) *Approval {
	return &Approval{ID: newID(), Source: source, Scope: scope, At: nowMs()}
}
func (c Chat) approved() bool {
	return c.Approval != nil && c.Approval.Completed == 0 && c.Approval.Revoked == 0
}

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

func (a *App) approvalImages(c Chat) ([]Image, error) {
	p, _ := a.project(c.Project)
	var images []Image
	for _, name := range c.Approval.Images {
		data, err := os.ReadFile(filepath.Join(chatLogDir(p, c.ID), "images", filepath.Base(name)))
		if err != nil {
			return nil, err
		}
		mime := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}[filepath.Ext(name)]
		images = append(images, Image{Mime: mime, Data: base64.StdEncoding.EncodeToString(data)})
	}
	return images, nil
}

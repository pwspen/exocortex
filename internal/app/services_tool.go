package app

// The agent's service tool: the project page's buttons for an agent debugging
// a service, from any chat of the project. It runs on Home through the gateway,
// so a container chat reaches the units the same way.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const toolService = "service"

var serviceTools = []gatewayTool{{
	Name: toolService,
	Description: "Start, restart, stop, report or read the logs of one of the project's services: the long-lived tasks its " +
		"exo.json declares under \"services\", which exo runs on Home from the merged checkout as systemd user units on fixed " +
		"ports and restarts after a merge. These are the real thing the person uses, not this chat's preview, so say what " +
		"you did to one. name may be left out when the project has one service.",
	Schema: object([]string{"action"}, map[string]any{
		"action": map[string]any{"type": "string", "enum": []string{"start", "restart", "stop", "status", "logs"}},
		"name":   map[string]any{"type": "string", "description": "The service's name in exo.json."},
	}),
	Policy: PolicyAllow, Policies: []string{PolicyAllow, PolicyApprove, PolicyHidden},
	Run: runServiceTool,
}}

func runServiceTool(a *App, chat string, args json.RawMessage) (string, error) {
	var in struct {
		Action string `json:"action"`
		Name   string `json:"name"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	c, ok := a.chat(chat)
	if !ok {
		return "", errors.New("no such chat")
	}
	p, ok := a.project(c.Project)
	if !ok {
		return "", errors.New("no such project")
	}
	specs, err := projectServiceSpecs(p)
	if err != nil {
		return "", err
	}
	spec, err := serviceSpec(specs, in.Name)
	if err != nil {
		return "", err
	}
	switch in.Action {
	case "stop":
		if err := a.StopService(p.Slug, spec.Name); err != nil {
			return "", err
		}
		return "Stopped " + spec.Name + ".", nil
	case "status":
		return serviceReport(a.serviceStatus(p, spec, false)), nil
	case "logs":
		return serviceReport(a.serviceStatus(p, spec, true)), nil
	case "start", "restart":
		if err := a.StartService(p.Slug, spec.Name); err != nil {
			return "", err
		}
		p, _ = a.project(p.Slug)
		return serviceReport(a.awaitService(p, spec)), nil
	}
	return "", fmt.Errorf("unknown action %q", in.Action)
}

// serviceReport is what the agent hears about a service.
func serviceReport(s Service) string {
	var b strings.Builder
	switch s.State {
	case ServiceUp:
		fmt.Fprintf(&b, "%s is up. The person opens %s", s.Name, s.URL)
		if s.Warn != "" {
			b.WriteString(" (" + strings.TrimSuffix(s.Warn, ".") + ")")
		}
		b.WriteString(".")
		for name, url := range s.Ports {
			fmt.Fprintf(&b, " %s is %s.", name, url)
		}
	case ServiceStarting:
		fmt.Fprintf(&b, "%s is starting: the unit runs but nothing answers on its port yet. Check that the %s task listens on $HOST:$PORT.", s.Name, s.Task)
	case ServiceFailed:
		fmt.Fprintf(&b, "%s failed. %s", s.Name, s.Error)
	case ServiceUnavailable:
		fmt.Fprintf(&b, "Services can't run here. %s", s.Error)
	default:
		fmt.Fprintf(&b, "%s is not running.", s.Name)
		if s.Error != "" {
			b.WriteString(" " + s.Error)
		}
	}
	if s.Restarts > 0 {
		fmt.Fprintf(&b, " systemd restarted it %d time(s) after a crash.", s.Restarts)
	}
	switch {
	case s.Waiting:
		b.WriteString(" A merge left it stale; exo restarts it once its idle URL answers OK.")
	case s.Stale:
		b.WriteString(" A merge left it stale.")
	}
	if s.Log != "" {
		b.WriteString("\n\nLast log lines:\n" + s.Log)
	}
	return b.String()
}

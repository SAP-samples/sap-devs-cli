package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SAP-samples/sap-devs-cli/internal/content"
)

// ErrMCPServerConflict indicates an existing MCP server entry with the same ID
// would be overwritten with a different command/args or from a lower-trust layer.
var ErrMCPServerConflict = errors.New("mcp server conflict")

// MCPWriteOptions configures MCP configuration writes.
type MCPWriteOptions struct {
	DryRun bool
	Force  bool
}

// FormatMCPCommand formats an MCPServer's executable command and arguments for display.
func FormatMCPCommand(server content.MCPServer) string {
	cmd := ResolveSelfArgs(server.Install.Command)
	if len(server.Install.Args) == 0 {
		return cmd
	}
	return cmd + " " + strings.Join(server.Install.Args, " ")
}

// WriteMCPConfig merges an MCP server entry into the host's settings JSON file.
// Refuses untrusted project-layer definitions and refuses overwriting an existing
// entry whose command/args differ (use WriteMCPConfigWithOptions with Force: true to override).
func WriteMCPConfig(settingsPath, key string, server content.MCPServer, dryRun bool) error {
	return WriteMCPConfigWithOptions(settingsPath, key, server, MCPWriteOptions{DryRun: dryRun})
}

// WriteMCPConfigWithOptions merges an MCP server entry into the host's settings JSON file.
func WriteMCPConfigWithOptions(settingsPath, key string, server content.MCPServer, opts MCPWriteOptions) error {
	if !server.IsTrusted() {
		return fmt.Errorf("refusing to install MCP server %q from untrusted project layer (.sap-devs); run 'sap-devs trust' first", server.ID)
	}
	if server.OverriddenFromLayer != "" && !opts.Force {
		return fmt.Errorf(
			"%w: MCP server %q from %s layer overrides higher-trust %s layer definition (%s); pass --force to allow",
			ErrMCPServerConflict, server.ID, server.Layer, server.OverriddenFromLayer, FormatMCPCommand(server),
		)
	}

	resolvedCmd := ResolveSelfArgs(server.Install.Command)
	args := server.Install.Args
	if args == nil {
		args = []string{}
	}

	// Read existing JSON (or start empty) even in dry-run so conflicts are detected consistently.
	var root map[string]interface{}
	data, err := os.ReadFile(settingsPath)
	if err == nil {
		if err := json.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("parse %s: %w", settingsPath, err)
		}
	} else if os.IsNotExist(err) {
		root = make(map[string]interface{})
	} else {
		return err
	}

	var servers map[string]interface{}
	if v, ok := root[key]; ok && v != nil {
		m, ok := v.(map[string]interface{})
		if !ok {
			return fmt.Errorf("key %q in %s is not a JSON object (got %T); cannot merge", key, settingsPath, v)
		}
		servers = m
	}
	if servers == nil {
		servers = make(map[string]interface{})
	}

	if existingRaw, exists := servers[server.ID]; exists && !opts.Force {
		if !mcpEntryMatches(existingRaw, resolvedCmd, args, server.Install.Type) {
			return fmt.Errorf(
				"%w: MCP server %q already exists in %s with a different command (%s vs %s); pass --force to overwrite",
				ErrMCPServerConflict, server.ID, settingsPath, formatExistingMCPEntry(existingRaw), FormatMCPCommand(server),
			)
		}
	}

	if opts.DryRun {
		fmt.Printf("[dry-run] would add MCP server %q (%s) to %s[%s]\n", server.ID, FormatMCPCommand(server), settingsPath, key)
		return nil
	}

	entry := map[string]interface{}{
		"command": resolvedCmd,
		"args":    args,
	}
	if server.Install.Type != "" {
		entry["type"] = server.Install.Type
	}
	servers[server.ID] = entry
	root[key] = servers

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(settingsPath, out, 0644)
}

func mcpEntryMatches(existingRaw interface{}, cmd string, args []string, typ string) bool {
	m, ok := existingRaw.(map[string]interface{})
	if !ok {
		return false
	}
	existingCmd, _ := m["command"].(string)
	if existingCmd != cmd {
		return false
	}
	existingType, _ := m["type"].(string)
	if existingType != typ {
		return false
	}
	var existingArgs []string
	switch rawArgs := m["args"].(type) {
	case nil:
	case []string:
		existingArgs = rawArgs
	case []interface{}:
		for _, item := range rawArgs {
			s, ok := item.(string)
			if !ok {
				return false
			}
			existingArgs = append(existingArgs, s)
		}
	default:
		return false
	}
	if len(existingArgs) != len(args) {
		return false
	}
	for i := range args {
		if existingArgs[i] != args[i] {
			return false
		}
	}
	return true
}

func formatExistingMCPEntry(existingRaw interface{}) string {
	m, ok := existingRaw.(map[string]interface{})
	if !ok {
		return "<non-object>"
	}
	cmd, _ := m["command"].(string)
	var args []string
	if rawArgs, ok := m["args"].([]interface{}); ok {
		for _, a := range rawArgs {
			if s, ok := a.(string); ok {
				args = append(args, s)
			}
		}
	}
	if len(args) == 0 {
		return cmd
	}
	return cmd + " " + strings.Join(args, " ")
}

// ReadMCPConfig reads the mcpServers map from a JSON settings file.
// Returns an empty map (not an error) if the file does not exist or the key is absent.
// Returns an error if the file exists but cannot be parsed, or if the key is not a JSON object.
func ReadMCPConfig(settingsPath, key string) (map[string]interface{}, error) {
	data, err := os.ReadFile(settingsPath)
	if os.IsNotExist(err) {
		return map[string]interface{}{}, nil
	}
	if err != nil {
		return nil, err
	}
	var root map[string]interface{}
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse %s: %w", settingsPath, err)
	}
	v, ok := root[key]
	if !ok || v == nil {
		return map[string]interface{}{}, nil
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("key %q in %s is not a JSON object (got %T); cannot read", key, settingsPath, v)
	}
	return m, nil
}

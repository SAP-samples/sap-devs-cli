package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/SAP-samples/sap-devs-cli/internal/adapter"
	"github.com/SAP-samples/sap-devs-cli/internal/config"
	"github.com/SAP-samples/sap-devs-cli/internal/content"
	"github.com/SAP-samples/sap-devs-cli/internal/i18n"
	"github.com/SAP-samples/sap-devs-cli/internal/xdg"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Manage SAP MCP servers",
}

// --- mcp list ---

var mcpListAll bool

var mcpListCmd = &cobra.Command{
	Use:   "list",
	Short: "List available SAP MCP servers",
	RunE: func(cmd *cobra.Command, args []string) error {
		loader, err := newContentLoader()
		if err != nil {
			return err
		}
		var packs []*content.Pack
		if mcpListAll {
			packs, err = loader.LoadPacks(nil, i18n.ActiveLang)
			if err != nil {
				return err
			}
		} else {
			paths, err2 := xdg.New()
			if err2 != nil {
				return err2
			}
			profileCfg, err2 := config.LoadProfile(paths.ConfigDir)
			if err2 != nil {
				return err2
			}
			if profileCfg.ID == "" {
				return fmt.Errorf("%s", i18n.T(i18n.ActiveLang, "mcp.list.no_profile"))
			}
			activeProfile, err2 := loader.FindProfile(profileCfg.ID)
			if err2 != nil {
				return err2
			}
			if activeProfile == nil {
				return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.list.profile_not_found", map[string]any{"ID": profileCfg.ID}))
			}
			packs, err = loader.LoadPacks(activeProfile, i18n.ActiveLang)
			if err != nil {
				return err
			}
		}
		servers := content.FlattenMCPServers(packs)
		if len(servers) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), i18n.T(i18n.ActiveLang, "mcp.list.no_servers"))
			return nil
		}
		printMCPTable(servers)
		return nil
	},
}

func printMCPTable(servers []content.MCPServer) {
	fmt.Printf("%-24s %-12s %-28s %s\n",
		i18n.T(i18n.ActiveLang, "mcp.list.col_id"),
		i18n.T(i18n.ActiveLang, "mcp.list.col_pack"),
		i18n.T(i18n.ActiveLang, "mcp.list.col_hosts"),
		i18n.T(i18n.ActiveLang, "mcp.list.col_name"))
	fmt.Println(strings.Repeat("-", 80))
	for _, s := range servers {
		fmt.Printf("%-24s %-12s %-28s %s\n", s.ID, s.PackID, strings.Join(s.Hosts, ", "), s.Name)
	}
}

// --- mcp status ---

var mcpStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show which SAP MCP servers are registered in your AI tool configs",
	RunE: func(cmd *cobra.Command, args []string) error {
		adapters, err := loadAdapters()
		if err != nil {
			return err
		}
		mcpAdapters := mcpWireAdapters(adapters, nil)
		loader, err := newContentLoader()
		if err != nil {
			return err
		}
		packs, err := loader.LoadPacks(nil, i18n.ActiveLang)
		if err != nil {
			return err
		}
		servers := content.FlattenMCPServers(packs)
		if len(mcpAdapters) == 0 && len(servers) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), i18n.T(i18n.ActiveLang, "mcp.status.no_adapters"))
			return nil
		}

		// Build lookup: adapterID → registered server ID map
		registered := make(map[string]map[string]interface{})
		for _, a := range mcpAdapters {
			for _, cfg := range a.AllMCPConfigs() {
				path, err := adapter.ExpandHome(cfg.Path)
				if err != nil {
					continue
				}
				m, err := adapter.ReadMCPConfig(path, cfg.Key)
				if err != nil {
					continue
				}
				if registered[a.ID] == nil {
					registered[a.ID] = m
				} else {
					for k, v := range m {
						registered[a.ID][k] = v
					}
				}
			}
		}

		fmt.Printf("%-20s %-14s %s\n",
			i18n.T(i18n.ActiveLang, "mcp.status.col_server"),
			i18n.T(i18n.ActiveLang, "mcp.status.col_host"),
			i18n.T(i18n.ActiveLang, "mcp.status.col_status"))
		fmt.Println(strings.Repeat("-", 50))
		for _, s := range servers {
			for _, hostID := range s.Hosts {
				m, ok := registered[hostID]
				status := i18n.T(i18n.ActiveLang, "mcp.status.not_installed")
				if ok {
					if _, found := m[s.ID]; found {
						status = i18n.T(i18n.ActiveLang, "mcp.status.installed")
					}
				}
				fmt.Printf("%-20s %-14s %s\n", s.ID, hostID, status)
			}
		}
		return nil
	},
}

// --- mcp install ---

var mcpInstallAll bool
var mcpInstallDryRun bool
var mcpInstallProject bool
var mcpInstallForce bool

var mcpInstallCmd = &cobra.Command{
	Use:   "install [id]",
	Short: "Install and wire an SAP MCP server into your AI tools",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 && !mcpInstallAll {
			return fmt.Errorf("%s", i18n.T(i18n.ActiveLang, "mcp.install.specify_server"))
		}
		if len(args) > 0 && mcpInstallAll {
			return fmt.Errorf("%s", i18n.T(i18n.ActiveLang, "mcp.install.both_server_all"))
		}

		allAdapters, err := loadAdapters()
		if err != nil {
			return err
		}
		loader, err := newContentLoader()
		if err != nil {
			return err
		}

		if mcpInstallProject {
			return installProject(loader, args)
		}
		if mcpInstallAll {
			return installAll(loader, allAdapters)
		}
		return installOne(loader, allAdapters, args[0])
	},
}

func displayLayer(layer string) string {
	if layer == "" {
		return content.LayerOfficial
	}
	return layer
}

func writeMCPWithConfirm(settingsPath, key string, server content.MCPServer) error {
	opts := adapter.MCPWriteOptions{
		DryRun: mcpInstallDryRun,
		Force:  mcpInstallForce,
	}
	err := adapter.WriteMCPConfigWithOptions(settingsPath, key, server, opts)
	if err == nil || opts.Force || !errors.Is(err, adapter.ErrMCPServerConflict) {
		return err
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return err
	}
	fmt.Printf("Conflict: %v\nOverwrite %q in %s with %q? [y/N] ", err, server.ID, settingsPath, adapter.FormatMCPCommand(server))
	reader := bufio.NewReader(os.Stdin)
	line, readErr := reader.ReadString('\n')
	if readErr != nil {
		return err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans != "y" && ans != "yes" {
		return fmt.Errorf("aborted overwrite of MCP server %q", server.ID)
	}
	opts.Force = true
	return adapter.WriteMCPConfigWithOptions(settingsPath, key, server, opts)
}

func filterTrustedMCPServers(servers []content.MCPServer) []content.MCPServer {
	var trusted []content.MCPServer
	for _, s := range servers {
		if !s.IsTrusted() {
			fmt.Fprintf(os.Stderr, "sap-devs: warning: skipping untrusted project-layer MCP server %q (%s) from .sap-devs — run 'sap-devs trust' first\n", s.ID, adapter.FormatMCPCommand(s))
			continue
		}
		trusted = append(trusted, s)
	}
	return trusted
}

func installOne(loader *content.ContentLoader, allAdapters []adapter.Adapter, id string) error {
	packs, err := loader.LoadPacks(nil, i18n.ActiveLang)
	if err != nil {
		return err
	}
	server := content.FindMCPServer(packs, id)
	if server == nil {
		return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.install.server_not_found", map[string]any{"ID": id}))
	}
	if !server.IsTrusted() {
		return fmt.Errorf("refusing to install MCP server %q (%s) from untrusted project layer (.sap-devs); run 'sap-devs trust' first", server.ID, adapter.FormatMCPCommand(*server))
	}

	hostSet := make(map[string]bool)
	for _, h := range server.Hosts {
		hostSet[h] = true
	}
	detected := detectAdapters(mcpWireAdapters(allAdapters, hostSet))
	if len(detected) == 0 {
		return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.install.no_hosts", map[string]any{
			"ID":    server.ID,
			"Hosts": strings.Join(server.Hosts, ", "),
		}))
	}

	fmt.Printf("MCP server %s [%s]: %s\n", server.ID, displayLayer(server.Layer), adapter.FormatMCPCommand(*server))
	fmt.Println(i18n.Tf(i18n.ActiveLang, "mcp.install.detected_hosts", map[string]any{"ID": server.ID}))
	for i, a := range detected {
		path, _ := adapter.ExpandHome(a.AllMCPConfigs()[0].Path)
		fmt.Printf("  %d. %s  (%s)\n", i+1, a.Name, path)
	}
	chosen, err := pickAdapters(detected)
	if err != nil {
		return err
	}

	for _, a := range chosen {
		for _, cfg := range a.AllMCPConfigs() {
			path, err := adapter.ExpandHome(cfg.Path)
			if err != nil {
				return err
			}
			if err := writeMCPWithConfirm(path, cfg.Key, *server); err != nil {
				return fmt.Errorf("%s: %w", i18n.Tf(i18n.ActiveLang, "mcp.install.install_err_one", map[string]any{"Name": a.Name}), err)
			}
			if !mcpInstallDryRun {
				fmt.Printf("%s (%s)\n",
					i18n.Tf(i18n.ActiveLang, "mcp.install.registered", map[string]any{"ServerID": server.ID, "Path": path}),
					adapter.FormatMCPCommand(*server),
				)
			}
		}
	}
	return nil
}

func installAll(loader *content.ContentLoader, allAdapters []adapter.Adapter) error {
	paths, err := xdg.New()
	if err != nil {
		return err
	}
	profileCfg, err := config.LoadProfile(paths.ConfigDir)
	if err != nil {
		return err
	}
	if profileCfg.ID == "" {
		return fmt.Errorf("%s", i18n.T(i18n.ActiveLang, "mcp.list.no_profile"))
	}
	activeProfile, err := loader.FindProfile(profileCfg.ID)
	if err != nil {
		return err
	}
	if activeProfile == nil {
		return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.list.profile_not_found", map[string]any{"ID": profileCfg.ID}))
	}
	packs, err := loader.LoadPacks(activeProfile, i18n.ActiveLang)
	if err != nil {
		return err
	}
	servers := filterTrustedMCPServers(content.FlattenMCPServers(packs))
	if len(servers) == 0 {
		fmt.Println(i18n.T(i18n.ActiveLang, "mcp.install.no_servers"))
		return nil
	}

	// Collect union of all host IDs across all servers
	hostSet := make(map[string]bool)
	for _, s := range servers {
		for _, h := range s.Hosts {
			hostSet[h] = true
		}
	}
	detected := detectAdapters(mcpWireAdapters(allAdapters, hostSet))
	if len(detected) == 0 {
		var allHosts []string
		for h := range hostSet {
			allHosts = append(allHosts, h)
		}
		return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.install.no_hosts_all", map[string]any{
			"Hosts": strings.Join(allHosts, ", "),
		}))
	}

	fmt.Println("MCP servers to install:")
	for _, s := range servers {
		fmt.Printf("  - %s [%s]: %s\n", s.ID, displayLayer(s.Layer), adapter.FormatMCPCommand(s))
	}
	fmt.Println(i18n.T(i18n.ActiveLang, "mcp.install.all_detected_hosts"))
	for i, a := range detected {
		path, _ := adapter.ExpandHome(a.AllMCPConfigs()[0].Path)
		fmt.Printf("  %d. %s  (%s)\n", i+1, a.Name, path)
	}
	chosen, err := pickAdapters(detected)
	if err != nil {
		return err
	}

	serversWritten := make(map[string]bool)
	for _, s := range servers {
		for _, a := range chosen {
			if !containsString(s.Hosts, a.ID) {
				continue
			}
			for _, cfg := range a.AllMCPConfigs() {
				path, err := adapter.ExpandHome(cfg.Path)
				if err != nil {
					return err
				}
				if err := writeMCPWithConfirm(path, cfg.Key, s); err != nil {
					return fmt.Errorf("%s: %w", i18n.Tf(i18n.ActiveLang, "mcp.install.install_err_all", map[string]any{"ID": s.ID, "Name": a.Name}), err)
				}
				if !mcpInstallDryRun {
					fmt.Printf("%s (%s)\n",
						i18n.Tf(i18n.ActiveLang, "mcp.install.registered", map[string]any{"ServerID": s.ID, "Path": path}),
						adapter.FormatMCPCommand(s),
					)
					serversWritten[s.ID] = true
				}
			}
		}
	}
	if !mcpInstallDryRun {
		fmt.Println(i18n.Tf(i18n.ActiveLang, "mcp.install.summary", map[string]any{"Servers": len(serversWritten), "Hosts": len(chosen)}))
	}
	return nil
}

func installProject(loader *content.ContentLoader, args []string) error {
	packs, err := loader.LoadPacks(nil, i18n.ActiveLang)
	if err != nil {
		return err
	}

	var servers []content.MCPServer
	if mcpInstallAll {
		paths, err := xdg.New()
		if err != nil {
			return err
		}
		profileCfg, err := config.LoadProfile(paths.ConfigDir)
		if err != nil {
			return err
		}
		if profileCfg.ID == "" {
			return fmt.Errorf("%s", i18n.T(i18n.ActiveLang, "mcp.list.no_profile"))
		}
		activeProfile, err := loader.FindProfile(profileCfg.ID)
		if err != nil {
			return err
		}
		if activeProfile == nil {
			return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.list.profile_not_found", map[string]any{"ID": profileCfg.ID}))
		}
		profilePacks, err := loader.LoadPacks(activeProfile, i18n.ActiveLang)
		if err != nil {
			return err
		}
		servers = filterTrustedMCPServers(content.FlattenMCPServers(profilePacks))
		if len(servers) == 0 {
			fmt.Println(i18n.T(i18n.ActiveLang, "mcp.install.no_servers"))
			return nil
		}
	} else {
		server := content.FindMCPServer(packs, args[0])
		if server == nil {
			return fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.install.server_not_found", map[string]any{"ID": args[0]}))
		}
		if !server.IsTrusted() {
			return fmt.Errorf("refusing to install MCP server %q (%s) from untrusted project layer (.sap-devs); run 'sap-devs trust' first", server.ID, adapter.FormatMCPCommand(*server))
		}
		servers = []content.MCPServer{*server}
	}

	for _, s := range servers {
		if err := writeMCPWithConfirm(".mcp.json", "mcpServers", s); err != nil {
			return err
		}
		if !mcpInstallDryRun {
			fmt.Printf("%s (%s)\n",
				i18n.Tf(i18n.ActiveLang, "mcp.install.project_registered", map[string]any{"ServerID": s.ID}),
				adapter.FormatMCPCommand(s),
			)
		}
	}
	if !mcpInstallDryRun && len(servers) > 1 {
		fmt.Println(i18n.Tf(i18n.ActiveLang, "mcp.install.project_summary", map[string]any{"Servers": len(servers)}))
	}
	return nil
}

// pickAdapters prints a numbered list and reads a selection from stdin.
// The user may enter comma/space-separated numbers or "all".
func pickAdapters(adapters []adapter.Adapter) ([]adapter.Adapter, error) {
	fmt.Print(i18n.T(i18n.ActiveLang, "mcp.install.prompt"))
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSpace(line)
	if strings.ToLower(line) == "all" {
		return adapters, nil
	}
	var chosen []adapter.Adapter
	for _, part := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > len(adapters) {
			return nil, fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.install.invalid_selection", map[string]any{"Selection": part}))
		}
		chosen = append(chosen, adapters[n-1])
	}
	if len(chosen) == 0 {
		return nil, fmt.Errorf("%s", i18n.Tf(i18n.ActiveLang, "mcp.install.invalid_selection", map[string]any{"Selection": line}))
	}
	return chosen, nil
}

// --- shared helpers ---

// mcpWireAdapters returns adapters that have at least one MCP config location.
// If hostSet is non-nil, only adapters whose ID is in hostSet are returned.
func mcpWireAdapters(adapters []adapter.Adapter, hostSet map[string]bool) []adapter.Adapter {
	var out []adapter.Adapter
	for _, a := range adapters {
		if a.MCPConfig == nil && len(a.ExtraMCPConfigs) == 0 {
			continue
		}
		if hostSet != nil && !hostSet[a.ID] {
			continue
		}
		out = append(out, a)
	}
	return out
}

// detectAdapters filters adapters to those detected as installed on this machine.
func detectAdapters(adapters []adapter.Adapter) []adapter.Adapter {
	var out []adapter.Adapter
	for _, a := range adapters {
		if adapter.Detect(a) {
			out = append(out, a)
		}
	}
	return out
}

// containsString returns true if slice contains s.
func containsString(slice []string, s string) bool {
	for _, v := range slice {
		if v == s {
			return true
		}
	}
	return false
}

func init() {
	mcpListCmd.Flags().BoolVar(&mcpListAll, "all", false, "list servers from all packs (default: active profile only)")
	mcpInstallCmd.Flags().BoolVar(&mcpInstallAll, "all", false, "install all MCP servers for the active profile")
	mcpInstallCmd.Flags().BoolVar(&mcpInstallDryRun, "dry-run", false, "preview without writing config files")
	mcpInstallCmd.Flags().BoolVar(&mcpInstallProject, "project", false, "write to .mcp.json in the current directory")
	mcpInstallCmd.Flags().BoolVar(&mcpInstallForce, "force", false, "overwrite existing MCP server definitions with different commands")
	mcpCmd.AddCommand(mcpListCmd, mcpInstallCmd, mcpStatusCmd)
	rootCmd.AddCommand(mcpCmd)
}

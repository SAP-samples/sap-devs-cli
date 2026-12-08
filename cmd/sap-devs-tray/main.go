package main

import (
	"fmt"
	"os"
	"strings"
)

var version = "dev"

func main() {
	if os.Getenv("SAP_DEVS_TRAY_SUBPROCESS") == "1" {
		fmt.Fprintln(os.Stderr, "sap-devs-tray: refusing to launch recursively as a CLI subprocess")
		os.Exit(1)
	}

	args := filterPlatformArgs(os.Args[1:])
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v" || args[0] == "version") {
		fmt.Printf("sap-devs-tray %s\n", version)
		os.Exit(0)
	}
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "sap-devs-tray: unexpected argument %q — this binary is the GUI system tray companion, not the sap-devs CLI.\nIf you downloaded sap-devs-tray by mistake, download the sap-devs_<version>_<os>_<arch> archive from GitHub Releases instead.\n", args[0])
		os.Exit(1)
	}

	_ = os.Setenv("SAP_DEVS_TRAY_SUBPROCESS", "1")

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// filterPlatformArgs strips macOS LaunchServices ProcessSerialNumber (-psn_*) flags.
func filterPlatformArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func run() error {
	configDir := defaultConfigDir()
	cacheDir := defaultCacheDir()

	srv, err := NewServer(configDir, cacheDir)
	if err != nil {
		return fmt.Errorf("could not start server: %w", err)
	}
	go srv.Start()

	return startApp(srv)
}

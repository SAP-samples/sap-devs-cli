package cmd

import (
	"fmt"
	"os"

	"github.com/SAP-samples/sap-devs-cli/internal/trust"
	"github.com/SAP-samples/sap-devs-cli/internal/xdg"
	"github.com/spf13/cobra"
)

var (
	trustList   bool
	trustRevoke bool
)

var trustCmd = &cobra.Command{
	Use:   "trust [dir]",
	Short: "Manage trusted project directories for .sap-devs executable packs",
	Long: `Explicitly trust, list, or revoke project directories whose .sap-devs packs
are allowed to execute tool detection commands, wire MCP servers/hooks/skills,
or participate in global context injection.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if trustList && trustRevoke {
			return fmt.Errorf("--list and --revoke are mutually exclusive")
		}
		if trustList && len(args) > 0 {
			return fmt.Errorf("--list does not accept a directory argument")
		}

		paths, err := xdg.New()
		if err != nil {
			return err
		}

		if trustList {
			entries, err := trust.Load(paths.ConfigDir)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No trusted project directories configured.")
				return nil
			}
			for _, e := range entries {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t(trusted %s)\n", e.Path, e.TrustedAt.Format("2006-01-02T15:04:05Z"))
			}
			return nil
		}

		targetDir := ""
		if len(args) == 1 {
			targetDir = args[0]
		} else {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			targetDir = cwd
		}

		if trustRevoke {
			canon, removed, err := trust.Revoke(paths.ConfigDir, targetDir)
			if err != nil {
				return err
			}
			if !removed {
				fmt.Fprintf(cmd.OutOrStdout(), "Directory was not trusted: %s\n", canon)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Revoked trust for project directory: %s\n", canon)
			return nil
		}

		canon, err := trust.Trust(paths.ConfigDir, targetDir)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Trusted project directory: %s\n", canon)
		return nil
	},
}

func init() {
	trustCmd.Flags().BoolVar(&trustList, "list", false, "list trusted project directories")
	trustCmd.Flags().BoolVar(&trustRevoke, "revoke", false, "revoke trust for a project directory")
	rootCmd.AddCommand(trustCmd)
}

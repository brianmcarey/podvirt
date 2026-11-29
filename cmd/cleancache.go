package cmd

import (
	"fmt"
	"io"
	"os"

	"github.com/brianmcarey/podvirt/pkg/disks"
	"github.com/spf13/cobra"
)

var cleanCacheCmd = &cobra.Command{
	Use:   "clean-cache",
	Short: "Remove cached podvirt data",
	Long: `Remove cached data from ~/.cache/podvirt/.

Cleans:
  qemu-caps/       QEMU capability cache (rebuilt automatically on next start)
  qemu-support/    QEMU wrapper staging dir (rebuilt automatically on next start)
  libvirt-logs/    libvirt/QEMU logs (only present when PODVIRT_DEBUG=1)
  containerdisks/  Extracted containerdisk base images
  resized-disks/   Legacy per-VM disk copies from older podvirt versions

Per-VM disks under ~/.local/share/podvirt/vms/ and disk images supplied via
--disk are not touched. Use 'podvirt delete' to remove a VM and its disks.`,
	RunE: runCleanCache,
}

func init() {
	rootCmd.AddCommand(cleanCacheCmd)
	cleanCacheCmd.Flags().BoolP("force", "f", false, "Skip confirmation prompt")
}

func runCleanCache(cmd *cobra.Command, _ []string) error {
	force, _ := cmd.Flags().GetBool("force")
	return doCleanCache(force, os.Stdin, os.Stdout)
}

func doCleanCache(force bool, in io.Reader, out io.Writer) error {
	targets, err := disks.CleanTargets()
	if err != nil {
		return fmt.Errorf("listing cache targets: %w", err)
	}

	var present []string
	for _, t := range targets {
		if _, err := os.Stat(t); err == nil {
			present = append(present, t)
		}
	}

	if len(present) == 0 {
		fmt.Fprintln(out, "Nothing to clean.")
		return nil
	}

	fmt.Fprintln(out, "The following cache directories will be removed:")
	for _, p := range present {
		fmt.Fprintf(out, "  %s\n", p)
	}

	if !force {
		confirmed, err := confirmAction(in, out, "Proceed? [y/N] ")
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(out, "Aborted.")
			return nil
		}
	}

	for _, p := range present {
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("removing %s: %w", p, err)
		}
		fmt.Fprintf(out, "Removed %s\n", p)
	}
	fmt.Fprintln(out, "Cache cleaned.")
	return nil
}

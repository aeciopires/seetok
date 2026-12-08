// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aeciopires/seetok/internal/netclient"
	"github.com/aeciopires/seetok/internal/selfupdate"
	"github.com/aeciopires/seetok/internal/server"
	"github.com/aeciopires/seetok/internal/version"
)

// Hooks for tests: the executable path, the platform and the command runner
// used for mise.
var (
	updateExe      = os.Executable
	updatePlatform = func() (string, string) { return runtime.GOOS, runtime.GOARCH }
	runExternal    = func(cmd *cobra.Command, argv []string) error {
		// argv is always selfupdate.MiseCommand(v) with v an x.y.z version
		// read from SHA256SUMS (validated by selfupdate.Compare).
		if len(argv) != 4 || argv[0] != "mise" || argv[1] != "use" || argv[2] != "-g" {
			return fmt.Errorf("unexpected command %q", argv)
		}
		c := exec.CommandContext(cmd.Context(), "mise", argv[1:]...) //nolint:gosec // G204: fixed mise command, validated version
		c.Stdout, c.Stderr = cmd.OutOrStdout(), cmd.ErrOrStderr()
		return c.Run()
	}
)

func updateCmd(f *flagSet) *cobra.Command {
	var yes, check bool
	c := &cobra.Command{
		Use:   "update",
		Short: "Check for a new seetok release and, after confirmation, update to it",
		Long: `update checks the latest seetok release on GitHub. When it is newer, it
first verifies the release's keyless Sigstore (cosign) signature of
SHA256SUMS inside seetok, with no external tool: it must come from the
release workflow of aeciopires/seetok for that tag. Then it shows the
versions and asks for confirmation (or --yes) before updating: a binary
installed from a release archive, make install or go install is replaced by
the release archive for this platform, checked against the signed
SHA256SUMS; a seetok installed by mise is updated with
` + "`mise use -g github:aeciopires/seetok@<version>`" + `; in a container it only
prints the image to pull. seetok never checks for updates on its own.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runUpdate(cmd, f, yes, check) },
	}
	c.Flags().BoolVar(&yes, "yes", false, "update without asking for confirmation")
	c.Flags().BoolVar(&check, "check", false, "only check whether a new version exists")
	return c
}

func runUpdate(cmd *cobra.Command, f *flagSet, yes, check bool) error {
	a, err := newApp(cmd, f)
	if err != nil {
		return err
	}
	defer a.close()
	if a.cfg.Offline {
		return errors.New("seetok update needs the network: run it without --offline (or SEETOK_OFFLINE)")
	}
	cur := version.Get().Version
	netclient.AllowGET(selfupdate.Hosts...)
	ctx := cmd.Context()
	fmt.Fprintln(a.out, "Checking the latest release on GitHub…")
	rel, err := selfupdate.Latest(ctx, a.net)
	if err != nil {
		return err
	}
	order, ok := selfupdate.Compare(rel.Version, cur)
	switch {
	case !ok:
		fmt.Fprintf(a.out, "This is a development build (%s). The latest release is %s: %s\n", cur, rel.Version, rel.NotesURL())
		return nil
	case order <= 0:
		fmt.Fprintf(a.out, "seetok %s is the latest version.\n", cur)
		return nil
	}
	if err := selfupdate.Verify(ctx, a.net, rel); err != nil {
		return fmt.Errorf("%w: update refused, nothing changed", err)
	}
	fmt.Fprintf(a.out, "Signature verified: SHA256SUMS of %s was signed by the release workflow of %s (Sigstore).\n", rel.Version, selfupdate.Repo)
	fmt.Fprintf(a.out, "A new version is available: %s → %s\nRelease notes: %s\n", cur, rel.Version, rel.NotesURL())
	exe, err := updateExe()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	method := selfupdate.Detect(exe, inContainer(), os.Getenv)
	if method == selfupdate.Container {
		fmt.Fprintf(a.out, "seetok runs in a container: pull the new image and recreate the container:\n  docker pull aeciopires/seetok:%s\n", rel.Version)
		return nil
	}
	if check {
		return nil
	}
	var what string
	switch method {
	case selfupdate.Mise:
		what = "Update with `" + strings.Join(selfupdate.MiseCommand(rel.Version), " ") + "`?"
	default:
		what = fmt.Sprintf("Replace %s with seetok %s?", exe, rel.Version)
	}
	if !yes {
		fmt.Fprintf(a.out, "%s [y/N]: ", what)
		line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if ans := strings.ToLower(strings.TrimSpace(line)); ans != "y" && ans != "yes" {
			fmt.Fprintln(a.out, "Update canceled.")
			return nil
		}
	}
	switch method {
	case selfupdate.Mise:
		argv := selfupdate.MiseCommand(rel.Version)
		if err := runExternal(cmd, argv); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
		}
	default:
		goos, goarch := updatePlatform()
		fmt.Fprintf(a.out, "Downloading %s…\n", selfupdate.AssetName(rel.Version, goos, goarch))
		bin, err := selfupdate.Download(ctx, a.net, rel, goos, goarch)
		if err != nil {
			return err
		}
		fmt.Fprintln(a.out, "SHA-256 matches the signed SHA256SUMS.")
		if err := selfupdate.Replace(ctx, exe, bin, rel.Version); err != nil {
			return err
		}
	}
	fmt.Fprintf(a.out, "seetok updated to %s.\n", rel.Version)
	if rt, err := server.ReadRuntime(filepath.Join(a.cfg.DataDir, "instance.json")); err == nil && server.Alive(ctx, rt) {
		fmt.Fprintf(a.out, "seetok %s is still running (PID %d): restart it to use the new version:\n  seetok stop && seetok\n", rt.Version, rt.PID)
	}
	return nil
}

package cli

import (
	"context"
	"fmt"

	"github.com/creght-dev/creght-cli/pkg/sitesync"
)

// runResolve lists files containing conflict markers left by creght pull, or
// resolves one file by keeping the local or remote side. Purely local; the
// result is uploaded by a later creght push.
func runResolve(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	positionals, flagArgs := splitFlagArgs(args)
	fs := r.flags("resolve")
	dir := fs.String("dir", ".", "local directory")
	list := fs.Bool("list", false, "list files containing conflict markers")
	ours := fs.Bool("ours", false, "keep the local side of every conflict")
	theirs := fs.Bool("theirs", false, "keep the remote side of every conflict")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}

	start, err := r.directory(*dir)
	if err != nil {
		return err
	}
	root, state, hasState, err := r.store.FindWorkspaceState(start, !flagWasSet(fs, "dir"))
	if err != nil {
		return err
	}
	if !hasState {
		return fmt.Errorf("%s is not inside a creght workspace (missing .creght/state.json)", *dir)
	}

	if _, err := sitesync.ParseSite(state.SiteID); err != nil {
		return fmt.Errorf("%s: .creght/state.json: %w", root, err)
	}

	if !flagWasSet(fs, "dir") {
		r.printWorkspaceNotice(root)
	}

	if len(positionals) == 0 || *list {
		return r.listConflictedFiles(root)
	}
	if len(positionals) > 1 {
		return fmt.Errorf("resolve accepts at most one <path> argument")
	}
	if *ours == *theirs {
		return fmt.Errorf("pass exactly one of --ours (keep local side) or --theirs (keep remote side), or edit the conflict markers by hand")
	}

	remotePath, err := r.resolveWorkspacePath(root, positionals[0])
	if err != nil {
		return err
	}
	count, err := r.store.ResolveFile(root, remotePath, *ours)
	if err != nil {
		return err
	}

	kept := "local"
	if *theirs {
		kept = "remote"
	}
	fmt.Fprintf(r.out, "Resolved %d conflict(s) in %s (kept %s side)\n", count, remotePath, kept)
	return nil
}

func (r *invocation) listConflictedFiles(root string) error {
	found, err := r.store.ConflictedFiles(root)
	if err != nil {
		return err
	}
	for _, remotePath := range found {
		fmt.Fprintf(r.out, "conflict %s\n", remotePath)
	}
	if len(found) == 0 {
		fmt.Fprintln(r.out, "No conflict markers found")
	} else {
		fmt.Fprintf(r.out, "%d file(s) with conflict markers; run creght resolve <path> --ours|--theirs or edit them by hand, then push\n", len(found))
	}
	return nil
}

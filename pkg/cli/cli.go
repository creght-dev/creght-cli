// Package cli runs Creght site commands in a host program's process.
package cli

import (
	"context"
	"io"

	"github.com/creght-dev/creght-cli/internal/cli"
	"github.com/creght-dev/creght-cli/internal/workspace"
)

// FileSystem provides the six operations used to read and write a workspace.
// Paths use io/fs naming rules with "." as the filesystem root. Implementations
// must confine operations (including symlink resolution, if supported) to that
// root, and return errors matching fs.ErrNotExist for missing paths. Set
// Options.FileConcurrency to 1 if the implementation requires serial calls.
type FileSystem = workspace.FileSystem

// ContentHasher is an optional interface implemented by a FileSystem. The
// name uses the same root-relative slash paths as FileSystem. ContentHash
// returns the HashBytes value for the current file version, with ok=true only
// if the bytes are known to be valid UTF-8. Return ok=false to fall back to
// ReadFile. An error aborts the command. Calls follow Options.FileConcurrency
// and may run concurrently.
type ContentHasher = workspace.ContentHasher

// HashBytes returns the Creght content hash in the same format as site file
// hashes. It uses Qiniu ETag with 4 MiB blocks. For one block, prefix the SHA-1
// digest with 0x16. For more than 4 MiB, prefix the SHA-1 of the concatenated
// block digests with 0x96. Encode the bytes with padded URL-safe base64. For empty
// input the existing CLI value is "Fg==". The hash covers the exact bytes,
// including any newline at the end of the file.
func HashBytes(body []byte) (string, error) {
	return workspace.QetagHash(body)
}

// Options supplies the credentials, streams and workspace for one invocation.
type Options struct {
	// APIHost is the deployment's absolute HTTP(S) URL. Workspace metadata
	// cannot override it.
	APIHost string
	// Token is a caller-owned access token for APIHost. An empty token sends
	// no Authorization header, which is useful for public reads.
	Token  string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Dir is the working directory. With FS, it is relative to the FS root
	// (a leading slash is also accepted) and defaults to ".". Without FS,
	// Dir must name an existing disk directory, which is also the FS root.
	Dir string
	FS  FileSystem
	// FileConcurrency limits concurrent workspace filesystem calls. Zero uses
	// 8. Set it to 1 for a filesystem that cannot handle concurrent calls.
	FileConcurrency int
	// Getenv reads only the host program's supplied environment. A nil
	// function means an empty environment. CREGHT_WEB_HOST overrides the
	// editor URL; CREGHT_AGENT ("name" or "name/version") and
	// CREGHT_AGENT_HOST label the requests with the agent and app driving
	// this run (see "Client Headers" in the README).
	Getenv func(string) string
	// AllowPublish enables publish and version publish for this invocation.
	AllowPublish bool
}

// Run executes args (without the "creght" program name) and returns 0 on
// success or 1 on error. Errors are written to Stderr. Nil output streams
// discard output and nil Stdin is empty. Runs are independent. A caller who
// shares a workspace across runs must serialize changes to that workspace.
func Run(ctx context.Context, args []string, opts Options) (exitCode int) {
	return cli.RunEmbedded(ctx, args, cli.EmbeddedOptions(opts))
}

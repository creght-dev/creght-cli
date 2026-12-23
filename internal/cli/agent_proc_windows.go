//go:build windows

package cli

// listAncestorProcesses is not implemented on Windows: detection there relies
// on the environment alone.
func listAncestorProcesses() []procInfo { return nil }

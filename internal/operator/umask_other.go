//go:build !unix

package operator

// PrivateFiles has no umask to set outside Unix; the files Backup creates
// itself are still opened with mode 0600.
func PrivateFiles() {}

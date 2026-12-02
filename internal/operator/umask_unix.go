//go:build unix

package operator

import "syscall"

// PrivateFiles makes everything this process creates from now on readable by
// its owner only (umask 077), as backup-db.mjs did with process.umask: a
// snapshot holds every account, session hash and expense. SQLite creates the
// journal files of the snapshot itself, so a mode passed to os.OpenFile
// alone would not cover them.
func PrivateFiles() { syscall.Umask(0o077) }

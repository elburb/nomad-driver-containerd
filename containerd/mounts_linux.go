//go:build linux

package containerd

import "golang.org/x/sys/unix"

// statfsToLockableMountFlags converts Linux statfs(2) f_flags (ST_*) into
// the kernel-lockable mountFlags bitmask (MNT_LOCK_*).
func statfsToLockableMountFlags(stFlags uint64) mountFlags {
	var flags mountFlags
	if stFlags&unix.ST_RDONLY != 0 {
		flags |= mountFlagReadOnly
	}
	if stFlags&unix.ST_NOSUID != 0 {
		flags |= mountFlagNoSuid
	}
	if stFlags&unix.ST_NODEV != 0 {
		flags |= mountFlagNoDev
	}
	if stFlags&unix.ST_NOEXEC != 0 {
		flags |= mountFlagNoExec
	}
	if stFlags&unix.ST_NODIRATIME != 0 {
		flags |= mountFlagNoDirAtime
	}
	switch {
	case stFlags&unix.ST_NOATIME != 0:
		flags |= mountFlagNoAtime
	case stFlags&unix.ST_RELATIME != 0:
		flags |= mountFlagRelAtime
	default:
		// MS_STRICTATIME has no ST_* bit in statfs(2); the absence of both
		// ST_NOATIME and ST_RELATIME indicates strictatime.
		flags |= mountFlagStrictAtime
	}
	return flags
}

// getParentMountFlags queries the kernel VFS mount flags for the filesystem
// containing path using statfs(2).
func getParentMountFlags(path string) (mountFlags, error) {
	var st unix.Statfs_t
	for {
		err := unix.Statfs(path, &st)
		if err != unix.EINTR {
			if err != nil {
				return 0, err
			}
			return statfsToLockableMountFlags(uint64(st.Flags)), nil
		}
	}
}

package containerd

import (
	"context"

	"github.com/containerd/containerd/containers"
	"github.com/containerd/containerd/oci"
	log "github.com/hashicorp/go-hclog"
	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// mountFlags is a bitmask of kernel-lockable VFS mount flags (MNT_LOCK_*)
// that may be inherited from a bind mount's parent filesystem.
type mountFlags uint32

const (
	mountFlagReadOnly    mountFlags = 1 << iota // MS_RDONLY (ro)
	mountFlagNoSuid                             // MS_NOSUID (nosuid)
	mountFlagNoDev                              // MS_NODEV (nodev)
	mountFlagNoExec                             // MS_NOEXEC (noexec)
	mountFlagNoAtime                            // MS_NOATIME (noatime)
	mountFlagNoDirAtime                         // MS_NODIRATIME (nodiratime)
	mountFlagRelAtime                           // MS_RELATIME (relatime)
	mountFlagStrictAtime                        // MS_STRICTATIME (strictatime)
)

// remountOptions lists OCI/runc mount flag options that set or clear VFS
// mount flags beyond MS_BIND/MS_REC/MS_REMOUNT and therefore cause runc to
// issue a MS_BIND|MS_REMOUNT syscall.
var remountOptions = map[string]struct{}{
	"ro": {}, "rw": {},
	"nosuid": {}, "suid": {},
	"nodev": {}, "dev": {},
	"noexec": {}, "exec": {},
	"noatime": {}, "atime": {},
	"nodiratime": {}, "diratime": {},
	"relatime": {}, "norelatime": {},
	"strictatime": {}, "nostrictatime": {},
	"sync": {}, "async": {}, "dirsync": {},
	"mand": {}, "nomand": {},
	"iversion": {}, "noiversion": {},
	"lazytime": {}, "nolazytime": {},
	"silent": {}, "loud": {},
	"nosymfollow": {}, "symfollow": {},
}

type parentMountFlagsFunc func(path string) (mountFlags, error)

// isBindMount reports whether m represents a host bind mount.
func isBindMount(m specs.Mount) bool {
	if m.Source == "" {
		return false
	}
	if m.Type == "bind" {
		return true
	}
	for _, opt := range m.Options {
		if opt == "bind" || opt == "rbind" {
			return true
		}
	}
	return false
}

// needsRemount reports whether options contain any VFS flag-setting or
// flag-clearing option that causes runc to perform a bind remount.
func needsRemount(options []string) bool {
	for _, opt := range options {
		if _, ok := remountOptions[opt]; ok {
			return true
		}
	}
	return false
}

// mergeParentMountOptions returns mount options with any applicable
// kernel-lockable parent mount flags appended. Flags whose option or
// clearing opposite is already present in options are not added, preserving
// explicit caller intent. The input slice is never mutated.
func mergeParentMountOptions(options []string, parentFlags mountFlags) []string {
	if parentFlags == 0 {
		return options
	}

	var hasROorRW, hasSuid, hasDev, hasExec, hasDirAtime, hasAtime bool
	for _, opt := range options {
		switch opt {
		case "ro", "rw":
			hasROorRW = true
		case "nosuid", "suid":
			hasSuid = true
		case "nodev", "dev":
			hasDev = true
		case "noexec", "exec":
			hasExec = true
		case "nodiratime", "diratime":
			hasDirAtime = true
		case "noatime", "atime", "relatime", "norelatime", "strictatime", "nostrictatime":
			hasAtime = true
		}
	}

	var extra []string
	if parentFlags&mountFlagReadOnly != 0 && !hasROorRW {
		extra = append(extra, "ro")
	}
	if parentFlags&mountFlagNoSuid != 0 && !hasSuid {
		extra = append(extra, "nosuid")
	}
	if parentFlags&mountFlagNoDev != 0 && !hasDev {
		extra = append(extra, "nodev")
	}
	if parentFlags&mountFlagNoExec != 0 && !hasExec {
		extra = append(extra, "noexec")
	}
	if parentFlags&mountFlagNoDirAtime != 0 && !hasDirAtime {
		extra = append(extra, "nodiratime")
	}
	if !hasAtime {
		switch {
		case parentFlags&mountFlagNoAtime != 0:
			extra = append(extra, "noatime")
		case parentFlags&mountFlagRelAtime != 0:
			extra = append(extra, "relatime")
		case parentFlags&mountFlagStrictAtime != 0:
			extra = append(extra, "strictatime")
		}
	}

	if len(extra) == 0 {
		return options
	}

	merged := make([]string, len(options), len(options)+len(extra))
	copy(merged, options)
	return append(merged, extra...)
}

// withInheritedBindMountOptions returns an OCI SpecOpts that inherits
// kernel-lockable parent mount flags onto bind mounts requiring a remount.
// This prevents runc from failing with EPERM inside user namespaces (such as
// Incus/LXC containers) where parent flags like MNT_LOCK_NOSUID are locked.
func withInheritedBindMountOptions(logger log.Logger) oci.SpecOpts {
	return withInheritedBindMountOptionsFunc(logger, getParentMountFlags)
}

func withInheritedBindMountOptionsFunc(logger log.Logger, lookup parentMountFlagsFunc) oci.SpecOpts {
	return func(_ context.Context, _ oci.Client, _ *containers.Container, s *oci.Spec) error {
		for i := range s.Mounts {
			m := &s.Mounts[i]
			if !isBindMount(*m) || !needsRemount(m.Options) {
				continue
			}
			parentFlags, err := lookup(m.Source)
			if err != nil {
				if logger != nil {
					logger.Warn("failed to query parent mount flags for bind mount; leaving options unchanged",
						"source", m.Source, "destination", m.Destination, "error", err)
				}
				continue
			}
			m.Options = mergeParentMountOptions(m.Options, parentFlags)
		}
		return nil
	}
}

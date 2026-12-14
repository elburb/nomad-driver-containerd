//go:build linux

package containerd

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStatfsToLockableMountFlags(t *testing.T) {
	tests := []struct {
		name    string
		stFlags uint64
		want    mountFlags
	}{
		{
			name:    "zero flags implies strictatime",
			stFlags: 0,
			want:    mountFlagStrictAtime,
		},
		{
			name:    "nosuid and relatime",
			stFlags: unix.ST_NOSUID | unix.ST_RELATIME,
			want:    mountFlagNoSuid | mountFlagRelAtime,
		},
		{
			name:    "noatime wins over relatime",
			stFlags: unix.ST_NOATIME | unix.ST_RELATIME,
			want:    mountFlagNoAtime,
		},
		{
			name:    "all lockable flags",
			stFlags: unix.ST_RDONLY | unix.ST_NOSUID | unix.ST_NODEV | unix.ST_NOEXEC | unix.ST_NODIRATIME | unix.ST_NOATIME,
			want:    mountFlagReadOnly | mountFlagNoSuid | mountFlagNoDev | mountFlagNoExec | mountFlagNoDirAtime | mountFlagNoAtime,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := statfsToLockableMountFlags(tc.stFlags); got != tc.want {
				t.Fatalf("statfsToLockableMountFlags(%#x) = %#x, want %#x", tc.stFlags, got, tc.want)
			}
		})
	}
}

func TestGetParentMountFlagsRealPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(file, []byte("test\n"), 0600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	for _, path := range []string{dir, file} {
		got, err := getParentMountFlags(path)
		if err != nil {
			t.Fatalf("getParentMountFlags(%q) failed: %v", path, err)
		}

		var st unix.Statfs_t
		if err := unix.Statfs(path, &st); err != nil {
			t.Fatalf("unix.Statfs(%q) failed: %v", path, err)
		}
		want := statfsToLockableMountFlags(uint64(st.Flags))
		if got != want {
			t.Fatalf("getParentMountFlags(%q) = %#x, want %#x", path, got, want)
		}

		t.Logf("path=%s st.Flags=%#x lockableFlags=%#x options=%v",
			path, uint64(st.Flags), got, mergeParentMountOptions([]string{"rbind", "ro"}, got))
	}
}

func TestGetParentMountFlagsNonExistent(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := getParentMountFlags(missing); err == nil {
		t.Fatalf("expected error for non-existent path %q, got nil", missing)
	}
}

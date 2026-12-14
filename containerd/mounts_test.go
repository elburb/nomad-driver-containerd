package containerd

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/containerd/containerd/oci"
	log "github.com/hashicorp/go-hclog"
	"github.com/hashicorp/nomad/plugins/drivers"
	specs "github.com/opencontainers/runtime-spec/specs-go"
)

func TestIsBindMount(t *testing.T) {
	tests := []struct {
		name  string
		mount specs.Mount
		want  bool
	}{
		{
			name: "explicit bind type with source",
			mount: specs.Mount{
				Type:    "bind",
				Source:  "/host/path",
				Options: []string{"rbind", "ro"},
			},
			want: true,
		},
		{
			name: "default volume type with rbind option",
			mount: specs.Mount{
				Type:    "volume",
				Source:  "/host/path",
				Options: []string{"rbind", "ro"},
			},
			want: true,
		},
		{
			name: "empty type with bind option",
			mount: specs.Mount{
				Source:  "/host/path",
				Options: []string{"bind", "ro"},
			},
			want: true,
		},
		{
			name: "bind type with empty source",
			mount: specs.Mount{
				Type:    "bind",
				Source:  "",
				Options: []string{"rbind", "ro"},
			},
			want: false,
		},
		{
			name: "tmpfs mount",
			mount: specs.Mount{
				Type:    "tmpfs",
				Source:  "tmpfs",
				Options: []string{"nosuid", "nodev"},
			},
			want: false,
		},
		{
			name: "proc mount",
			mount: specs.Mount{
				Type:   "proc",
				Source: "proc",
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isBindMount(tc.mount); got != tc.want {
				t.Fatalf("isBindMount(%+v) = %v, want %v", tc.mount, got, tc.want)
			}
		})
	}
}

func TestNeedsRemount(t *testing.T) {
	tests := []struct {
		name    string
		options []string
		want    bool
	}{
		{name: "empty options", options: nil, want: false},
		{name: "plain rbind", options: []string{"rbind"}, want: false},
		{name: "plain bind", options: []string{"bind"}, want: false},
		{name: "propagation only", options: []string{"rbind", "rprivate", "rslave", "rshared", "defaults"}, want: false},
		{name: "read only", options: []string{"rbind", "ro"}, want: true},
		{name: "read write", options: []string{"rbind", "rw"}, want: true},
		{name: "nosuid", options: []string{"rbind", "nosuid"}, want: true},
		{name: "suid", options: []string{"rbind", "suid"}, want: true},
		{name: "noexec", options: []string{"bind", "noexec"}, want: true},
		{name: "noatime", options: []string{"rbind", "noatime"}, want: true},
		{name: "symfollow", options: []string{"rbind", "symfollow"}, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsRemount(tc.options); got != tc.want {
				t.Fatalf("needsRemount(%v) = %v, want %v", tc.options, got, tc.want)
			}
		})
	}
}

func TestMergeParentMountOptions(t *testing.T) {
	tests := []struct {
		name        string
		options     []string
		parentFlags mountFlags
		want        []string
	}{
		{
			name:        "no parent flags",
			options:     []string{"rbind", "ro"},
			parentFlags: 0,
			want:        []string{"rbind", "ro"},
		},
		{
			name:        "incus zfs reproducer with nosuid and relatime",
			options:     []string{"rbind", "ro"},
			parentFlags: mountFlagNoSuid | mountFlagRelAtime,
			want:        []string{"rbind", "ro", "nosuid", "relatime"},
		},
		{
			name:        "incus zfs atime off with nosuid and noatime",
			options:     []string{"rbind", "ro"},
			parentFlags: mountFlagNoSuid | mountFlagNoAtime,
			want:        []string{"rbind", "ro", "nosuid", "noatime"},
		},
		{
			name:        "all lockable flags with deduplication",
			options:     []string{"rbind", "ro"},
			parentFlags: mountFlagReadOnly | mountFlagNoSuid | mountFlagNoDev | mountFlagNoExec | mountFlagNoDirAtime | mountFlagNoAtime,
			want:        []string{"rbind", "ro", "nosuid", "nodev", "noexec", "nodiratime", "noatime"},
		},
		{
			name:        "strictatime parent",
			options:     []string{"bind", "ro"},
			parentFlags: mountFlagNoSuid | mountFlagStrictAtime,
			want:        []string{"bind", "ro", "nosuid", "strictatime"},
		},
		{
			name:        "rw parent does not override explicit rw and ro parent skips ro when rw set",
			options:     []string{"rbind", "rw"},
			parentFlags: mountFlagReadOnly | mountFlagNoSuid,
			want:        []string{"rbind", "rw", "nosuid"},
		},
		{
			name:        "explicit clearing opposites override parent flags",
			options:     []string{"rbind", "rw", "suid", "dev", "exec", "diratime", "atime"},
			parentFlags: mountFlagReadOnly | mountFlagNoSuid | mountFlagNoDev | mountFlagNoExec | mountFlagNoDirAtime | mountFlagNoAtime,
			want:        []string{"rbind", "rw", "suid", "dev", "exec", "diratime", "atime"},
		},
		{
			name:        "explicit relatime suppresses parent noatime",
			options:     []string{"rbind", "ro", "relatime"},
			parentFlags: mountFlagNoSuid | mountFlagNoAtime,
			want:        []string{"rbind", "ro", "relatime", "nosuid"},
		},
		{
			name:        "explicit strictatime and norelatime suppress parent atime",
			options:     []string{"rbind", "ro", "norelatime"},
			parentFlags: mountFlagRelAtime | mountFlagNoSuid,
			want:        []string{"rbind", "ro", "norelatime", "nosuid"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mergeParentMountOptions(tc.options, tc.parentFlags)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("mergeParentMountOptions(%v, %#x) = %v, want %v", tc.options, tc.parentFlags, got, tc.want)
			}

			// Verify idempotency.
			gotTwice := mergeParentMountOptions(got, tc.parentFlags)
			if !reflect.DeepEqual(gotTwice, tc.want) {
				t.Fatalf("second mergeParentMountOptions(%v, %#x) = %v, want %v", got, tc.parentFlags, gotTwice, tc.want)
			}
		})
	}

	t.Run("does not mutate input slice backing array", func(t *testing.T) {
		backing := []string{"rbind", "ro", "SENTINEL", "SENTINEL2"}
		input := backing[:2]
		got := mergeParentMountOptions(input, mountFlagNoSuid|mountFlagNoDev)
		want := []string{"rbind", "ro", "nosuid", "nodev"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		if backing[2] != "SENTINEL" || backing[3] != "SENTINEL2" {
			t.Fatalf("input backing array was mutated: %v", backing)
		}
	})
}

func TestWithInheritedBindMountOptions(t *testing.T) {
	spec := &oci.Spec{}
	mounts := []specs.Mount{
		{
			Type:        "proc",
			Destination: "/proc",
			Source:      "proc",
			Options:     []string{"nosuid", "noexec", "nodev"},
		},
		{
			Type:        "bind",
			Destination: "/mnt/rw-plain",
			Source:      "/data/rw-plain",
			Options:     []string{"rbind"},
		},
		{
			Type:        "bind",
			Destination: "/etc/traefik",
			Source:      "/alloc/local",
			Options:     []string{"rbind", "ro"},
		},
		{
			Type:        "bind",
			Destination: "/local",
			Source:      "/alloc/local",
			Options:     []string{"rbind", "rw"},
		},
		{
			Type:        "volume",
			Destination: "/mnt/volume-bind",
			Source:      "/data/vol",
			Options:     []string{"rbind", "ro"},
		},
		{
			Type:        "bind",
			Destination: "/mnt/missing",
			Source:      "/does/not/exist",
			Options:     []string{"rbind", "ro"},
		},
	}

	if err := oci.WithHostHostsFile(context.Background(), nil, nil, spec); err != nil {
		t.Fatalf("WithHostHostsFile failed: %v", err)
	}
	if err := oci.WithHostResolvconf(context.Background(), nil, nil, spec); err != nil {
		t.Fatalf("WithHostResolvconf failed: %v", err)
	}
	if err := oci.WithMounts(mounts)(context.Background(), nil, nil, spec); err != nil {
		t.Fatalf("WithMounts failed: %v", err)
	}

	lookup := func(path string) (mountFlags, error) {
		switch path {
		case "/etc/hosts", "/etc/resolv.conf":
			return mountFlagNoDev | mountFlagRelAtime, nil
		case "/alloc/local":
			return mountFlagNoSuid | mountFlagRelAtime, nil
		case "/data/vol":
			return mountFlagNoSuid | mountFlagNoExec | mountFlagNoAtime, nil
		case "/does/not/exist":
			return 0, os.ErrNotExist
		case "/data/rw-plain":
			t.Fatalf("lookup should not be called for plain rbind mount %q", path)
			return 0, nil
		default:
			t.Fatalf("unexpected lookup path %q", path)
			return 0, nil
		}
	}

	opt := withInheritedBindMountOptionsFunc(log.NewNullLogger(), lookup)
	if err := opt(context.Background(), nil, nil, spec); err != nil {
		t.Fatalf("withInheritedBindMountOptionsFunc failed: %v", err)
	}

	wantByDest := map[string][]string{
		"/etc/hosts":       {"rbind", "ro", "nodev", "relatime"},
		"/etc/resolv.conf": {"rbind", "ro", "nodev", "relatime"},
		"/proc":            {"nosuid", "noexec", "nodev"},
		"/mnt/rw-plain":    {"rbind"},
		"/etc/traefik":     {"rbind", "ro", "nosuid", "relatime"},
		"/local":           {"rbind", "rw", "nosuid", "relatime"},
		"/mnt/volume-bind": {"rbind", "ro", "nosuid", "noexec", "noatime"},
		"/mnt/missing":     {"rbind", "ro"},
	}

	for _, m := range spec.Mounts {
		want, ok := wantByDest[m.Destination]
		if !ok {
			t.Fatalf("unexpected mount destination %q", m.Destination)
		}
		if !reflect.DeepEqual(m.Options, want) {
			t.Errorf("mount %q options = %v, want %v", m.Destination, m.Options, want)
		}
	}
}

func TestSetVolumeMountsWithInheritedOptions(t *testing.T) {
	tc := &TaskConfig{}
	cfg := &drivers.TaskConfig{
		Mounts: []*drivers.MountConfig{
			{
				HostPath: "/srv/rw",
				TaskPath: "/mnt/rw",
				Readonly: false,
			},
			{
				HostPath: "/srv/ro",
				TaskPath: "/mnt/ro",
				Readonly: true,
			},
		},
	}

	if err := tc.setVolumeMounts(cfg); err != nil {
		t.Fatalf("setVolumeMounts failed: %v", err)
	}

	var mounts []specs.Mount
	for _, m := range tc.Mounts {
		mounts = append(mounts, buildMountpoint(m.Type, m.Target, m.Source, m.Options))
	}

	spec := &oci.Spec{Mounts: mounts}
	opt := withInheritedBindMountOptionsFunc(log.NewNullLogger(), func(path string) (mountFlags, error) {
		if path != "/srv/ro" {
			t.Fatalf("unexpected lookup for %q", path)
		}
		return mountFlagNoSuid | mountFlagRelAtime, nil
	})
	if err := opt(context.Background(), nil, nil, spec); err != nil {
		t.Fatalf("withInheritedBindMountOptionsFunc failed: %v", err)
	}

	if got, want := spec.Mounts[0].Options, []string{"rbind"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rw volume_mount options = %v, want %v", got, want)
	}
	if got, want := spec.Mounts[1].Options, []string{"rbind", "ro", "nosuid", "relatime"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ro volume_mount options = %v, want %v", got, want)
	}
}

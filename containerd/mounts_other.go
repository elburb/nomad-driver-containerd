//go:build !linux

package containerd

func getParentMountFlags(string) (mountFlags, error) {
	return 0, nil
}

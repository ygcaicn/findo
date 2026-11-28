//go:build !darwin || !cgo

package app

const nativeWatchSupported = false

func newNativeWatch(roots []string) (nativeWatch, error) { return nil, nil }
func newNativeWatchFrom(roots []string, since uint64, ignoreSelf bool) (nativeWatch, error) {
	return nil, nil
}
func currentWatchEventID() uint64            { return 0 }
func nativeIndexHostID() string              { return "" }
func nativeIndexVolumeID(path string) string { return "" }

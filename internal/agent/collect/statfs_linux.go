//go:build linux

package collect

import "golang.org/x/sys/unix"

func statfs(path string) (total, free, avail uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, 0, err
	}
	bs := uint64(st.Frsize)
	if bs == 0 {
		bs = uint64(st.Bsize)
	}
	return st.Blocks * bs, st.Bfree * bs, st.Bavail * bs, nil
}

// New returns the Linux collector.
func New(opt Options) Collector { return newProcCollector(opt, statfs) }

package files

// Thin wrappers for the *at system calls the syscall package does not
// export on every architecture (fstatat, unlinkat with flags, renameat2,
// openat2). The numbers per architecture are in sys_<arch>.go.

import (
	"syscall"
	"unsafe"
)

const (
	atSymlinkNofollow = 0x100
	atRemovedir       = 0x200
	renameNoreplace   = 0x1

	oPath = 0x200000 // O_PATH (the same value on amd64, 386, arm and arm64)

	sysOpenat2          = 437 // the same number on every architecture
	resolveNoMagiclinks = 0x02
	resolveBeneath      = 0x08
)

func errnoErr(e syscall.Errno) error {
	if e == 0 {
		return nil
	}
	return e
}

func fstatat(dirfd int, name string, st *syscall.Stat_t, flags int) error {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(sysFstatat, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(st)), uintptr(flags), 0, 0)
	return errnoErr(e)
}

func unlinkat(dirfd int, name string, flags int) error {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(flags))
	return errnoErr(e)
}

// renameat2 with RENAME_NOREPLACE; file systems without it (ENOSYS, EINVAL)
// get a check followed by a plain rename (a small race, nothing more).
func renameFresh(olddir int, oldname string, newdir int, newname string) error {
	po, err := syscall.BytePtrFromString(oldname)
	if err != nil {
		return err
	}
	pn, err := syscall.BytePtrFromString(newname)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(sysRenameat2, uintptr(olddir), uintptr(unsafe.Pointer(po)), uintptr(newdir), uintptr(unsafe.Pointer(pn)), renameNoreplace, 0)
	if e != syscall.ENOSYS && e != syscall.EINVAL {
		return errnoErr(e)
	}
	var st syscall.Stat_t
	if fstatat(newdir, newname, &st, atSymlinkNofollow) == nil {
		return syscall.EEXIST
	}
	return syscall.Renameat(olddir, oldname, newdir, newname)
}

type openHow struct {
	flags   uint64
	mode    uint64
	resolve uint64
}

func openat2(dirfd int, name string, flags int, mode uint32, resolve uint64) (int, error) {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return -1, err
	}
	how := openHow{flags: uint64(flags), mode: uint64(mode), resolve: resolve}
	for i := 0; i < 16; i++ {
		fd, _, e := syscall.Syscall6(sysOpenat2, uintptr(dirfd), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&how)), unsafe.Sizeof(how), 0, 0)
		// EAGAIN: a rename raced with RESOLVE_BENEATH; just try again
		if e == syscall.EAGAIN || e == syscall.EINTR {
			continue
		}
		if e != 0 {
			return -1, e
		}
		return int(fd), nil
	}
	return -1, syscall.EAGAIN
}

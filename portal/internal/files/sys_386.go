package files

import "syscall"

const (
	sysFstatat   = syscall.SYS_FSTATAT64
	sysRenameat2 = 353
)

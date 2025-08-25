//go:build windows && amd64

package zk

/*
#cgo CFLAGS:  -I${SRCDIR}/../zklink/sdk
#cgo LDFLAGS: -L${SRCDIR}/../zklink/lib/windows_amd64 -lzklink_sdk
*/
import "C"

//go:build linux && amd64

package zk

/*
#cgo CFLAGS:  -I${SRCDIR}/../zklink/sdk
#cgo LDFLAGS: -L${SRCDIR}/../zklink/lib/linux_amd64 -lzklink_sdk -ldl -lpthread
*/
import "C"

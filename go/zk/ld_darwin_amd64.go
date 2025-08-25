//go:build darwin && amd64

package zk

/*
#cgo CFLAGS:  -I${SRCDIR}/../zklink/sdk
#cgo LDFLAGS: -L${SRCDIR}/../zklink/lib/darwin_amd64 -lzklink_sdk
*/
import "C"

//go:build darwin && arm64

package zk

/*
#cgo CFLAGS:  -I${SRCDIR}/../zklink/sdk
#cgo LDFLAGS: -L${SRCDIR}/../zklink/lib/darwin_arm64 -lzklink_sdk
*/
import "C"

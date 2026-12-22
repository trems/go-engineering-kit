//go:build !ignore

package taggedct

import "example.com/fixture/domain"

var _ = domain.Task{} // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask`

package exttest_test

import (
	"testing"

	"example.com/fixture/domain"
)

func TestExternal(t *testing.T) {
	_ = domain.Task{} // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask`
}

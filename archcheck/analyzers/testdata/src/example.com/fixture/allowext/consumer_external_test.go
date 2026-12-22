package allowext_test

import (
	"testing"

	"example.com/fixture/domain"
)

func TestExternal(t *testing.T) {
	// Allowed by ctorbypass.allow_in_external_tests: true.
	_ = domain.Task{}
}

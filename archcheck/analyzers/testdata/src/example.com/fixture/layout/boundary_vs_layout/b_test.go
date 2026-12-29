package boundary_vs_layout

import (
	"net/http" // want `^\[ARCH004\] domainboundary \(no-http\): `
	"testing"
)

func TestBoundaryStillRuns(t *testing.T) {
	_ = http.MethodGet
}

package test_only_unlisted // want `^\[ARCH004\] domainboundary \(unlisted-package\): `

import (
	"net/http"
	"testing"
)

func TestX(t *testing.T) {
	_ = http.MethodGet
}

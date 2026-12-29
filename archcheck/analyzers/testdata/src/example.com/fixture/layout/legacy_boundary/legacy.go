package legacy_boundary

import "net/http" // want `^\[ARCH004\] domainboundary \(unlisted-package\): package example\.com/fixture/layout/legacy_boundary must not import "net/http"`

var _ = http.MethodGet

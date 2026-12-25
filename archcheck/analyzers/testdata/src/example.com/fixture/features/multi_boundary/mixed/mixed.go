package mixed

import (
	_ "net/http" // want `\[ARCH004\] domainboundary \(ignore-test-b\): package example\.com/fixture/features/multi_boundary/mixed must not import "net/http"` `\[ARCH004\] \[audit\] domainboundary \(audit-all-b\): package example\.com/fixture/features/multi_boundary/mixed must not import "net/http"`
)

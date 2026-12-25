package mixed

import (
	_ "net/http" // want `\[ARCH004\] \[audit\] domainboundary \(audit-all-b\): package example\.com/fixture/features/multi_boundary/mixed must not import "net/http"`
)

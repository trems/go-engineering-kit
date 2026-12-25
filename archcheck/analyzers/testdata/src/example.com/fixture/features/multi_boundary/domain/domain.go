package domain

import (
	_ "net/http" // want `\[ARCH004\] \[advisory\] domainboundary \(general\): package example\.com/fixture/features/multi_boundary/domain must not import "net/http"` `\[ARCH004\] domainboundary \(critical\): package example\.com/fixture/features/multi_boundary/domain must not import "net/http"`
)

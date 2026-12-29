package domain

import (
	_ "database/sql" // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/features/archsummary/domain must not import "database/sql"`
	"strings"
)

var _ = strings.TrimSpace

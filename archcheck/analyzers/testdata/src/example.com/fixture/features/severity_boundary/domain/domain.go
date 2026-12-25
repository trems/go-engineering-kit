package domain

import (
	_ "database/sql"
	_ "example.com/othermodule/storage" // want `\[ARCH004\] domainboundary \(blocking-b\): package example\.com/fixture/features/severity_boundary/domain must not import "example\.com/othermodule/storage"`
	_ "net/http"                        // want `\[ARCH004\] \[advisory\] domainboundary \(advisory-b\): package example\.com/fixture/features/severity_boundary/domain must not import "net/http"`
	_ "os/exec"                         // want `\[ARCH004\] \[audit\] domainboundary \(audit-b\): package example\.com/fixture/features/severity_boundary/domain must not import "os/exec"`
)

package core

import (
	_ "database/sql"                                      // want `\[ARCH004\] domainboundary \(core-no-infra\): package example\.com/fixture/db/nonstandard/pkg/core must not import "database/sql"`
	_ "example.com/fixture/db/nonstandard/adapters/other" // want `\[ARCH004\] domainboundary \(core-no-infra\): package example\.com/fixture/db/nonstandard/pkg/core must not import "example\.com/fixture/db/nonstandard/adapters/other"`
	_ "net/http"                                          // want `\[ARCH004\] domainboundary \(core-no-infra\): package example\.com/fixture/db/nonstandard/pkg/core must not import "net/http"`

	// Allowed by core-no-infra.allow_imports override.
	_ "example.com/fixture/db/nonstandard/adapters/ports"
)

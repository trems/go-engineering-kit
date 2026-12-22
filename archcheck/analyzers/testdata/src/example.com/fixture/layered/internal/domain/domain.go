package domain

import (
	"strings"

	_ "database/sql"                                 // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "database/sql"`
	_ "database/sql/driver"                          // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "database/sql/driver"`
	_ "example.com/fixture/layered/internal/cli"     // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "example\.com/fixture/layered/internal/cli"`
	_ "example.com/fixture/layered/internal/service" // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "example\.com/fixture/layered/internal/service"`
	_ "example.com/fixture/layered/internal/storage" // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "example\.com/fixture/layered/internal/storage"`
	_ "example.com/othermodule/storage"              // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "example\.com/othermodule/storage"`
	_ "github.com/mattn/go-sqlite3"                  // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "github\.com/mattn/go-sqlite3"`
	_ "modernc.org/sqlite"                           // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "modernc\.org/sqlite"`
	_ "net/http"                                     // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "net/http"`
	_ "os/exec"                                      // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/layered/internal/domain must not import "os/exec"`

	// Allowed imports: same-domain subpackages and non-denied third-party packages.
	_ "example.com/fixture/layered/internal/domain/ids"
	_ "example.com/othermodule/util"
)

var _ = strings.TrimSpace
